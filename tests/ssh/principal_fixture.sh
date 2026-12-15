#!/bin/bash
# Only in disposable SSH/TLS/PG fixture; never operate against real keys.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
uid=$(id -u dotfixture);gid=$(id -g dotfixture)
dot=/opt/dot/bin/dot
test ! -e /etc/dot/bootstrap.json
# Existing root-only synthetic bootstrap configuration, closed after test.
printf '%s' '{"version":"1","database_url":"postgresql://dot_fixture_bootstrap:disposable-bootstrap-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}' > /etc/dot/bootstrap.json
chmod 0600 /etc/dot/bootstrap.json
chown root:root /etc/dot/bootstrap.json
cp /etc/dot/authorized_keys /fixture/principal-before-keys
test "$(stat -c '%u:%a' /etc/dot/authorized_keys)" = "0:644"
deny() { local want=$1;shift;local rc=0;"$@" > /fixture/principal-denial.json || rc=$?;test "$rc" = "$want";cat /fixture/principal-denial.json; }
deny 3 runuser -u dotfixture -- "$dot" admin principal create --name forbidden --format json
deny 3 env SSH_ORIGINAL_COMMAND=anything "$dot" admin principal create --name forbidden-remote --format json
"$dot" admin principal create --name 'managed agent one' --format json | tee /fixture/principal-one.json
"$dot" admin principal create --name 'managed agent two' --format json | tee /fixture/principal-two.json
p1=$(psql -X -U postgres -Atc "SELECT principal_id FROM dot.principals WHERE display_label='managed agent one'")
p2=$(psql -X -U postgres -Atc "SELECT principal_id FROM dot.principals WHERE display_label='managed agent two'")
test -n "$p1";test -n "$p2";test "$p1" != "$p2"
grep -F "$p1" /fixture/principal-one.json
grep -F "$p2" /fixture/principal-two.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.repository_grants WHERE principal_id IN('$p1','$p2')")" = 0
"$dot" admin principal list --format json > /fixture/principal-list.json
grep -F "$p1" /fixture/principal-list.json
grep -F "$p2" /fixture/principal-list.json
# Simulate a successful DB create with an unusable response sink. The
# caller must reconcile via pages, not replay a new create.
rc=0
"$dot" admin principal create --name 'managed lost output' --format json > /dev/full || rc=$?
test "$rc" = 5
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.principals WHERE display_label='managed lost output'")" = 1
# Default human rendering must also signal uncertain output rather than
# report creation or pagination success without the UUID/cursor.
rc=0
"$dot" admin principal create --name 'managed lost human output' > /dev/full || rc=$?
test "$rc" = 5
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.principals WHERE display_label='managed lost human output'")" = 1
rc=0
"$dot" admin principal list --limit 1 > /dev/full || rc=$?
test "$rc" = 5

psql -X -U postgres -Atc 'SELECT principal_id FROM dot.principals ORDER BY principal_id' > /fixture/principal-page-expected
python3 - <<'PYPAGES'
import json, subprocess
seen=[]; cursor=""; lost=0; lost_human=0; pages=0
while True:
    args=["/opt/dot/bin/dot","admin","principal","list","--limit","2","--format","json"]
    if cursor: args+=["--after",cursor]
    page=json.loads(subprocess.check_output(args,text=True))
    assert page["status"]=="OK"
    data=page["data"]; rows=data["principals"]; assert len(rows)<=2
    for r in rows:
        identity=r["principal_id"]
        assert not seen or seen[-1]<identity
        seen.append(identity)
        lost += r["display_label"]=="managed lost output"
        lost_human += r["display_label"]=="managed lost human output"
    pages+=1
    new=data["next_after"]
    if not new: break
    assert len(rows)==2 and new==seen[-1] and new!=cursor
    cursor=new
    assert pages<1000
expected=open("/fixture/principal-page-expected").read().splitlines()
assert seen==expected and lost==1 and lost_human==1 and pages>1
print("PRINCIPAL_PAGINATION_CLI complete",len(seen),pages)
PYPAGES
deny 2 "$dot" admin principal list --limit 0 --format json
deny 2 "$dot" admin principal list --after bad --format json

ssh-keygen -q -t ed25519 -N '' -f /fixture/principal-key-a
ssh-keygen -q -t ed25519 -N '' -f /fixture/principal-key-b
fp_a=$(ssh-keygen -lf /fixture/principal-key-a.pub | awk '{print $2}')
fp_b=$(ssh-keygen -lf /fixture/principal-key-b.pub | awk '{print $2}')
deny 3 runuser -u dotfixture -- "$dot" admin principal key add --principal "$p1" --key-file /fixture/principal-key-a.pub --format json
deny 3 "$dot" admin principal key add --principal 00000000-0000-4000-8000-0000000000ff --key-file /fixture/principal-key-a.pub --format json
printf 'command="bad" %s\n' "$(cat /fixture/principal-key-a.pub)" > /fixture/principal-malformed.pub
deny 2 "$dot" admin principal key add --principal "$p1" --key-file /fixture/principal-malformed.pub --format json
cmp /fixture/principal-before-keys /etc/dot/authorized_keys
"$dot" admin principal key add --principal "$p1" --key-file /fixture/principal-key-a.pub --format json | tee /fixture/principal-key-a.json
grep -F "$fp_a" /fixture/principal-key-a.json
cp /etc/dot/authorized_keys /fixture/principal-one-assigned
"$dot" admin principal key add --principal "$p1" --key-file /fixture/principal-key-a.pub --format json
cmp /fixture/principal-one-assigned /etc/dot/authorized_keys
deny 3 "$dot" admin principal key add --principal "$p2" --key-file /fixture/principal-key-a.pub --format json
deny 3 "$dot" admin principal key revoke --principal "$p2" --fingerprint "$fp_a" --format json
cmp /fixture/principal-one-assigned /etc/dot/authorized_keys
"$dot" admin principal key add --principal "$p1" --key-file /fixture/principal-key-b.pub --format json | tee /fixture/principal-key-b.json
grep -F "$fp_b" /fixture/principal-key-b.json
"$dot" admin principal key list --principal "$p1" --format json > /fixture/principal-keys.json
grep -F "$fp_a" /fixture/principal-keys.json
grep -F "$fp_b" /fixture/principal-keys.json
# Both new keys bind to p1. Before repository grant, no scoped read.
for k in a b; do
 install -m 0600 -o "$uid" -g "$gid" "/fixture/principal-key-$k" "/client-fs/principal-key-$k"
 printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/principal-key-%s","host_key":"%s","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_id":"%s"}' "$k" "$(awk '{print $2}' /fixture/host.pub)" "$p1" > "/etc/dot/profiles/managed-$k.json"
 chown root:"$gid" "/etc/dot/profiles/managed-$k.json";chmod 0640 "/etc/dot/profiles/managed-$k.json"
done
repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
test -n "$repo"
managed() { local k=$1;shift;runuser -u dotfixture -- "$dot" --remote "managed-$k" "$@"; }
deny 3 managed a strand list --repository "$repo" --format json
runuser -u dotfixture -- "$dot" --remote fixture admin grant --repository "$repo" --principal "$p1" --role operator --format json
managed a strand list --repository "$repo" --format json | tee /fixture/principal-a-read.json
managed b strand list --repository "$repo" --format json | tee /fixture/principal-b-read.json
grep -F '"status":"OK"' /fixture/principal-a-read.json
grep -F '"status":"OK"' /fixture/principal-b-read.json
# Revoke operates without bootstrap DB access. New sessions with revoked
# key cannot authenticate; second key still works; Repository role unchanged.
rm /etc/dot/bootstrap.json
"$dot" admin principal key revoke --principal "$p1" --fingerprint "$fp_a" --format json
# Idempotent retry with unavailable bootstrap DB must re-establish absence.
cp /etc/dot/authorized_keys /fixture/principal-revoked-once
"$dot" admin principal key revoke --principal "$p1" --fingerprint "$fp_a" --format json | tee /fixture/principal-revoked-twice.json
grep -F '"status":"OK"' /fixture/principal-revoked-twice.json
cmp /fixture/principal-revoked-once /etc/dot/authorized_keys
rc=0
managed a strand list --repository "$repo" --format json > /fixture/principal-a-revoked.json || rc=$?
test "$rc" != 0
! grep -F '"status":"OK"' /fixture/principal-a-revoked.json
managed b strand list --repository "$repo" --format json | tee /fixture/principal-b-still-read.json
grep -F '"status":"OK"' /fixture/principal-b-still-read.json
test "$(psql -X -U postgres -Atc "SELECT role FROM dot.repository_grants WHERE repository_id='$repo' AND principal_id='$p1'")" = 2
runuser -u dotfixture -- "$dot" --remote fixture admin revoke --repository "$repo" --principal "$p1" --format json
deny 3 managed b strand list --repository "$repo" --format json
"$dot" admin principal key revoke --principal "$p1" --fingerprint "$fp_b" --format json
cmp /fixture/principal-before-keys /etc/dot/authorized_keys
test "$(stat -c '%u:%a' /etc/dot/authorized_keys)" = "0:644"
test -z "$(ls -A /client-fs/stage)"
echo 'PRINCIPAL_ADMIN_CLI_FIXTURE complete'
