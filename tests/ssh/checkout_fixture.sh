#!/bin/bash
# Only inside disposable SSH/TLS/PG integration fixture.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
test -z "$(ls -A /client-fs)"
uid=$(id -u dotfixture)
gid=$(id -g dotfixture)
chown root:root /client-fs
chmod 0755 /client-fs
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/registry /client-fs/stage /client-fs/work
install -m 0600 -o "$uid" -g "$gid" /fixture/client /client-fs/client
install -d -m 0755 /etc/dot/profiles
read -r dev ino < <(stat -c '%d %i' /client-fs/registry)
exec {fd}</client-fs/registry
mount=$(awk '/^mnt_id:/{print $2}' "/proc/$$/fdinfo/$fd")
exec {fd}<&-
test -n "$mount"
printf '{"version":"1","mode":"trusted-editor","uid":"%s","registry":"/client-fs/registry","device":"%s","inode":"%s","mount":"%s","stage":"/client-fs/stage","workspace_parent":"/client-fs/work","default_profile":"fixture"}' "$uid" "$dev" "$ino" "$mount" > /etc/dot/client.json
printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/client","host_key":"%s","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_id":"00000000-0000-4000-8000-000000000003"}' "$(awk '{print $2}' /fixture/host.pub)" > /etc/dot/profiles/fixture.json
chown root:"$gid" /etc/dot/client.json /etc/dot/profiles/fixture.json
chmod 0640 /etc/dot/client.json /etc/dot/profiles/fixture.json
runuser -u dotfixture -- /opt/dot/bin/dot admin registry init
runuser -u dotfixture -- /opt/dot/bin/dot admin registry verify
checkout() {
  runuser -u dotfixture -- /opt/dot/bin/dot --format json checkout --remote fixture --repository 00000000-0000-4000-8000-000000000001 --strand 00000000-0000-4000-8000-000000000002 --revision "$1" --workspace "$2"
}
# Historical R6, not head R7. Independent exact bytes from Python fixture.
checkout 00000000-0000-4000-8000-00000000003c /client-fs/work/r6 > /fixture/checkout.json
grep -F '"schema":"dot-cli/1"' /fixture/checkout.json
grep -F '"local_state":"READY"' /fixture/checkout.json
grep -F '"sequence":"6"' /fixture/checkout.json
grep -F '"count":"4"' /fixture/checkout.json
printf 'hello\n' | cmp - /client-fs/work/r6/facts.md
printf '\000\377\001' | cmp - /client-fs/work/r6/binary.dat
printf '{"keep":true}\n' | cmp - /client-fs/work/r6/keep.json
test -f /client-fs/work/r6/empty.md
test ! -s /client-fs/work/r6/empty.md
test "$(find /client-fs/work/r6 -type f | wc -l)" = 4
# Explicit empty genesis.
checkout 00000000-0000-4000-8000-000000000005 /client-fs/work/genesis > /fixture/genesis.json
grep -F '"sequence":"0"' /fixture/genesis.json
test -z "$(ls -A /client-fs/work/genesis)"
runuser -u dotfixture -- /opt/dot/bin/dot admin registry verify
echo 'REGISTRY_V2_VERIFY empty_and_registered complete'
# Nonempty unregistered root must be rejected, even if bytes match target.
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/work/occupied
printf 'hello\n' > /client-fs/work/occupied/facts.md
chown "$uid:$gid" /client-fs/work/occupied/facts.md
if checkout 00000000-0000-4000-8000-00000000003c /client-fs/work/occupied; then
  echo 'nonempty root adopted' >&2
  exit 1
fi
printf 'hello\n' | cmp - /client-fs/work/occupied/facts.md
test -z "$(ls -A /client-fs/stage)"
echo 'CHECKOUT_CLI_FIXTURE complete'

# Independently provision synthetic empty strands, in this isolated DB only.
# sha256 over the explicit frozen genesis commitment bytes, no Dot encoder.
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
SET ROLE dot_runtime;
BEGIN;
INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES
 ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-0000000000a0','fresh-local',0),
 ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-0000000000a1','ambiguous',0),
 ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-0000000000a2','different',0),
 ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-0000000000a3','commit-wire-fixture',0);
INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest)
SELECT repository_id,strand_id,0,revision_id,0,
 sha256(convert_to('DOT-REVISION-CHANGES-V2','UTF8') || decode('00','hex') ||
 uuid_send(repository_id) || uuid_send(strand_id) || uuid_send(revision_id) || decode(repeat('00',17),'hex'))
FROM (VALUES
 ('00000000-0000-4000-8000-000000000001'::uuid,'00000000-0000-4000-8000-0000000000a0'::uuid,'00000000-0000-4000-8000-0000000000b0'::uuid),
 ('00000000-0000-4000-8000-000000000001'::uuid,'00000000-0000-4000-8000-0000000000a1'::uuid,'00000000-0000-4000-8000-0000000000b1'::uuid),
 ('00000000-0000-4000-8000-000000000001'::uuid,'00000000-0000-4000-8000-0000000000a2'::uuid,'00000000-0000-4000-8000-0000000000b2'::uuid),
 ('00000000-0000-4000-8000-000000000001'::uuid,'00000000-0000-4000-8000-0000000000a3'::uuid,'00000000-0000-4000-8000-0000000000b3'::uuid)
) AS v(repository_id,strand_id,revision_id);
COMMIT;
RESET ROLE;
SQL
# Checkout friendly alias, exact historical target, relative directory.
(
  cd /client-fs/work
  runuser -u dotfixture -- /opt/dot/bin/dot --format json checkout fixture:synthetic/fixture named-r6 --revision 00000000-0000-4000-8000-00000000003c
) > /fixture/named.json
grep -F '"sequence":"6"' /fixture/named.json
cmp /client-fs/work/r6/binary.dat /client-fs/work/named-r6/binary.dat
# Require Git migration before registration, then exercise the same check
# on fresh freeze and direct commit without altering the old reviewed package.
(
  root=/client-fs/work/import-git
  install -d -m 0700 -o "$uid" -g "$gid" "$root" "$root/.git"
  cd "$root"
  printf 'private' > .git/config
  printf '*.key\n' > .gitignore
  printf 'secret' > private.key
  chown -R "$uid:$gid" .
  cli() { runuser -u dotfixture -- /opt/dot/bin/dot --format json "$@"; }
  blocked() {
    rc=0
    cli "$@" > /fixture/import-blocked.json || rc=$?
    test "$rc" = 2
    grep -F '"reason":"GIT_IMPORT_REVIEW_REQUIRED"' /fixture/import-blocked.json
  }
  blocked init fixture:synthetic/fresh-local
  printf '**/.git/\n**/.git\n**/*.key\n' > .dotignore
  chown "$uid:$gid" .dotignore
  cli init fixture:synthetic/fresh-local > /fixture/import.json
  grep -F '"warning":"GITIGNORE_NOT_APPLIED"' /fixture/import.json
  cli freeze > /fixture/import-freeze.json
  if grep -E 'private.key|.git/config' /fixture/import-freeze.json; then exit 1; fi
  printf '**/*.key\n' > .dotignore
  blocked freeze
  blocked commit -m denied
  printf '**/.git/\n**/.git\n**/*.key\n' > .dotignore
  cli status > /fixture/import-status.json
  echo 'GIT_IMPORT_REVIEW complete'
)
# Existing nonempty cwd: preserve bytes and mode, publish Genesis only.
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/work/local
printf '\000\377\001' > /client-fs/work/local/binary.dat
printf 'cache/\n' > /client-fs/work/local/.dotignore
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/work/local/cache
printf 'ignored' > /client-fs/work/local/cache/keep
chown -R "$uid:$gid" /client-fs/work/local
chmod 0640 /client-fs/work/local/binary.dat
(
  cd /client-fs/work/local
  runuser -u dotfixture -- /opt/dot/bin/dot --format json init dotfixture@127.0.0.1:synthetic/fresh-local
) > /fixture/init.json
grep -F '"command":"init"' /fixture/init.json
grep -F '"sequence":"0"' /fixture/init.json
grep -F '"local_state":"READY"' /fixture/init.json
printf '\000\377\001' | cmp - /client-fs/work/local/binary.dat
test "$(stat -c %a /client-fs/work/local/binary.dat)" = 640
printf 'ignored' | cmp - /client-fs/work/local/cache/keep
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE strand_id='00000000-0000-4000-8000-0000000000a0'")" = 0
if runuser -u dotfixture -- /opt/dot/bin/dot init fixture:synthetic/fixture /client-fs/work/occupied; then
  echo 'non-Genesis init accepted' >&2
  exit 1
fi
if runuser -u dotfixture -- /opt/dot/bin/dot checkout fixture:synthetic/missing-ambiguous /client-fs/work/ambiguous; then
  echo 'ambiguous scope accepted' >&2
  exit 1
fi
test ! -e /client-fs/work/ambiguous
test -z "$(ls -A /client-fs/stage)"
echo 'FRIENDLY_CLI_FIXTURE complete'

# Root-only bootstrap uses a separate login with only the bootstrap role.
# Read-only readiness probe; never retry a bootstrap or another mutation.
# A database crash is still a fixture failure, not an expected retry.
psql -X -U postgres -v ON_ERROR_STOP=1 -Atc 'SELECT NOT pg_is_in_recovery()' | grep -qx t
PGPASSWORD=disposable-bootstrap-only psql 'postgresql://dot_fixture_bootstrap@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem' -Atc 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()' | grep -qx t
printf '%s' '{"version":"1","database_url":"postgresql://dot_fixture_bootstrap:disposable-bootstrap-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}' > /etc/dot/bootstrap.json
chown root:root /etc/dot/bootstrap.json
chmod 0600 /etc/dot/bootstrap.json
if runuser -u dotfixture -- /opt/dot/bin/dot admin repository create --name fixture/forbidden-bootstrap --admin 00000000-0000-4000-8000-000000000003; then
  echo 'runtime invoked local bootstrap' >&2
  exit 1
fi
/opt/dot/bin/dot admin repository create --name fixture/operator-bootstrap-fixture --admin 00000000-0000-4000-8000-000000000003 --format json > /fixture/bootstrap.json
grep -F '"status":"OK"' /fixture/bootstrap.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.repositories r JOIN dot.repository_grants a USING(repository_id) WHERE r.name='operator-bootstrap-fixture' AND a.principal_id='00000000-0000-4000-8000-000000000003'")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.repositories WHERE name='forbidden-bootstrap'")" = 0
# Provision second disposable Repo during the same authorized bootstrap
# lifetime; later collection tests do not recreate operator credentials.
/opt/dot/bin/dot admin repository create --name fixture/repository-collection-fixture --admin 00000000-0000-4000-8000-000000000003 --format json > /fixture/collection-create.json
grep -F '"status":"OK"' /fixture/collection-create.json
rm /etc/dot/bootstrap.json
echo 'BOOTSTRAP_CLI_FIXTURE complete'

# Actual sequential Update and historical checkout against the existing
# registered root. Independent expected bytes and unchanged inode checks.
(
  cd /client-fs/work/r6
  runuser -u dotfixture -- /opt/dot/bin/dot status --format json
) > /fixture/status.json
grep -F '"dirty":false' /fixture/status.json
same_inode=$(stat -c '%d:%i' /client-fs/work/r6/binary.dat)
(
  cd /client-fs/work/r6
  runuser -u dotfixture -- /opt/dot/bin/dot update --format json
) > /fixture/update.json
grep -F '"sequence":"7"' /fixture/update.json
printf 'updated\n' | cmp - /client-fs/work/r6/facts.md
printf 'hello\n' | cmp - /client-fs/work/r6/new.md
test ! -e /client-fs/work/r6/empty.md
test "$(stat -c '%d:%i' /client-fs/work/r6/binary.dat)" = "$same_inode"
printf 'dirty\n' > /client-fs/work/r6/facts.md
if (cd /client-fs/work/r6; runuser -u dotfixture -- /opt/dot/bin/dot update); then
  echo 'dirty update accepted' >&2
  exit 1
fi
printf 'dirty\n' | cmp - /client-fs/work/r6/facts.md
printf 'updated\n' > /client-fs/work/r6/facts.md
(
  cd /client-fs/work/r6
  runuser -u dotfixture -- /opt/dot/bin/dot checkout --revision 00000000-0000-4000-8000-00000000003c --format json
) > /fixture/historical.json
grep -F '"sequence":"6"' /fixture/historical.json
printf 'hello\n' | cmp - /client-fs/work/r6/facts.md
test -f /client-fs/work/r6/empty.md
test ! -s /client-fs/work/r6/empty.md
test ! -e /client-fs/work/r6/new.md
test "$(stat -c '%d:%i' /client-fs/work/r6/binary.dat)" = "$same_inode"
(
  cd /client-fs/work/local
  runuser -u dotfixture -- /opt/dot/bin/dot diff --format json
) > /fixture/diff.json
grep -F '"dirty":true' /fixture/diff.json
grep -F '"path":".dotignore","operation":"ADD"' /fixture/diff.json
grep -F '"path":"binary.dat","operation":"ADD"' /fixture/diff.json
if grep -F '"path":"cache/keep"' /fixture/diff.json; then
  echo 'ignored leaf reported as addition' >&2
  exit 1
fi
echo 'UPDATE_STATUS_DIFF_CLI_FIXTURE complete'

# Freeze is offline local publication, never an accepting authority send.
(
  cd /client-fs/work/local
  runuser -u dotfixture -- /opt/dot/bin/dot freeze --format json
) > /fixture/freeze.json
grep -F '"binding_version":2' /fixture/freeze.json
grep -F '"candidate_count":"2"' /fixture/freeze.json
grep -F '"candidate_complete":true' /fixture/freeze.json
if grep -F '"input_digest"' /fixture/freeze.json; then exit 1; fi
first_view=$(sed -n 's/.*"candidate_path":"\([^"]*\)".*/\1/p' /fixture/freeze.json)
first_key=$(sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p' /fixture/freeze.json)
test -n "$first_view"
test -n "$first_key"
printf '\000\377\001' | cmp - "$first_view/binary.dat"
printf 'later local edit' > /client-fs/work/local/binary.dat
printf '\000\377\001' | cmp - "$first_view/binary.dat"
(
  cd /client-fs/work/local
  runuser -u dotfixture -- /opt/dot/bin/dot diff --format json
  runuser -u dotfixture -- /opt/dot/bin/dot status --format json
) > /fixture/frozen-observe.jsonl
test -f "$first_view/binary.dat"
(
  cd /client-fs/work/local
  runuser -u dotfixture -- /opt/dot/bin/dot freeze --format jsonl
) > /fixture/refreeze.jsonl
grep -F '"type":"complete"' /fixture/refreeze.jsonl
test ! -e "$first_view"
if grep -F "$first_key" /fixture/refreeze.jsonl; then exit 1; fi
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE strand_id='00000000-0000-4000-8000-0000000000a0'")" = 0
echo 'FREEZE_CLI_FIXTURE complete'

# Detached original-key recovery. Synthetic R6 remains accepted after R7.
original=$(sed -n 's/.*"authority_binding":"\([^"]*\)".*/\1/p' /fixture/freeze.json)
test -n "$original"
repo_id=00000000-0000-4000-8000-000000000001
strand_id=00000000-0000-4000-8000-000000000002
owner_id=00000000-0000-4000-8000-000000000003
request_id=00000000-0000-4000-8000-00000000003e
recover() {
  runuser -u dotfixture -- /opt/dot/bin/dot "$1" --remote fixture --authority "$original" --repository "$repo_id" --strand "$strand_id" --owner "$owner_id" --request "$2" --format json
}
recover result "$request_id" > /fixture/result.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/result.json
grep -F '"revision_id":"00000000-0000-4000-8000-00000000003c"' /fixture/result.json
grep -F '"transaction_id":"00000000-0000-4000-8000-00000000003d"' /fixture/result.json
grep -F '"base_revision_id":"00000000-0000-4000-8000-000000000032"' /fixture/result.json
grep -F '"local_state":null' /fixture/result.json
expected=$(psql -X -U postgres -Atc "SELECT encode(input_digest,'hex') FROM dot.request_results WHERE repository_id='$repo_id' AND strand_id='$strand_id' AND owner_principal_id='$owner_id' AND request_id='$request_id'")
test -n "$expected"
grep -F "\"input_digest\":\"$expected\"" /fixture/result.json
# Disposable administrator fault. Both operations must detect the broken
# commitment before any snapshot or accepted receipt is published.
(
  where="repository_id='$repo_id' AND strand_id='$strand_id' AND seq=6"
  digest=$(psql -X -U postgres -Atc "SELECT encode(change_digest,'hex') FROM dot.revisions WHERE $where")
  test "${#digest}" = 64
  set_digest() {
    psql -X -U postgres -v ON_ERROR_STOP=1 -c "UPDATE dot.revisions SET change_digest=decode('$1','hex') WHERE $where"
  }
  trap 'set_digest "$digest"' EXIT
  set_digest "$(printf '%064d' 0)"
  rc=0
  checkout 00000000-0000-4000-8000-00000000003c /client-fs/work/broken-pin > /fixture/broken-pin.json || rc=$?
  test "$rc" = 6
  grep -F '"status":"INTEGRITY_ERROR"' /fixture/broken-pin.json
  test -z "$(ls -A /client-fs/work/broken-pin)"
  rc=0
  recover result "$request_id" > /fixture/broken-result.json || rc=$?
  test "$rc" = 6
  grep -F '"status":"INTEGRITY_ERROR"' /fixture/broken-result.json
  if grep -F '"accepted":' /fixture/broken-result.json; then exit 1; fi
)
checkout 00000000-0000-4000-8000-00000000003c /client-fs/work/broken-pin > /fixture/repaired-pin.json
printf 'hello\n' | cmp - /client-fs/work/broken-pin/facts.md
echo 'REMOTE_DIAGNOSTICS complete'
absent=00000000-0000-4000-8000-0000000000ee
rc=0
recover result "$absent" > /fixture/unknown.json || rc=$?
test "$rc" = 5
grep -F '"authority_outcome":"UNKNOWN"' /fixture/unknown.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE request_id='$absent'")" = 0
recover resolve "$absent" > /fixture/resolved.json
grep -F '"authority_outcome":"NOT_ACCEPTED"' /fixture/resolved.json
grep -F '"input_digest":null' /fixture/resolved.json
recover result "$absent" > /fixture/barrier.json
grep -F '"reason":"RESOLVED"' /fixture/barrier.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE request_id='$absent' AND outcome=2 AND reason='RESOLVED' AND input_digest IS NULL")" = 1
recover resolve "$request_id" > /fixture/accepted-resolve.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/accepted-resolve.json
bad=00000000-0000-4000-8000-0000000000ef
wrong="v1:11111111-1111-4111-8111-111111111111:22222222-2222-4222-8222-222222222222:$(printf '%064d' 0)"
rc=0
runuser -u dotfixture -- /opt/dot/bin/dot resolve --remote fixture --authority "$wrong" --repository "$repo_id" --strand "$strand_id" --owner "$owner_id" --request "$bad" --format json > /fixture/wrong-binding.json || rc=$?
test "$rc" = 5
grep -F '"reason":"AUTHORITY_UNVERIFIED"' /fixture/wrong-binding.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE request_id='$bad'")" = 0
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE strand_id='$strand_id'")" = 7
test -z "$(ls -A /client-fs/stage)"
echo 'DETACHED_RECOVERY_CLI_FIXTURE complete'

# Independent shell/openssl encoding of the final metadata binding.
# No Dot binding helper or commit-produced digest is used for approval.
be64() {
  local n=$1 shift
  for shift in 56 48 40 32 24 16 8 0; do
    printf '%b' "\\$(printf '%03o' "$(( (n >> shift) & 255 ))")"
  done
}
hex_bytes() {
  printf '%b' "$(printf '%s' "$1" | sed 's/../\\x&/g')"
}
local_dot() {
  (cd /client-fs/work/local; runuser -u dotfixture -- /opt/dot/bin/dot "$@")
}
local_dot freeze --format json > /fixture/approved-freeze.json
asset=$(sed -n 's/.*"asset_digest":"\([^"]*\)".*/\1/p' /fixture/approved-freeze.json)
approved_key=$(sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p' /fixture/approved-freeze.json)
message='guarded commit'
{
  printf 'DOT-COMMIT-METADATA-V1\000'
  be64 "${#message}"
  printf '%s\000' "$message"
} > /fixture/approved-metadata
{
  printf 'DOT-METADATA-BINDING-V1\000\001'
  be64 "$(stat -c %s /fixture/approved-metadata)"
  openssl dgst -sha256 -binary /fixture/approved-metadata
} > /fixture/approved-metadata-binding
full=$({
  printf 'DOT-INPUT-BINDING-V2\000'
  hex_bytes "$asset"
  openssl dgst -sha256 -binary /fixture/approved-metadata-binding
} | sha256sum | cut -d' ' -f1)
test "${#full}" = 64
test -n "$approved_key"
rc=0
local_dot commit -m 'changed approval' --expect "$full" --format json > /fixture/review-mismatch.json || rc=$?
test "$rc" = 2
grep -F '"status":"REVIEW_MISMATCH"' /fixture/review-mismatch.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE request_id='$approved_key'")" = 0
printf 'after approval' > /client-fs/work/local/binary.dat
local_dot commit -m "$message" --expect "$full" --format json > /fixture/guarded-commit.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/guarded-commit.json
grep -F '"local_state":"READY"' /fixture/guarded-commit.json
grep -F "\"request_id\":\"$approved_key\"" /fixture/guarded-commit.json
grep -F "\"input_digest\":\"$full\"" /fixture/guarded-commit.json
printf 'after approval' | cmp - /client-fs/work/local/binary.dat
printf 'ignored' | cmp - /client-fs/work/local/cache/keep
local_dot status --format json > /fixture/after-guarded.json
grep -F '"dirty":true' /fixture/after-guarded.json
grep -F '"base_sequence":"1"' /fixture/after-guarded.json
local_dot commit -m 'direct followup' --format json > /fixture/direct-commit.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/direct-commit.json
grep -F '"sequence":"2"' /fixture/direct-commit.json
local_dot status --format json > /fixture/after-direct.json
grep -F '"dirty":false' /fixture/after-direct.json
local_dot commit --format json > /fixture/no-change.json
grep -F '"reason":"NO_CHANGES"' /fixture/no-change.json
rc=0
local_dot commit -m 'metadata only' --format json > /fixture/metadata-only.json || rc=$?
test "$rc" = 4
grep -F '"reason":"METADATA_ONLY"' /fixture/metadata-only.json
printf 'third accepted' > /client-fs/work/local/binary.dat
local_dot commit -m 'after rejection' --format json > /fixture/third-commit.json
grep -F '"sequence":"3"' /fixture/third-commit.json
rc=0
local_dot result --pending --format json > /fixture/no-pending.json || rc=$?
test "$rc" = 7
grep -F '"status":"NO_PENDING"' /fixture/no-pending.json
grep -F '"latest_disposition":' /fixture/no-pending.json
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE strand_id='00000000-0000-4000-8000-0000000000a0'")" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE strand_id='00000000-0000-4000-8000-0000000000a0' AND outcome=1")" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE strand_id='00000000-0000-4000-8000-0000000000a0' AND outcome=2")" = 2
test -z "$(ls -A /client-fs/stage)"
echo 'COMMIT_CLI_FIXTURE complete'

# Update must invalidate a clean unsubmitted review only when selecting
# the durable transition; it also consumes deferred rule provenance on
# successful publication, including a same-pin update.
local_dot freeze --format json > /fixture/preupdate-freeze.json
prior_view=$(sed -n 's/.*"candidate_path":"\([^"]*\)".*/\1/p' /fixture/preupdate-freeze.json)
prior_asset=$(sed -n 's/.*"asset_digest":"\([^"]*\)".*/\1/p' /fixture/preupdate-freeze.json)
test -d "$prior_view"
printf 'dirty before update' > /client-fs/work/local/binary.dat
rc=0
local_dot update --format json > /fixture/frozen-dirty-update.json || rc=$?
test "$rc" = 7
test -d "$prior_view"
printf 'third accepted' > /client-fs/work/local/binary.dat
local_dot update --format json > /fixture/frozen-clean-update.json
grep -F '"sequence":"3"' /fixture/frozen-clean-update.json
test ! -e "$prior_view"
rc=0
local_dot commit -m 'obsolete review' --expect "$prior_asset" --format json > /fixture/obsolete-review.json || rc=$?
test "$rc" = 2
grep -F '"reason":"REVIEW_MISMATCH"' /fixture/obsolete-review.json
local_dot commit --format json > /fixture/update-rejected-package.json
grep -F '"reason":"NO_CHANGES"' /fixture/update-rejected-package.json
local_dot update --format json > /fixture/rejected-clean-update.json
grep -F '"sequence":"3"' /fixture/rejected-clean-update.json

# Change the rule, but create the newly exposed file AFTER freeze.
# Guarded acceptance must not scan/accept it; Q warns about it afterwards.
printf 'cache/\nold/\n' > /client-fs/work/local/.dotignore
local_dot commit -m 'old ignore rule' --format json > /fixture/rule-4.json
grep -F '"sequence":"4"' /fixture/rule-4.json
printf 'cache/\n' > /client-fs/work/local/.dotignore
local_dot freeze --format json > /fixture/rule-freeze.json
asset=$(sed -n 's/.*"asset_digest":"\([^"]*\)".*/\1/p' /fixture/rule-freeze.json)
message='rule change'
{
  printf 'DOT-COMMIT-METADATA-V1\000'
  be64 "${#message}"
  printf '%s\000' "$message"
} > /fixture/approved-metadata
{
  printf 'DOT-METADATA-BINDING-V1\000\001'
  be64 "$(stat -c %s /fixture/approved-metadata)"
  openssl dgst -sha256 -binary /fixture/approved-metadata
} > /fixture/approved-metadata-binding
full=$({
  printf 'DOT-INPUT-BINDING-V2\000'
  hex_bytes "$asset"
  openssl dgst -sha256 -binary /fixture/approved-metadata-binding
} | sha256sum | cut -d' ' -f1)
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/work/local/old
runuser -u dotfixture -- sh -c "printf 'late ignored origin' > /client-fs/work/local/old/late"
local_dot commit -m "$message" --expect "$full" --format json > /fixture/rule-5.json
grep -F '"sequence":"5"' /fixture/rule-5.json
local_dot status --format json > /fixture/q-warning.json
grep -F '"ignore_expansion":["old/late"]' /fixture/q-warning.json
rc=0
local_dot update --format json > /fixture/q-dirty-update.json || rc=$?
test "$rc" = 7
local_dot status --format json > /fixture/q-retained.json
grep -F '"ignore_expansion":["old/late"]' /fixture/q-retained.json
printf 'late ignored origin' | cmp - /client-fs/work/local/old/late
# Re-ignore at the verified historical base, then update to the newer
# rule: the untracked ignored file must survive and become carried E.
runuser -u dotfixture -- rm /client-fs/work/local/old/late
local_dot update --format json > /fixture/q-clean-update.json
grep -F '"sequence":"5"' /fixture/q-clean-update.json
rev4=$(sed -n 's/.*"revision_id":"\([^"]*\)".*/\1/p' /fixture/rule-4.json)
test -n "$rev4"
local_dot checkout --revision "$rev4" --format json > /fixture/rule-back.json
grep -F '"sequence":"4"' /fixture/rule-back.json
runuser -u dotfixture -- sh -c "printf 'preserved ignored' > /client-fs/work/local/old/late"
local_dot update --format json > /fixture/rule-forward.json
grep -F '"sequence":"5"' /fixture/rule-forward.json
grep -F '"dirty":true' /fixture/rule-forward.json
grep -F '"ignore_expansion":["old/late"]' /fixture/rule-forward.json
printf 'preserved ignored' | cmp - /client-fs/work/local/old/late
local_dot status --format json > /fixture/e-warning.json
grep -F '"ignore_expansion":["old/late"]' /fixture/e-warning.json
echo 'UPDATE_REVIEW_RULE_FIXTURE complete'

# Read history from a dirty registered workspace without changing it.
local_dot log --limit 2 --format jsonl > /fixture/log-cli.jsonl
test "$(grep -c '"type":"item"' /fixture/log-cli.jsonl)" = 2
grep -F '"item_count":"2"' /fixture/log-cli.jsonl | grep -F '"type":"complete"'
grep -F '"sequence":"5"' /fixture/log-cli.jsonl
grep -F '"sequence":"4"' /fixture/log-cli.jsonl
if grep -E '"message":|"context":' /fixture/log-cli.jsonl; then exit 1; fi
local_dot log --limit 1 > /fixture/log-human.txt
grep -F '"rule change"' /fixture/log-human.txt
# Explicit scoped historical selector is independent of the workspace.
runuser -u dotfixture -- /opt/dot/bin/dot log --remote fixture --repository "$repo_id" --strand "$strand_id" --revision 00000000-0000-4000-8000-00000000003c --limit 2 --format json > /fixture/log-historical.json
grep -F '"sequence":"6"' /fixture/log-historical.json
grep -F '"sequence":"5"' /fixture/log-historical.json
grep -F '"item_count":"2"' /fixture/log-historical.json
runuser -u dotfixture -- /opt/dot/bin/dot log --remote fixture --repository "$repo_id" --strand "$strand_id" --revision 00000000-0000-4000-8000-000000000005 --format json > /fixture/log-genesis.json
grep -F '"item_count":"0"' /fixture/log-genesis.json
grep -F '"data":[]' /fixture/log-genesis.json
rc=0
runuser -u dotfixture -- /opt/dot/bin/dot log --remote fixture --repository "$repo_id" --strand "$strand_id" --revision 00000000-0000-4000-8000-0000000000ef --format jsonl > /fixture/log-missing.jsonl || rc=$?
test "$rc" = 3
grep -F '"status":"DENIED_OR_UNAVAILABLE"' /fixture/log-missing.jsonl
if grep -F '"type":"complete"' /fixture/log-missing.jsonl; then exit 1; fi
rc=0
local_dot log --format json --limit 18446744073709551616 > /fixture/log-limit.json || rc=$?
test "$rc" = 8
grep -F '"status":"LIMIT_EXCEEDED"' /fixture/log-limit.json
printf 'preserved ignored' | cmp - /client-fs/work/local/old/late
test -z "$(ls -A /client-fs/stage)"
echo 'LOG_CLI_FIXTURE complete'

# Historical detail and comparison use exact immutable identities.
detail_dot() {
  runuser -u dotfixture -- /opt/dot/bin/dot "$1" --remote fixture --repository "$repo_id" --strand "$strand_id" "${@:2}"
}
r6=00000000-0000-4000-8000-00000000003c
r7=00000000-0000-4000-8000-000000000046
detail_dot show --revision "$r7" --format json > /fixture/show-r7.json
grep -F '"message":"  fixture R7  "' /fixture/show-r7.json
grep -F '"context":""' /fixture/show-r7.json
grep -F '"item_count":"4"' /fixture/show-r7.json
detail_dot show --transaction 00000000-0000-4000-8000-000000000047 --format jsonl > /fixture/show-t7.jsonl
test "$(grep -c '"type":"item"' /fixture/show-t7.jsonl)" = 3
grep -F '"type":"complete"' /fixture/show-t7.jsonl
grep -F '"kind":"deleted"' /fixture/show-t7.jsonl
detail_dot show --asset 00000000-0000-4000-8000-000000000008 --format json > /fixture/show-asset.json
grep -F '"item_count":"3"' /fixture/show-asset.json
grep -F '"kind":"deleted"' /fixture/show-asset.json
detail_dot show --asset-version 00000000-0000-4000-8000-000000000021 --format json > /fixture/show-deleted.json
grep -F '"kind":"deleted"' /fixture/show-deleted.json
grep -F '"content":null' /fixture/show-deleted.json
detail_dot show --revision "$r7" --path binary.dat --output - > /fixture/show-raw
printf '\000\377\001' | cmp - /fixture/show-raw
detail_dot show --revision "$r6" --path empty.md --output - > /fixture/show-empty
test ! -s /fixture/show-empty
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/exports
printf 'previous' > /client-fs/exports/file
chown "$uid:$gid" /client-fs/exports/file
detail_dot show --revision "$r7" --path facts.md --output /client-fs/exports/file
printf 'updated\n' | cmp - /client-fs/exports/file
# Protect credentials and registry even when their common parent also
# contains a valid ordinary export directory.
key_before=$(sha256sum /client-fs/client)
registry_before=$(sha256sum /client-fs/registry/registry.sqlite)
for protected in /client-fs/client /client-fs/registry/registry.sqlite /client-fs/stage/forbidden; do
  rc=0
  detail_dot show --revision "$r7" --path facts.md --output "$protected" || rc=$?
  test "$rc" = 3
done
test "$(sha256sum /client-fs/client)" = "$key_before"
test "$(sha256sum /client-fs/registry/registry.sqlite)" = "$registry_before"
test ! -e /client-fs/stage/forbidden
rc=0
detail_dot show --revision "$r7" --path empty.md --output /client-fs/exports/file > /fixture/show-missing || rc=$?
test "$rc" = 3
test ! -s /fixture/show-missing
printf 'updated\n' | cmp - /client-fs/exports/file
detail_dot diff --from "$r6" --to "$r7" --format json > /fixture/diff-rev.json
grep -F '"item_count":"3"' /fixture/diff-rev.json
grep -F '"content_comparison":"not_supported"' /fixture/diff-rev.json
detail_dot diff --from "$r7" --to "$r6" --format jsonl > /fixture/diff-reverse.jsonl
grep -F '"path":"empty.md","operation":"ADDED"' /fixture/diff-reverse.jsonl
detail_dot diff --from-version 00000000-0000-4000-8000-000000000009 --to-version 00000000-0000-4000-8000-00000000002c --format json > /fixture/diff-recreated.json
grep -F '"comparison_operation":"DIFFERENT_IDENTITIES"' /fixture/diff-recreated.json
grep -F '"item_count":"2"' /fixture/diff-recreated.json
detail_dot diff --from-version 00000000-0000-4000-8000-000000000021 --to-version 00000000-0000-4000-8000-000000000017 --format json > /fixture/diff-undelete.json
grep -F '"comparison_operation":"ADDED"' /fixture/diff-undelete.json
rc=0
detail_dot diff --from "$r6" --to-version 00000000-0000-4000-8000-000000000017 --format json || rc=$?
test "$rc" = 2
test -z "$(ls -A /client-fs/stage)"
echo 'HISTORICAL_DETAIL_CLI_FIXTURE complete'

# Catalog operations are scoped and use independently mapped SSH principals.
catalog_repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
test -n "$catalog_repo"
catalog_user=00000000-0000-4000-8000-0000000000e1
psql -X -U postgres -v ON_ERROR_STOP=1 -c "INSERT INTO dot.principals VALUES('$catalog_user','catalog reader')"
ssh-keygen -q -t ed25519 -N '' -f /fixture/catalog-reader
install -m 0600 -o "$uid" -g "$gid" /fixture/catalog-reader /client-fs/catalog-reader
printf 'restrict,command="/opt/dot/bin/dot serve --principal %s" %s\n' "$catalog_user" "$(cat /fixture/catalog-reader.pub)" >> /etc/dot/authorized_keys
printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/catalog-reader","host_key":"%s","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_id":"%s"}' "$(awk '{print $2}' /fixture/host.pub)" "$catalog_user" > /etc/dot/profiles/catalog-reader.json
chown root:"$gid" /etc/dot/profiles/catalog-reader.json
chmod 0640 /etc/dot/profiles/catalog-reader.json
catalog_dot() {
  runuser -u dotfixture -- /opt/dot/bin/dot --remote fixture "$@"
}
reader_dot() {
  runuser -u dotfixture -- /opt/dot/bin/dot --remote catalog-reader "$@"
}
catalog_dot strand list --repository "$catalog_repo" --format json > /fixture/empty-catalog.json
grep -F '"item_count":"0"' /fixture/empty-catalog.json
catalog_dot strand create --repository "$catalog_repo" --name 'catalog child' --format json > /fixture/new-strand.json
grep -F '"sequence":"0"' /fixture/new-strand.json
child=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$catalog_repo' AND name='catalog child'")
test -n "$child"
grep -F "$child" /fixture/new-strand.json
catalog_dot strand create --repository "$catalog_repo" --name 'sibling' --format json > /fixture/new-sibling.json
catalog_dot strand list --repository "$catalog_repo" --format jsonl > /fixture/catalog-list.jsonl
test "$(grep -c '"type":"item"' /fixture/catalog-list.jsonl)" = 2
grep -F '"type":"complete"' /fixture/catalog-list.jsonl
reader_dot strand list --format json > /fixture/reader-empty.json
grep -F '"item_count":"0"' /fixture/reader-empty.json
rc=0
reader_dot strand list --repository "$catalog_repo" --format json || rc=$?
test "$rc" = 3
# New Repo Operator sees *all* authorized Strands, including newly created,
# but cannot edit repository ACLs or inspect an unrelated Repo.
catalog_dot admin grant --repository "$catalog_repo" --principal "$catalog_user" --role operator --format json
reader_dot strand list --repository "$catalog_repo" --format json > /fixture/reader-visible.json
grep -F '"item_count":"2"' /fixture/reader-visible.json
grep -F "$child" /fixture/reader-visible.json
grep -F 'sibling' /fixture/reader-visible.json
grep -F '"effective_role":"operator"' /fixture/reader-visible.json
reader_dot verify --repository "$catalog_repo" --strand "$child" --format json > /fixture/verify-genesis.json
grep -F '"sequence":"0"' /fixture/verify-genesis.json
rc=0
reader_dot admin list --repository "$catalog_repo" --format json || rc=$?
test "$rc" = 3
rc=0
reader_dot admin grant --repository "$catalog_repo" --principal "$catalog_user" --role admin --format json || rc=$?
test "$rc" = 3
rc=0
reader_dot admin revoke --repository "$catalog_repo" --principal "$catalog_user" --format json || rc=$?
test "$rc" = 3
reader_dot strand create --repository "$catalog_repo" --name 'operator-created' --format json > /fixture/operator-created.json
grep -F '"effective_role":"operator"' /fixture/operator-created.json
reader_dot strand list --repository "$catalog_repo" --format json > /fixture/operator-all.json
grep -F '"item_count":"3"' /fixture/operator-all.json
# No Strand-level administration, even for the Repository Admin.
rc=0
catalog_dot admin grant --repository "$catalog_repo" --strand "$child" --principal "$catalog_user" --role admin --format json || rc=$?
test "$rc" = 2
rc=0
reader_dot strand create --repository "$repo_id" --name 'forbidden' --format json || rc=$?
test "$rc" = 3
# Sole Admin self downgrade/revoke must produce a definitive denial, not
# INCOMPLETE after a committed mutation. Test again after delegation.
catalog_admin=00000000-0000-4000-8000-000000000003
assert_admin_count() {
  test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.repository_grants WHERE repository_id='$catalog_repo' AND role=3")" = "$1"
}
deny_admin_self() {
  rc=0
  "$@" --format json > /fixture/admin-self-denial.json || rc=$?
  test "$rc" = 3
  grep -F '"status":"DENIED_OR_UNAVAILABLE"' /fixture/admin-self-denial.json
}
assert_admin_count 1
deny_admin_self catalog_dot admin grant --repository "$catalog_repo" --principal "$catalog_admin" --role operator
deny_admin_self catalog_dot admin revoke --repository "$catalog_repo" --principal "$catalog_admin"
assert_admin_count 1
catalog_dot admin grant --repository "$catalog_repo" --principal "$catalog_user" --role admin --format json
assert_admin_count 2
deny_admin_self catalog_dot admin grant --repository "$catalog_repo" --principal "$catalog_admin" --role operator
deny_admin_self catalog_dot admin revoke --repository "$catalog_repo" --principal "$catalog_admin"
deny_admin_self reader_dot admin grant --repository "$catalog_repo" --principal "$catalog_user" --role operator
deny_admin_self reader_dot admin revoke --repository "$catalog_repo" --principal "$catalog_user"
assert_admin_count 2
# Actual administration handover via another Admin, then restore fixture.
reader_dot admin grant --repository "$catalog_repo" --principal "$catalog_admin" --role operator --format json
assert_admin_count 1
deny_admin_self catalog_dot admin grant --repository "$catalog_repo" --principal "$catalog_admin" --role admin
reader_dot admin grant --repository "$catalog_repo" --principal "$catalog_admin" --role admin --format json
reader_dot admin revoke --repository "$catalog_repo" --principal "$catalog_admin" --format json
assert_admin_count 1
reader_dot admin grant --repository "$catalog_repo" --principal "$catalog_admin" --role admin --format json
assert_admin_count 2
echo 'REPOSITORY_ADMIN_SELF_PROTECTION complete'
reader_dot admin list --repository "$catalog_repo" --format jsonl > /fixture/reader-grants.jsonl
grep -F '"source":"repository"' /fixture/reader-grants.jsonl | grep -F "$catalog_user"
catalog_dot admin grant --repository "$catalog_repo" --principal "$catalog_user" --role operator --format json
rc=0
reader_dot admin list --repository "$catalog_repo" --format json || rc=$?
test "$rc" = 3
catalog_dot admin revoke --repository "$catalog_repo" --principal "$catalog_user" --format json
rc=0
reader_dot verify --repository "$catalog_repo" --strand "$child" --format json || rc=$?
test "$rc" = 3
rc=0
reader_dot strand list --repository "$catalog_repo" --format json || rc=$?
test "$rc" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.strands WHERE repository_id='$catalog_repo'")" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.repository_grants WHERE repository_id='$catalog_repo' AND principal_id='$catalog_user'")" = 0
catalog_dot verify --repository "$repo_id" --strand "$strand_id" --format json > /fixture/verify-history.json
grep -F '"sequence":"7"' /fixture/verify-history.json
test -z "$(ls -A /client-fs/stage)"
echo 'CATALOG_CLI_FIXTURE complete'

# Whole-repository read/checkout/update through real SSH and PostgreSQL.
# Separate Repo with 2 identically named Strands and independently edited data.
collection_name=repository-collection-fixture
collection_repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='$collection_name'")
test -n "$collection_repo"
collection_root=/client-fs/work/collection
empty_root=/client-fs/work/empty-collection
runuser -u dotfixture -- /opt/dot/bin/dot clone "fixture:$collection_name" "$empty_root" --format json | tee /fixture/collection-empty.json
grep -F '"local_state":"READY"' /fixture/collection-empty.json
test -z "$(ls -A "$empty_root")"
catalog_dot strand create --repository "$collection_repo" --name 'equal-name' --format json > /fixture/collection-a.json
a=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$collection_repo'")
catalog_dot strand create --repository "$collection_repo" --name 'second-name' --format json > /fixture/collection-b.json
b=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$collection_repo' AND strand_id<>'$a'")
test -n "$a";test -n "$b";test "$a" != "$b"
# Write accepted data before clone from independent Strand workspaces.
catalog_dot checkout --repository "$collection_repo" --strand "$a" --workspace /client-fs/work/collection-source-a --format json
catalog_dot checkout --repository "$collection_repo" --strand "$b" --workspace /client-fs/work/collection-source-b --format json
printf 'Customer A original\n' > /client-fs/work/collection-source-a/customer.txt
printf 'Customer B original\n' > /client-fs/work/collection-source-b/customer.txt
chown "$uid:$gid" /client-fs/work/collection-source-{a,b}/customer.txt
runuser -u dotfixture -- /opt/dot/bin/dot commit --workspace /client-fs/work/collection-source-a -m 'initial A' --format json
runuser -u dotfixture -- /opt/dot/bin/dot commit --workspace /client-fs/work/collection-source-b -m 'initial B' --format json
rc=0
runuser -u dotfixture -- /opt/dot/bin/dot clone "catalog-reader:$collection_name" "$collection_root" --format json > /fixture/collection-denied.json || rc=$?
cat /fixture/collection-denied.json
test "$rc" = 3;test ! -e "$collection_root"
catalog_dot admin grant --repository "$collection_repo" --principal "$catalog_user" --role operator --format json
runuser -u dotfixture -- /opt/dot/bin/dot clone "catalog-reader:$collection_name" "$collection_root" --format json | tee /fixture/collection-clone.json
grep -F '"local_state":"READY"' /fixture/collection-clone.json
grep -F '"updated":2' /fixture/collection-clone.json
grep -F '"batch_sessions":1' /fixture/collection-clone.json
cmp "$collection_root/$a/customer.txt" /client-fs/work/collection-source-a/customer.txt
cmp "$collection_root/$b/customer.txt" /client-fs/work/collection-source-b/customer.txt
collection_dot() { (cd "$collection_root"; runuser -u dotfixture -- /opt/dot/bin/dot "$@"); }
collection_dot status --format json > /fixture/collection-status.json
grep -F '"local_state":"READY"' /fixture/collection-status.json
collection_dot update --format json | tee /fixture/collection-unchanged.json
grep -F '"updated":0' /fixture/collection-unchanged.json
grep -F '"skipped":2' /fixture/collection-unchanged.json
# Remote changes one Strand and adds another: untouched B should be skipped.
printf 'Customer A revised\n' > /client-fs/work/collection-source-a/customer.txt
runuser -u dotfixture -- /opt/dot/bin/dot commit --workspace /client-fs/work/collection-source-a -m 'update A' --format json
catalog_dot strand create --repository "$collection_repo" --name 'new-customer' --format json
c=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$collection_repo' AND name='new-customer'")
collection_dot update --format json | tee /fixture/collection-updated.json
grep -F '"updated":2' /fixture/collection-updated.json
grep -F '"batch_sessions":1' /fixture/collection-updated.json
collection_dot status --format jsonl > /fixture/collection-status.jsonl
test "$(grep -c '"type":"member"' /fixture/collection-status.jsonl)" = 3
tail -1 /fixture/collection-status.jsonl | grep -F '"type":"complete"'
collection_dot status --format summary | grep -F '"member_count":3'
grep -F '"skipped":1' /fixture/collection-updated.json
test -d "$collection_root/$c"
cmp "$collection_root/$a/customer.txt" /client-fs/work/collection-source-a/customer.txt
cmp "$collection_root/$b/customer.txt" /client-fs/work/collection-source-b/customer.txt
# Dirty live child cannot be silently overwritten, even unchanged remotely.
printf 'local draft\n' > "$collection_root/$b/customer.txt"
rc=0
collection_dot update --format json > /fixture/collection-blocked.json || rc=$?
test "$rc" = 7
grep -F '"local_state":"INCOMPLETE"' /fixture/collection-blocked.json
printf 'local draft\n' | cmp - "$collection_root/$b/customer.txt"
rc=0
collection_dot status --format json > /fixture/collection-partial.json || rc=$?
test "$rc" = 7
printf 'Customer B original\n' > "$collection_root/$b/customer.txt"
collection_dot update --format json | tee /fixture/collection-resume.json
grep -F '"local_state":"READY"' /fixture/collection-resume.json
grep -F '"skipped":3' /fixture/collection-resume.json
# Single selected customer CLI works from its nested workspace; collection
# root cannot be registered or committed as a Strand.
(cd "$collection_root/$a"; runuser -u dotfixture -- /opt/dot/bin/dot status --format json) > /fixture/collection-child-status.json
grep -F '"dirty":false' /fixture/collection-child-status.json
rc=0
collection_dot commit -m 'invalid cross-customer transaction' --format json > /fixture/collection-root-commit.json || rc=$?
test "$rc" != 0
rc=0
reader_dot checkout --repository "$collection_repo" --strand "$a" --workspace "$collection_root" --format json || rc=$?
test "$rc" != 0
printf 'Customer A agent update\n' > "$collection_root/$a/customer.txt"
(cd "$collection_root/$a"; runuser -u dotfixture -- /opt/dot/bin/dot commit -m 'selected customer change' --format json) > /fixture/collection-child-commit.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/collection-child-commit.json
collection_dot update --format json | tee /fixture/collection-own-commit.json
grep -F '"skipped":3' /fixture/collection-own-commit.json
grep -F '"updated":0' /fixture/collection-own-commit.json
catalog_dot admin revoke --repository "$collection_repo" --principal "$catalog_user" --format json
rc=0
collection_dot update --format json > /fixture/collection-revoked.json || rc=$?
test "$rc" = 3
printf 'Customer A agent update\n' | cmp - "$collection_root/$a/customer.txt"
cmp "$collection_root/$b/customer.txt" /client-fs/work/collection-source-b/customer.txt
test -z "$(ls -A /client-fs/stage)"
# Keep a second owner-bound collection populated for the real fenced
# successor fixture: its original binding must remain unchanged.
runuser -u dotfixture -- /opt/dot/bin/dot update --workspace "$empty_root" --format json > /fixture/collection-owner-ready.json
grep -F '"updated":3' /fixture/collection-owner-ready.json
echo 'REPOSITORY_COLLECTION_CLI_FIXTURE complete'
