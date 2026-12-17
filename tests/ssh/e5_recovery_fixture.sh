#!/bin/bash
# Disposable PG17/TLS/SSH recovery drill only. No provider or production access.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_E5_RECOVERY_FIXTURE:-}" = 1
test "$(id -u)" = 0
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
test -s /fixture/sshd.pid
old_pid=$(cat /fixture/sshd.pid)
uid=$(id -u dotfixture); gid=$(id -g dotfixture)
owner=00000000-0000-4000-8000-000000000003
revoked=00000000-0000-4000-8000-0000000000e5
repo=00000000-0000-4000-8000-000000000001
old_authority=11111111-1111-4111-8111-111111111111
old_activation=22222222-2222-4222-8222-222222222222
old_hash=$(awk '{print $2}' /fixture/host.pub | base64 -d | sha256sum | cut -d' ' -f1)
original="v1:$old_authority:$old_activation:$old_hash"
barrier=00000000-0000-4000-8000-0000000000e6
unknown=00000000-0000-4000-8000-0000000000e7
out=/fixture/e5; mkdir -m 700 "$out"
root=/client-fs/work/e5-original
bash /src/tests/scale/repo_local_client_setup.sh
run() { runuser -u dotfixture -- /opt/dot/bin/dot "$@"; }
edit() { (cd "$root"; run "$@"); }
q() { local database=$1;shift; psql -X -U postgres -d "$database" -v ON_ERROR_STOP=1 -At "$@"; }
field() { python3 -c 'import json,sys,functools;print(functools.reduce(lambda v,k:v[k],sys.argv[2:],json.load(open(sys.argv[1]))))' "$@"; }
# Immutable, independent complete row comparison (plain operational SQL,
# not a new authoritative export protocol); include all Add receipts.
capture() {
 local db=$1 table
 for table in $(q "$db" -c "SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename COLLATE \"C\""); do
   printf '%s\n' "$table"
   q "$db" -c "SELECT to_jsonb(t)::text FROM dot.$table AS t ORDER BY to_jsonb(t)::text COLLATE \"C\""
 done
}
# Setup only: a second principal and a separate Repository with an
# unverified authorization scope. No direct immutable history insertion.
q postgres <<SQL
SET ROLE dot_bootstrap;
INSERT INTO dot.principals VALUES ('$revoked','e5-revocable-synthetic');
INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES ('00000000-0000-4000-8000-0000000000e8','e5-withheld','00000000-0000-4000-8000-0000000000f1');
INSERT INTO dot.repository_grants VALUES ('00000000-0000-4000-8000-0000000000e8','$owner',3), ('00000000-0000-4000-8000-0000000000e8','$revoked',2);
RESET ROLE;
SQL
run admin grant --remote fixture --repository "$repo" --principal "$revoked" --role operator --format json > "$out/grant.json"
run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$root" --format json > "$out/clone.json"
rejectroot=/client-fs/work/e5-original-reject
run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$rejectroot" --format json > "$out/reject-clone.json"
install -d -m 0700 -o "$uid" -g "$gid" "$root/customer"
printf 'early accepted\n' > "$root/customer/facts.md";chown "$uid:$gid" "$root/customer/facts.md"
edit add customer --format json > "$out/add.json"
strand=$(field "$out/add.json" scope strand_id)
edit commit customer -m 'E5 early accepted' --format json > "$out/early-commit.json"
grep -F '"authority_outcome":"ACCEPTED"' "$out/early-commit.json"
# Extract exact key from actual authoritative database observer; CLI
# response separately proves accepted status; independent row oracle.
early=$(q postgres -c "SELECT request_id FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand' AND outcome=1")
test -n "$early"
capture postgres > "$out/early.rows"
pg_dump -U postgres -d postgres --format=custom --file="$out/early.dump"
# Actual post-backup accepted commit, barrier, revocation and Add receipt.
printf 'later accepted\n' > "$root/customer/facts.md"
edit commit customer -m 'E5 later accepted' --format json > "$out/later-commit.json"
grep -F '"authority_outcome":"ACCEPTED"' "$out/later-commit.json"
later=$(q postgres -c "SELECT request_id FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand' AND outcome=1 AND accepted_seq=2")
test -n "$later";test "$later" != "$early"
recover() { run "$1" --remote fixture --authority "$2" --repository "$repo" --strand "$strand" --owner "$owner" --request "$3" --format json; }
recover resolve "$original" "$barrier" > "$out/barrier.json"
grep -F '"authority_outcome":"NOT_ACCEPTED"' "$out/barrier.json"
rc=0;recover result "$original" "$unknown" > "$out/unknown.json" || rc=$?;test "$rc" = 5;grep -F '"authority_outcome":"UNKNOWN"' "$out/unknown.json"
run admin revoke --remote fixture --repository "$repo" --principal "$revoked" --format json > "$out/revoked.json"
install -d -m 0700 -o "$uid" -g "$gid" "$root/later-added"
edit add later-added --format json > "$out/later-add.json"
# Drop only a real terminal END using the existing isolated fault adapter.
# Retain the original local Add intent and independent exact receipt bytes.
install -m 0755 /fixture/faultproxy /opt/dot/bin/faultproxy
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/fault-evidence
lost_add() (
 local localroot=$1 name=$2 mode=$3 tag=$4 profile=/etc/dot/profiles/fixture.json
 cp -p "$profile" "$out/$tag-profile";cp -p /etc/dot/authorized_keys "$out/$tag-keys"
 restore_add() { cp -p "$out/$tag-profile" "$profile";cp -p "$out/$tag-keys" /etc/dot/authorized_keys; }
 trap restore_add EXIT
 install -d -m 0700 -o "$uid" -g "$gid" "$localroot/$name"
 printf 'preserve %s\n' "$tag" > "$localroot/$name/facts.md";chown "$uid:$gid" "$localroot/$name/facts.md"
 ssh-keygen -q -t ed25519 -N '' -f "$out/$tag-fault-key"
 install -m 0600 -o "$uid" -g "$gid" "$out/$tag-fault-key" "/client-fs/$tag-key"
 printf 'restrict,command="/opt/dot/bin/faultproxy %s %s" %s\n' "$mode" "$owner" "$(cat "$out/$tag-fault-key.pub")" >> /etc/dot/authorized_keys
 sed -i "s@/client-fs/client\"@/client-fs/$tag-key\"@" "$profile"
 rc=0;(cd "$localroot";run add "$name" --format json)> "$out/$tag-lost.json" || rc=$?
 test "$rc" = 5;grep -F '"status":"UNKNOWN"' "$out/$tag-lost.json"
 test -s "/client-fs/fault-evidence/$mode";mv "/client-fs/fault-evidence/$mode" "$out/$tag-receipt.json"
 python3 - "$localroot" "$out/$tag-receipt.json" "$out/$tag-intent.json" <<'PYADD'
import json,sqlite3,sys
root,receipt,output=sys.argv[1:];r=json.load(open(receipt));q=r['query']
with sqlite3.connect(f'file:{root}/.dot/registry.sqlite?mode=ro',uri=True) as c:
 row=c.execute('SELECT body FROM add_intent WHERE request_id=?',(q['request_id'],)).fetchone()
 assert row is not None; intent=json.loads(row[0]);assert intent['request']==q and intent.get('terminal') is None
 open(output,'w').write(row[0].decode() if isinstance(row[0],bytes) else row[0])
PYADD
)
lost_add "$root" lost-created lost-add-end created
lost_add "$rejectroot" customer lost-add-rejected-end rejected
lost_add "$root" lost-retired lost-add-end retired

# Create a separate read-only verification login, forced TLS. Backup
# privileges are actually retained on restore; no runtime superuser.
q postgres <<'SQL'
CREATE ROLE dot_fixture_verify LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD 'disposable-verify-only';
GRANT USAGE ON SCHEMA dot TO dot_fixture_verify;
GRANT SELECT ON ALL TABLES IN SCHEMA dot TO dot_fixture_verify;
SQL
{ printf 'hostssl all dot_fixture_verify 127.0.0.1/32 scram-sha-256\nhostnossl all dot_fixture_verify 127.0.0.1/32 reject\nhostssl all dot_fixture_login 127.0.0.1/32 scram-sha-256\nhostnossl all dot_fixture_login 127.0.0.1/32 reject\n'; cat /var/lib/postgresql/data/pg_hba.conf; } > "$out/verify-hba"
install -m 0600 -o postgres "$out/verify-hba" /var/lib/postgresql/data/pg_hba.conf
q postgres -c 'SELECT pg_reload_conf()' | grep -qx t
# Fence the source and drain every session before taking final backup.
fence() {
 local db=$1 pid=$2
 sed -i -E 's/"enabled":[[:space:]]*true/"enabled":false/' /etc/dot/authority.json
 kill "$pid"
 for i in $(seq 1 50);do if ! kill -0 "$pid" 2>/dev/null;then break;fi;sleep 0.1;done
 # Parent fixture owns original sshd process; listener disappearance, role
 # disable and independent SQL drain, not a claim about remote infrastructure.
 q "$db" -c 'ALTER ROLE dot_fixture_login NOLOGIN; ALTER ROLE dot_fixture_bootstrap NOLOGIN;'
 q "$db" -c "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()"
 # Terminate sends a signal; actual session exit is asynchronous.
 for i in $(seq 1 100);do
   if test "$(q "$db" -c 'SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()')" = 0;then break;fi
   sleep 0.1
 done
 test "$(q "$db" -c 'SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()')" = 0
 test "$(q "$db" -c "SELECT count(*) FROM pg_roles WHERE rolname IN ('dot_fixture_login','dot_fixture_bootstrap') AND NOT rolcanlogin")" = 2
 # Independent actual reconnect denial for both old login roles.
 for login in dot_fixture_login dot_fixture_bootstrap;do
   password=disposable-test-only;[ "$login" != dot_fixture_bootstrap ] || password=disposable-bootstrap-only
   if PGCONNECT_TIMEOUT=2 PGPASSWORD="$password" psql -X "postgresql://$login@127.0.0.1:5432/$db?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem" -v ON_ERROR_STOP=1 -Atc 'SELECT 1' > "$out/$db-$login-fenced" 2>&1;then exit 1;fi
   grep -F 'not permitted to log in' "$out/$db-$login-fenced"
 done
 echo 'E5_SESSION_DRAIN_AND_OLD_LOGIN_DENIED complete'

}
# Exact host config binding to an isolated restored target, still closed.
config() {
 local db=$1 authority=$2 activation=$3 hash=$4
 python3 - "$db" "$authority" "$activation" "$hash" <<'PY'
import json,sys
p='/etc/dot/authority.json';d=json.load(open(p));db,a,b,h=sys.argv[1:];d.update(enabled=False,authority_id=a,activation_id=b,host_key_sha256=h,database_url=f'postgresql://dot_fixture_login:disposable-test-only@127.0.0.1:5432/{db}?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem');open(p,'w').write(json.dumps(d))
PY
 printf '{"version":"1","authority_id":"%s","activation_id":"%s","database_url":"postgresql://dot_fixture_verify:disposable-verify-only@127.0.0.1:5432/%s?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem","maintenance_evidence":"disposable-E5-fenced-restore"}' "$authority" "$activation" "$db" > /etc/dot/offline-verify.json
 chmod 0600 /etc/dot/offline-verify.json
}
verify() { /opt/dot/bin/dot verify --authority --format json > "$out/$1.verify";grep -F '"integrity":"VERIFIED"' "$out/$1.verify";grep -F '"continuity_verified":false' "$out/$1.verify"; }
# Disable admission without fencing: offline verifier must still refuse.
config postgres "$old_authority" "$old_activation" "$old_hash"
rc=0;/opt/dot/bin/dot verify --authority --format json > "$out/unfenced.verify" || rc=$?
test "$rc" = 3;grep -F '"status":"MAINTENANCE_REQUIRED"' "$out/unfenced.verify"
echo 'E5_UNFENCED_RESTORE denied'
fence postgres "$old_pid"
config postgres "$old_authority" "$old_activation" "$old_hash";verify source
capture postgres > "$out/final.rows";pg_dump -U postgres -d postgres --format=custom --file="$out/final.dump"
sha256sum "$out/early.dump" "$out/final.dump" "$out/early.rows" "$out/final.rows"
# Keep original complete database fenced, then restore both distinct DBs.
q template1 -c 'ALTER DATABASE postgres ALLOW_CONNECTIONS false'
test "$(q template1 -c "SELECT datallowconn FROM pg_database WHERE datname='postgres'")" = f
createdb -U postgres --maintenance-db=template1 dot_e5_complete;pg_restore -U postgres --exit-on-error -d dot_e5_complete "$out/final.dump"
createdb -U postgres --maintenance-db=template1 dot_e5_stale;pg_restore -U postgres --exit-on-error -d dot_e5_stale "$out/early.dump"
capture dot_e5_complete > "$out/complete.rows";cmp "$out/final.rows" "$out/complete.rows"
capture dot_e5_stale > "$out/stale.rows";cmp "$out/early.rows" "$out/stale.rows"
! cmp -s "$out/final.rows" "$out/stale.rows"
test "$(q dot_e5_complete -c "SELECT count(*) FROM dot.request_results WHERE request_id='$later' AND outcome=1")" = 1
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.request_results WHERE request_id IN ('$later','$barrier')")" = 0
test "$(q dot_e5_complete -c "SELECT count(*) FROM dot.repository_grants WHERE repository_id='$repo' AND principal_id='$revoked'")" = 0
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.repository_grants WHERE repository_id='$repo' AND principal_id='$revoked'")" = 1
# Stale backup is internally valid but external comparison rejects continuity.
# The read-only verifier grant was created after stale backup; re-establish
# just this maintenance grant before verification (not business access).
q dot_e5_stale -c 'GRANT USAGE ON SCHEMA dot TO dot_fixture_verify; GRANT SELECT ON ALL TABLES IN SCHEMA dot TO dot_fixture_verify;'
config dot_e5_stale "$old_authority" "$old_activation" "$old_hash"
# Corruption injected only into the disposable stale restore, never into
# the source or a complete recovery candidate. Valid shape, changed bytes.
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'early accepted\\n','UTF8')")" = 1
q dot_e5_stale -c "UPDATE dot.contents SET bytes=convert_to(E'Early accepted\\n','UTF8') WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'early accepted\\n','UTF8')"
rc=0;/opt/dot/bin/dot verify --authority --format json > "$out/corrupt.verify" || rc=$?
test "$rc" = 6;grep -F '"status":"INTEGRITY_ERROR"' "$out/corrupt.verify"
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'Early accepted\\n','UTF8')")" = 1
# Recreate this one deliberately modified fixture byte string from the
# independent known early input, and verify exact full rows again.
q dot_e5_stale -c "UPDATE dot.contents SET bytes=convert_to(E'early accepted\\n','UTF8') WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'Early accepted\\n','UTF8')"
capture dot_e5_stale > "$out/stale-repaired.rows";cmp "$out/early.rows" "$out/stale-repaired.rows"
echo 'E5_CORRUPT_RESTORE rejected_without_repair'
# Same-length invalid Add digest in an actual restored database.
old_add_digest=$(q dot_e5_stale -c "SELECT encode(request_digest,'hex') FROM dot.strand_creation_receipt WHERE repository_id='$repo' AND proposed_strand_id='$strand' AND outcome='CREATED'")
test "${#old_add_digest}" = 64
bad_add_digest=$(printf '%064d' 0)
q dot_e5_stale -c "UPDATE dot.strand_creation_receipt SET request_digest=decode('$bad_add_digest','hex') WHERE repository_id='$repo' AND proposed_strand_id='$strand' AND outcome='CREATED'"
rc=0;/opt/dot/bin/dot verify --authority --format json > "$out/corrupt-add.verify" || rc=$?
test "$rc" = 6;grep -F '"status":"INTEGRITY_ERROR"' "$out/corrupt-add.verify"
test "$(q dot_e5_stale -c "SELECT encode(request_digest,'hex') FROM dot.strand_creation_receipt WHERE repository_id='$repo' AND proposed_strand_id='$strand' AND outcome='CREATED'")" = "$bad_add_digest"
q dot_e5_stale -c "UPDATE dot.strand_creation_receipt SET request_digest=decode('$old_add_digest','hex') WHERE repository_id='$repo' AND proposed_strand_id='$strand' AND outcome='CREATED'"
capture dot_e5_stale > "$out/stale-add-repaired.rows";cmp "$out/early.rows" "$out/stale-add-repaired.rows"
echo 'E5_CORRUPT_ADD_RECEIPT rejected_without_repair'

if [[ ${DOT_E6_DURABILITY_RECOVERY:-0} == 1 ]]; then
  # Assemble a genuinely mixed image from two actual logical restores.
  # Both digests are authentic bytes, but the newer one is not the digest
  # of the older revision/transaction it would be paired with.
  early_digest=$(q dot_e5_stale -c "SELECT encode(change_digest,'hex') FROM dot.revisions WHERE repository_id='$repo' AND strand_id='$strand' AND seq=1")
  later_digest=$(q dot_e5_complete -c "SELECT encode(change_digest,'hex') FROM dot.revisions WHERE repository_id='$repo' AND strand_id='$strand' AND seq=2")
  [[ "$early_digest" =~ ^[a-f0-9]{64}$ && "$later_digest" =~ ^[a-f0-9]{64}$ ]]
  test "$early_digest" != "$later_digest"
  q dot_e5_stale -c "UPDATE dot.revisions SET change_digest=decode('$later_digest','hex') WHERE repository_id='$repo' AND strand_id='$strand' AND seq=1"
  capture dot_e5_stale > "$out/mixed-before.rows"
  rc=0;/opt/dot/bin/dot verify --authority --format json > "$out/mixed.verify" || rc=$?
  test "$rc" = 6;grep -F '"status":"INTEGRITY_ERROR"' "$out/mixed.verify"
  capture dot_e5_stale > "$out/mixed-after.rows"
  cmp "$out/mixed-before.rows" "$out/mixed-after.rows"
  q dot_e5_stale -c "UPDATE dot.revisions SET change_digest=decode('$early_digest','hex') WHERE repository_id='$repo' AND strand_id='$strand' AND seq=1"
  capture dot_e5_stale > "$out/unmixed.rows";cmp "$out/early.rows" "$out/unmixed.rows"
  echo 'E6_I03_MIXED_BACKUP actual_two_restores=true authentic_misbound_digest=true rejected_without_mutation=true'
fi

verify stale
config dot_e5_complete "$old_authority" "$old_activation" "$old_hash";verify complete
printf 'E5_COMPLETE_RESTORE exact_tables=all accepted_X=present barrier_Y=present revoked_grant=absent\n'
printf 'E5_STALE_RESTORE internally_valid=true continuity=false accepted_X=missing barrier_Y=missing stale_grant=present\n'
# Only an exact, externally compared complete restore gets a successor edge.
activate() {
 local db=$1 a=$2 b=$3 tag=$4
 ssh-keygen -q -t ed25519 -N '' -f "$out/$tag-host"
 local key hash
 key=$(awk '{print $2}' "$out/$tag-host.pub");hash=$(printf '%s' "$key"|base64 -d|sha256sum|cut -d' ' -f1)
 config "$db" "$a" "$b" "$hash"
 printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/client","host_key":"%s","authority_id":"%s","activation_id":"%s","principal_id":"%s"}' "$key" "$a" "$b" "$owner" > /etc/dot/profiles/fixture.json
 chown root:"$gid" /etc/dot/profiles/fixture.json;chmod 0640 /etc/dot/profiles/fixture.json
 active="v1:$a:$b:$hash"
 verify "$tag-closed"
 sed "s@/fixture/host\$@$out/$tag-host@" /fixture/sshd_config > "$out/$tag-sshd"
}
open_target() {
 local db=$1 tag=$2
 q "$db" -c 'ALTER ROLE dot_fixture_login LOGIN'
 sed -i 's/"enabled": false/"enabled": true/' /etc/dot/authority.json
 /usr/sbin/sshd -t -f "$out/$tag-sshd"
 /usr/sbin/sshd -D -f "$out/$tag-sshd" -E "$out/$tag-sshd.log" & active_pid=$!
 for i in $(seq 1 50);do kill -0 "$active_pid";if grep -q 'Server listening on 127.0.0.1 port 2222' "$out/$tag-sshd.log";then return;fi;sleep 0.1;done
 return 1
}
activate dot_e5_complete "$old_authority" 22222222-2222-4222-8222-222222222223 complete
chain=/etc/dot/succession-$old_authority.json
printf '{"authority_id":"%s","records":[{"predecessor":"%s","successor":"%s","host":"127.0.0.1","port":"2222","user":"dotfixture","evidence":"fenced-source-complete-pg-dump-and-exact-row-comparison","approved":true,"fenced":true,"verified":true}]}' "$old_authority" "$original" "$active" > "$chain"
chown root:"$gid" "$chain";chmod 0640 "$chain";sync -f "$chain"
open_target dot_e5_complete complete
if [[ ${DOT_E6_DURABILITY_RECOVERY:-0} == 1 ]]; then
  cp -p "$chain" "$out/succession-approved.json"
  for prerequisite in approved fenced verified; do
    sed "s/\"$prerequisite\":true/\"$prerequisite\":false/" "$out/succession-approved.json" > "$chain"
    grep -F "\"$prerequisite\":false" "$chain"
    for command in result resolve; do
      rc=0;recover "$command" "$original" "$later" > "$out/without-$prerequisite-$command.json" || rc=$?
      test "$rc" = 5
      grep -F '"reason":"AUTHORITY_UNVERIFIED"' "$out/without-$prerequisite-$command.json"
    done
  done
  cp -p "$out/succession-approved.json" "$chain"
  capture dot_e5_complete > "$out/preconditions-after.rows";cmp "$out/final.rows" "$out/preconditions-after.rows"
  echo 'E6_I03_SUCCESSION_PREREQUISITES missing_approval_fence_or_verification_denied=true original_terminal_unchanged=true'
fi
recover result "$original" "$later" > "$out/complete-accepted.json";grep -F '"authority_outcome":"ACCEPTED"' "$out/complete-accepted.json"
recover result "$original" "$barrier" > "$out/complete-barrier.json";grep -F '"reason":"RESOLVED"' "$out/complete-barrier.json"
rc=0;recover result "$original" "$unknown" > "$out/complete-unknown.json" || rc=$?;test "$rc" = 5;grep -F '"authority_outcome":"UNKNOWN"' "$out/complete-unknown.json"
edit update customer --format json > "$out/complete-update.json";printf 'later accepted\n'|cmp - "$root/customer/facts.md"
# Replaying both distinct original Add keys through the restored SSH
# endpoint must reproduce the exact saved terminal, not allocate anything.
edit add lost-created --format json > "$out/created-replayed.json"
test "$(field "$out/created-replayed.json" scope strand_id)" = "$(field "$out/created-receipt.json" query strand_id)"
test "$(field "$out/created-replayed.json" data revision_id)" = "$(field "$out/created-receipt.json" genesis_revision_id)"
rc=0;(cd "$rejectroot";run add customer --format json)> "$out/rejected-replayed.json" || rc=$?
test "$rc" = 4;grep -F NAME_CONFLICT "$out/rejected-replayed.json"
printf 'preserve rejected\n'|cmp - "$rejectroot/customer/facts.md"
capture dot_e5_complete > "$out/complete-after-add.rows";cmp "$out/final.rows" "$out/complete-after-add.rows"
echo 'E5_CONTINUOUS_ADD_REPLAY created_original_genesis=true rejected_original_barrier=true no_new_rows=true'
echo 'E5_CONTINUOUS_SUCCESSOR complete'
fence dot_e5_complete "$active_pid";wait "$active_pid" || true
q template1 -c 'ALTER DATABASE dot_e5_complete ALLOW_CONNECTIONS false'
test "$(q template1 -c "SELECT datallowconn FROM pg_database WHERE datname='dot_e5_complete'")" = f
# Controlled-loss restart: new lineage, no successor edge, remove stale
# business grants (operator fixture maintenance), regrant only scope A.
q dot_e5_stale <<SQL
SET ROLE dot_runtime;
DELETE FROM dot.repository_grants;
INSERT INTO dot.repository_grants VALUES ('$repo','$owner',3);
RESET ROLE;
SQL
test "$(q dot_e5_stale -c 'SELECT count(*) FROM dot.repository_grants')" = 1
new_authority=33333333-3333-4333-8333-333333333333
activate dot_e5_stale "$new_authority" 44444444-4444-4444-8444-444444444444 loss
test ! -e "/etc/dot/succession-$new_authority.json"
open_target dot_e5_stale loss
for request in "$early" "$later" "$barrier" "$unknown";do
  for command in result resolve;do
    rc=0;recover "$command" "$original" "$request" > "$out/loss-$command-$request.json" || rc=$?
    test "$rc" = 5;grep -F '"reason":"AUTHORITY_UNVERIFIED"' "$out/loss-$command-$request.json"
  done
done
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.request_results WHERE request_id IN ('$later','$barrier','$unknown')")" = 0
rc=0;edit update customer --format json > "$out/loss-old-update.json" || rc=$?;test "$rc" != 0;printf 'later accepted\n'|cmp - "$root/customer/facts.md"
rc=0;run clone dotfixture@127.0.0.1:fixture/e5-withheld.dot /client-fs/work/withheld --format json > "$out/withheld.json" || rc=$?;test "$rc" != 0;test ! -e /client-fs/work/withheld
retired_request=$(field "$out/retired-receipt.json" query request_id)
rc=0;edit add lost-retired --format json > "$out/retired-add-denied.json" || rc=$?;test "$rc" != 0
python3 - "$root" "$retired_request" "$out/retired-intent.json" <<'PYADD'
import json,sqlite3,sys
root,request,preserved=sys.argv[1:]
with sqlite3.connect(f'file:{root}/.dot/registry.sqlite?mode=ro',uri=True) as c:
 row=c.execute('SELECT body FROM add_intent WHERE request_id=?',(request,)).fetchone()
 assert row and json.loads(row[0])==json.load(open(preserved))
PYADD
printf 'preserve retired\n'|cmp - "$root/lost-retired/facts.md"
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.strand_creation_receipt WHERE request_id='$retired_request'")" = 0
echo 'E5_RETIRED_ADD blocked_original_intent_preserved'
new=/client-fs/work/e5-new-lineage
run clone dotfixture@127.0.0.1:fixture/synthetic.dot "$new" --format json > "$out/new-clone.json";printf 'early accepted\n'|cmp - "$new/customer/facts.md"
install -d -m 0700 -o "$uid" -g "$gid" "$new/fresh-after-loss"
(cd "$new";run add fresh-after-loss --format json)> "$out/new-add.json"
new_strand=$(field "$out/new-add.json" scope strand_id);new_genesis=$(field "$out/new-add.json" data revision_id)
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.strand_creation_receipt WHERE repository_id='$repo' AND proposed_strand_id='$new_strand' AND genesis_revision_id='$new_genesis' AND original_authority_binding='$active' AND outcome='CREATED'")" = 1
echo 'E5_FRESH_LINEAGE_ADD created'
printf 'new lineage independently approved\n' > "$new/customer/facts.md"
(cd "$new";run commit customer -m 'E5 fresh lineage work' --format json) > "$out/new-commit.json";grep -F '"authority_outcome":"ACCEPTED"' "$out/new-commit.json"
test "$(q dot_e5_stale -c "SELECT count(*) FROM dot.request_results WHERE request_id IN ('$later','$barrier','$unknown')")" = 0
printf 'later accepted\n'|cmp - "$root/customer/facts.md"
fence dot_e5_stale "$active_pid";wait "$active_pid" || true
verify loss-final
printf 'E5_CONTROLLED_LOSS old_keys=unknown old_bytes=retained stale_grants=removed withheld_repo=denied new_lineage=accepted\n'
echo 'E5_LOCAL_RECOVERY_FIXTURE complete'
