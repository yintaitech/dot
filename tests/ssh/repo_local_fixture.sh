#!/bin/bash
# Real SSH/PG/ext4 check, only in disposable fixture.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
uid=$(id -u dotfixture); gid=$(id -g dotfixture)
chown root:root /client-fs; chmod 0755 /client-fs
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/work /client-fs/stage
install -m 0600 -o "$uid" -g "$gid" /fixture/client /client-fs/client
install -d -m 0755 /etc/dot/profiles
printf '{"version":"2","mode":"trusted-editor","uid":"%s","default_profile":"fixture"}' "$uid" > /etc/dot/client.json
printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/client","host_key":"%s","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_id":"00000000-0000-4000-8000-000000000003"}' "$(awk '{print $2}' /fixture/host.pub)" > /etc/dot/profiles/fixture.json
chown root:"$gid" /etc/dot/client.json /etc/dot/profiles/fixture.json
chmod 0640 /etc/dot/client.json /etc/dot/profiles/fixture.json
dot=/opt/dot/bin/dot
printf '%s' '{"version":"1","database_url":"postgresql://dot_fixture_bootstrap:disposable-bootstrap-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}' > /etc/dot/bootstrap.json
chmod 0600 /etc/dot/bootstrap.json
"$dot" admin repository create --name fixture/local-repo-fixture --admin 00000000-0000-4000-8000-000000000003 --format json
"$dot" admin repository create --name fixture/local-init-fixture --admin 00000000-0000-4000-8000-000000000003 --format json
"$dot" admin repository create --name fixture/operator-bootstrap-fixture --admin 00000000-0000-4000-8000-000000000003 --format json
# The tiny ENOSPC volumes must start with just the intended transaction,
# not a full clone of the shared regression Repository (including large assets).
if [[ ${DOT_E6_RESOURCE_BOUNDARIES:-0} == 1 ]]; then
  for resource in blocks inodes; do
    "$dot" admin repository create --name "fixture/e6-enospc-$resource" --admin 00000000-0000-4000-8000-000000000003 --format json
  done
fi
"$dot" admin namespace create --name alternate --format json > /fixture/namespace-create.json
"$dot" admin repository create --name alternate/local-repo-fixture --admin 00000000-0000-4000-8000-000000000003 --format json > /fixture/namespace-other-repo.json
rc=0;"$dot" admin repository create --name alternate/local-repo-fixture --admin 00000000-0000-4000-8000-000000000003 --format json || rc=$?;test "$rc" != 0
rc=0;"$dot" admin namespace create --name alternate --format json || rc=$?;test "$rc" != 0
rc=0;"$dot" admin repository create --name absent/local-repo-fixture --admin 00000000-0000-4000-8000-000000000003 --format json || rc=$?;test "$rc" != 0

if [[ ${DOT_E6_DURABILITY_RECOVERY:-0} == 1 ]]; then
  "$dot" admin repository create --name fixture/e64-order --admin 00000000-0000-4000-8000-000000000003 --format json
fi
rm /etc/dot/bootstrap.json
run() { runuser -u dotfixture -- "$dot" "$@"; }
root=/client-fs/work/local
empty=/client-fs/work/empty
run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$root" --format json | tee /fixture/local-empty.json
test -d "$root/.dot"
test "$(ls -A "$root")" = ".dot"
run clone dotfixture@127.0.0.1:alternate/local-repo-fixture.dot /client-fs/work/alternate --format json > /fixture/alternate-clone.json
python3 - <<'PY2'
import json
a=json.load(open('/fixture/local-empty.json'))['data']
b=json.load(open('/fixture/alternate-clone.json'))['data']
assert a['repository_id']!=b['repository_id'] and a['member_count']==b['member_count']==0
PY2
rc=0;run clone dotfixture@127.0.0.1:local-repo-fixture.dot /client-fs/work/invalid --format json || rc=$?;test "$rc" = 2
test ! -e /client-fs/work/invalid

edit() { (cd "$root"; run "$@"); }
edit status --format jsonl
rc=0;edit update --format json || rc=$?;test "$rc" = 2
rc=0;edit commit -m forbidden --format json || rc=$?;test "$rc" = 2
install -d -m 0700 -o "$uid" -g "$gid" "$root/customer1"
printf 'first customer\n' > "$root/customer1/profile.md";chown "$uid:$gid" "$root/customer1/profile.md"
edit add customer1 --format json | tee /fixture/local-add.json
grep -F '"status":"OK"' /fixture/local-add.json
edit add customer1 --format json | grep -F ALREADY_MANAGED
edit add customer1 | grep -Fx 'Already managed: customer1'
alternate_root=/client-fs/work/alternate
install -d -m 0700 -o "$uid" -g "$gid" "$alternate_root/human-customer"
(cd "$alternate_root"; run add human-customer) | grep -Fx 'Added: human-customer'
(cd "$alternate_root"; run add human-customer) | grep -Fx 'Already managed: human-customer'
echo 'DOT_HUMAN_ADD complete initial=true repeat=true machine_contract=true'
printf 'first customer\n' | cmp - "$root/customer1/profile.md"
printf '*.tmp\n' > "$root/customer1/.dotignore"
printf 'tracked deleted\n' > "$root/customer1/removed.md"
chown "$uid:$gid" "$root/customer1/.dotignore" "$root/customer1/removed.md"
edit commit customer1 -m 'Initial data' --format json | tee /fixture/local-commit.json
grep -F 'ACCEPTED' /fixture/local-commit.json
# Discard a synthetic abandoned run without remote credentials or history.
expected=$(edit status customer1 --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["base_revision_id"])')
printf 'dirty profile\n' > "$root/customer1/profile.md"
printf 'new draft\n' > "$root/customer1/draft.md"
printf 'retained ignored\n' > "$root/customer1/local.tmp"
rm "$root/customer1/removed.md"
chown "$uid:$gid" "$root/customer1/draft.md" "$root/customer1/local.tmp"
edit freeze customer1 --format json > /fixture/restore-freeze.json
frozen=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["validation_view"]["candidate_path"])' < /fixture/restore-freeze.json)
test -d "$frozen"
restore_authority_rows() {
  local table
  for table in $(psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename"); do
    printf '%s\n' "$table"
    psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT to_jsonb(t)::text FROM dot.$table t ORDER BY to_jsonb(t)::text COLLATE \"C\""
  done
}
restore_authority_rows > /fixture/restore-before.rows
rc=0;edit restore customer1 --expect-base 00000000-0000-4000-8000-000000000099 --format json || rc=$?;test "$rc" = 4
printf 'dirty profile\n' | cmp - "$root/customer1/profile.md"
test -d "$frozen"
if edit restore not-managed --expect-base "$expected" --format json; then exit 1; fi
test ! -e "$root/not-managed"
(
  mv /etc/dot/client.json /etc/dot/client.restore-fixture.json
  trap 'mv /etc/dot/client.restore-fixture.json /etc/dot/client.json' EXIT
  edit restore customer1 --expect-base "$expected" --format json > /fixture/restore-success.json
  (cd "$root/customer1";run restore --expect-base "$expected" --format json)
)
grep -F '"status":"OK"' /fixture/restore-success.json
printf 'first customer\n' | cmp - "$root/customer1/profile.md"
printf 'tracked deleted\n' | cmp - "$root/customer1/removed.md"
printf 'retained ignored\n' | cmp - "$root/customer1/local.tmp"
test ! -e "$root/customer1/draft.md"
test ! -e "$frozen"
restore_authority_rows > /fixture/restore-after.rows
test -s /fixture/restore-before.rows
cmp /fixture/restore-before.rows /fixture/restore-after.rows
edit status customer1 --format json | grep -F '"dirty":false'
echo 'RESTORE_LOCAL_CLI complete exact_base=true remote_config_absent=true ignored_preserved=true exact_authority_rows=true freeze_retired=true'
printf 'new.private\n' > "$root/customer1/.dotignore"
printf 'retained despite proposed rule rollback\n' > "$root/customer1/new.private"
chown "$uid:$gid" "$root/customer1/new.private"
rc=0;edit restore customer1 --expect-base "$expected" --format json || rc=$?
test "$rc" = 7
printf 'new.private\n' | cmp - "$root/customer1/.dotignore"
printf 'retained despite proposed rule rollback\n' | cmp - "$root/customer1/new.private"
rm "$root/customer1/new.private" # remove only the synthetic test obstruction
edit restore customer1 --expect-base "$expected" --format json | grep -F '"status":"OK"'
printf '*.tmp\n' | cmp - "$root/customer1/.dotignore"
printf 'retained ignored\n' | cmp - "$root/customer1/local.tmp"
echo 'RESTORE_IGNORE_CLI complete restored_exact_rule=true retained_exposure_refused=true'

# Two fully independent first-clone attempts target the same pathname.
# A definite no-replace loser must not leave a full private Repo behind.
race=/client-fs/work/clone-race
find /client-fs/work -maxdepth 1 -type d -name '.dot-init-*' -printf '%f\n' | sort > /fixture/clone-race-before
(run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$race" --format json > /fixture/clone-race-a.json)& a=$!
(run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$race" --format json > /fixture/clone-race-b.json)& b=$!
ra=0;wait "$a" || ra=$?
rb=0;wait "$b" || rb=$?
test "$(( (ra==0) + (rb==0) ))" = 1
find /client-fs/work -maxdepth 1 -type d -name '.dot-init-*' -printf '%f\n' | sort > /fixture/clone-race-after
cmp /fixture/clone-race-before /fixture/clone-race-after
cmp "$root/customer1/profile.md" "$race/customer1/profile.md"
(cd "$race";run status customer1 --format json)
echo 'CLONE_NO_REPLACE_LOSER_CLEANUP complete'

edit status customer1 --format json
edit freeze customer1 --format json
edit log customer1 --format json
second=/client-fs/work/local-second
run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$second" --format json | tee /fixture/local-second.json
cmp "$root/customer1/profile.md" "$second/customer1/profile.md"
# Simulate an interrupted publication after the complete directory rename
# but before READY. Only this synthetic new instance is modified here.
instance=$(python3 -c 'import json;print(json.load(open("/fixture/local-empty.json"))["data"]["instance_id"])')
second_instance=$(python3 -c 'import json;print(json.load(open("/fixture/local-second.json"))["data"]["instance_id"])')
rm "$second/.dot/ready"
rc=0;(cd "$second";run status) || rc=$?;test "$rc" != 0
(run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$second" --confirm-instance "$second_instance" --format json > /fixture/confirm-a.json)& a=$!
(run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$second" --confirm-instance "$second_instance" --format json > /fixture/confirm-b.json)& b=$!
wait "$a";wait "$b"
grep -F '"local_state":"READY"' /fixture/confirm-a.json
grep -F '"local_state":"READY"' /fixture/confirm-b.json
rc=0;run clone dotfixture@127.0.0.1:alternate/local-repo-fixture.dot "$second" --confirm-instance "$second_instance" --format json || rc=$?;test "$rc" != 0
rc=0;run clone dotfixture@127.0.0.1:fixture/local-repo-fixture.dot "$second" --confirm-instance "$instance" --format json || rc=$?;test "$rc" != 0
cmp "$root/customer1/profile.md" "$second/customer1/profile.md"

install -d -m 0700 -o "$uid" -g "$gid" "$root/customer2"
edit add customer2 --format json
# Existing clone has no customer2: update must not create or discover.
rc=0;(cd "$second";run update customer2 --format json) || rc=$?;test "$rc" = 2
test ! -e "$second/customer2"
(cd "$second";run checkout customer2 --format json)
test -d "$second/customer2"
printf 'updated\n' > "$root/customer1/profile.md";chown "$uid:$gid" "$root/customer1/profile.md"
edit commit customer1 -m 'update' --format json
(cd "$second";run update customer1) > /fixture/local-update-human.txt
grep -E '^Updated revision .+\(sequence [0-9]+, [0-9]+ assets\)$' /fixture/local-update-human.txt
cmp "$root/customer1/profile.md" "$second/customer1/profile.md"
test "$(cd "$second";run update customer1)" = 'Already up to date.'
(cd "$second";run update customer1 --format json) > /fixture/local-update-noop.json
python3 - <<'PYUP'
import json
v=json.load(open('/fixture/local-update-noop.json'))
assert v['status']=='OK' and v['local_state']=='READY' and v['data']['dirty'] is False
assert 'AlreadyUpToDate' not in v['data'] and 'already_up_to_date' not in v['data']
PYUP
echo 'DOT_HUMAN_UPDATE complete advanced=true same_head=true machine_contract=true'
# Definitive conflict from a distinct clone releases local intent.
install -d -m 0700 -o "$uid" -g "$gid" "$root/customer3" "$second/customer3"
printf 'do not overwrite\n' > "$second/customer3/local.md"; chown "$uid:$gid" "$second/customer3/local.md"
edit add customer3 --format json
rc=0;(cd "$second";run add customer3 --format json) > /fixture/local-conflict.json || rc=$?
test "$rc" = 4;grep -F NAME_CONFLICT /fixture/local-conflict.json
printf 'do not overwrite\n' | cmp - "$second/customer3/local.md"
mv "$second" "$second-moved"
(cd "$second-moved";run status customer1 --format json)
install -d -m 0700 -o "$uid" -g "$gid" "$empty" "$empty/existing"
printf 'retain\n' > "$empty/existing/profile.md";chown "$uid:$gid" "$empty/existing/profile.md"
(cd "$empty";run init dotfixture@127.0.0.1:fixture/local-init-fixture.dot --format json;run add existing --format json)
printf 'retain\n' | cmp - "$empty/existing/profile.md"
# Check actual authority rows and local SQLite format with independent oracles.
repo=$(psql -X -U postgres -Atc "SELECT r.repository_id FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) WHERE r.name='local-repo-fixture' AND n.name='fixture'")
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strands WHERE repository_id='$repo'")" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strand_creation_receipt WHERE repository_id='$repo' AND outcome='REJECTED'")" = 1
# Lost structural-create receipt: exact request persisted server-side,
# no client terminal. Restore the original endpoint and replay Add.
(
  install -m 0755 /fixture/faultproxy /opt/dot/bin/faultproxy
  install -d -m 0700 -o "$uid" -g "$gid" /client-fs/fault-evidence
  profile=/etc/dot/profiles/fixture.json
  cp -p "$profile" /fixture/add-profile-original
  cp -p /etc/dot/authorized_keys /fixture/add-keys-original
  restore_add() { cp -p /fixture/add-profile-original "$profile";cp -p /fixture/add-keys-original /etc/dot/authorized_keys; }
  trap restore_add EXIT
  install -d -m 0700 -o "$uid" -g "$gid" "$root/lost-add"
  printf 'existing data\n' > "$root/lost-add/facts.md";chown "$uid:$gid" "$root/lost-add/facts.md"
  ssh-keygen -q -t ed25519 -N '' -f /fixture/add-fault-key
  install -m 0600 -o "$uid" -g "$gid" /fixture/add-fault-key /client-fs/add-fault-key
  printf 'restrict,command="/opt/dot/bin/faultproxy lost-add-end 00000000-0000-4000-8000-000000000003" %s\n' "$(cat /fixture/add-fault-key.pub)" >> /etc/dot/authorized_keys
  sed -i 's@/client-fs/client"@/client-fs/add-fault-key"@' "$profile"
  rc=0;(cd "$root";run add lost-add --format json)>/fixture/add-lost.json || rc=$?
  test "$rc" = 5;grep -F '"status":"UNKNOWN"' /fixture/add-lost.json
  test -s /client-fs/fault-evidence/lost-add-end
  restore_add
  python3 - "$root" <<'PY3'
import json,sqlite3,sys
r=json.load(open('/client-fs/fault-evidence/lost-add-end'))
c=sqlite3.connect(f'file:{sys.argv[1]}/.dot/registry.sqlite?mode=ro',uri=True)
row=c.execute("select request_id,body from add_intent").fetchone()
assert row[0]==r['query']['request_id']
assert json.loads(row[1])['request']['strand_id']==r['query']['strand_id']
PY3
  (cd "$root";run add lost-add --format json)>/fixture/add-replayed.json
  grep -F '"status":"OK"' /fixture/add-replayed.json
  printf 'existing data\n' | cmp - "$root/lost-add/facts.md"
  test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strands WHERE repository_id='$repo' AND name='lost-add'")" = 1
  test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strand_creation_receipt WHERE repository_id='$repo' AND name='lost-add'")" = 1
  echo 'ADD_LOST_RECEIPT complete'
)
install -d -m 0700 -o "$uid" -g "$gid" "$root/concurrent-add"
(cd "$root";run add concurrent-add --format json)>/fixture/add-a.json & a=$!
(cd "$root";run add concurrent-add --format json)>/fixture/add-b.json & b=$!
wait "$a";wait "$b"
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strands WHERE repository_id='$repo' AND name='concurrent-add'")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strand_creation_receipt WHERE repository_id='$repo' AND name='concurrent-add'")" = 1
echo 'ADD_CONCURRENT complete'
# Faults cover both an unknown result and authoritative acceptance with
# incomplete local finalization. Never abandon or resolve either via restore.
for mode in before-control finalize-read; do (
  profile=/etc/dot/profiles/fixture.json
  cp -p "$profile" /fixture/restore-pending-profile
  cp -p /etc/dot/authorized_keys /fixture/restore-pending-keys
  restore_pending_config() { cp -p /fixture/restore-pending-profile "$profile";cp -p /fixture/restore-pending-keys /etc/dot/authorized_keys; }
  trap restore_pending_config EXIT
  target=concurrent-add; want=5; outcome=UNKNOWN; phase=PENDING
  if test "$mode" = finalize-read; then target=customer2; want=7; outcome=ACCEPTED; phase=FINALIZATION_REQUIRED; fi
  evidence=/fixture/restore-$mode
  marker=/client-fs/fault-evidence/$mode
  test ! -e "$marker"
  test ! -e "$marker-snapshot"
  pending_base=$(edit status "$target" --format json | python3 -c 'import json,sys; print(json.load(sys.stdin)["data"]["base_revision_id"])')
  printf 'pending local draft\n' > "$root/$target/pending.md"
  chown "$uid:$gid" "$root/$target/pending.md"
  ssh-keygen -q -t ed25519 -N '' -f "$evidence-key"
  install -m 0600 -o "$uid" -g "$gid" "$evidence-key" "/client-fs/restore-$mode-key"
  printf 'restrict,command="/opt/dot/bin/faultproxy %s 00000000-0000-4000-8000-000000000003" %s\n' "$mode" "$(cat "$evidence-key.pub")" >> /etc/dot/authorized_keys
  sed -i "s@/client-fs/client\"@/client-fs/restore-$mode-key\"@" "$profile"
  rc=0;edit commit "$target" -m 'restore must not cancel this' --format json > "$evidence-commit.json" || rc=$?
  test "$rc" = "$want"
  grep -F "\"authority_outcome\":\"$outcome\"" "$evidence-commit.json"
  request_id=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["request"]["request_id"])' < "$evidence-commit.json")
  grep -F "\"request_id\":\"$request_id\"" "$marker"
  mv "$marker" "$evidence-wire.json"
  if test "$mode" = finalize-read; then
    revision_id=$(python3 -c 'import json,sys; print(json.load(sys.stdin)["accepted"]["revision_id"])' < "$evidence-commit.json")
    grep -F "\"revision_id\":\"$revision_id\"" "$marker-snapshot"
    mv "$marker-snapshot" "$evidence-snapshot-wire.json"
  fi
  restore_pending_config
  edit status "$target" --format json > "$evidence-before.json"
  grep -F "\"local_state\":\"$phase\"" "$evidence-before.json"
  restore_authority_rows > "$evidence-before.rows"
  rc=0;edit restore "$target" --expect-base "$pending_base" --format json || rc=$?
  test "$rc" = 7
  edit status "$target" --format json > "$evidence-after.json"
  cmp "$evidence-before.json" "$evidence-after.json"
  printf 'pending local draft\n' | cmp - "$root/$target/pending.md"
  restore_authority_rows > "$evidence-after.rows"
  cmp "$evidence-before.rows" "$evidence-after.rows"
  printf 'RESTORE_UNRESOLVED_CLI complete phase=%s exact_authority_rows=true live_bytes_preserved=true\n' "$phase"
); done
python3 - "$root" "$second-moved" <<'PY'
import sqlite3,sys
from pathlib import Path
for p in sys.argv[1:]:
 c=sqlite3.connect(f'file:{p}/.dot/registry.sqlite?mode=ro',uri=True)
 assert c.execute('pragma user_version').fetchone()==(4,)
 assert {r[0] for r in c.execute("select name from sqlite_schema where type='table'")}=={'repo_meta','workspace','add_intent','checkout_intent'}
 assert c.execute('select count(*) from add_intent').fetchone()==(0,)
 assert c.execute('select count(*) from checkout_intent').fetchone()==(0,)
 assert all((Path(p)/row[0]).is_dir() for row in c.execute("select name from workspace where phase='REGISTERED'"))
print("LOCAL_REPOSITORY_SQLITE oracle complete")
PY
(cd "$root";run admin registry verify)
echo 'REPO_LOCAL_SSH_FIXTURE complete'
