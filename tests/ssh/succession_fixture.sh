#!/bin/bash
# Planned activation/key rotation of one disposable, fully fenced intact
# database. No RDS failover, restore, production activation, or loss claim.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
authority=11111111-1111-4111-8111-111111111111
old_activation=22222222-2222-4222-8222-222222222222
new_activation=22222222-2222-4222-8222-222222222223
repo=00000000-0000-4000-8000-000000000001
strand=00000000-0000-4000-8000-000000000002
owner=00000000-0000-4000-8000-000000000003
accepted=00000000-0000-4000-8000-00000000003e
barrier=00000000-0000-4000-8000-0000000000ee
absent=00000000-0000-4000-8000-0000000000f8
old_hash=$(awk '{print $2}' /fixture/host.pub | base64 -d | sha256sum | cut -d' ' -f1)
original="v1:$authority:$old_activation:$old_hash"
root=/client-fs/work/agent-fixture
editor() {
  (cd "$root"; runuser -u dotfixture -- /opt/dot/bin/dot "$@")
}
be64() {
  local n=$1 shift
  for shift in 56 48 40 32 24 16 8 0; do
    printf '%b' "\\$(printf '%03o' "$(( (n >> shift) & 255 ))")"
  done
}
hex_bytes() {
  printf '%b' "$(printf '%s' "$1" | sed 's/../\\x&/g')"
}
case "${1:-}" in
prepare)
  # Freeze and independently approve before maintenance closes old admission.
  editor freeze --format json > /fixture/succession-freeze.json
  asset=$(sed -n 's/.*"asset_digest":"\([^"]*\)".*/\1/p' /fixture/succession-freeze.json)
  message='approved before activation rotation'
  {
    printf 'DOT-COMMIT-METADATA-V1\000'
    be64 "${#message}"
    printf '%s\000' "$message"
  } > /fixture/succession-meta
  {
    printf 'DOT-METADATA-BINDING-V1\000\001'
    be64 "$(stat -c %s /fixture/succession-meta)"
    openssl dgst -sha256 -binary /fixture/succession-meta
  } > /fixture/succession-meta-binding
  {
    printf 'DOT-INPUT-BINDING-V2\000'
    hex_bytes "$asset"
    openssl dgst -sha256 -binary /fixture/succession-meta-binding
  } | sha256sum | cut -d' ' -f1 > /fixture/succession-approval
  chmod 0600 /fixture/succession-approval /fixture/succession-freeze.json
  sync -f /fixture/succession-approval
  exit 0
  ;;
run) ;;
*) exit 2 ;;
esac
# Called after successful offline authority Verify and exact restoration
# of test-corrupted bytes. Both entrypoints remain fenced.
grep -F '"integrity":"VERIFIED"' /fixture/offline-restored.jsonl
grep -F '"enabled":false' /etc/dot/authority.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM pg_roles WHERE rolname IN ('dot_fixture_login','dot_fixture_bootstrap') AND NOT rolcanlogin")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()")" = 0
# Compare exact required state across the maintenance configuration change,
# including contents, histories, identities, grants and all terminal rows.
capture() {
  local table
  for table in $(psql -X -U postgres -Atc "SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename COLLATE \"C\""); do
    printf '%s\n' "$table"
    psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT to_jsonb(t)::text FROM dot.$table AS t ORDER BY to_jsonb(t)::text COLLATE \"C\""
  done
}
capture > /fixture/succession-before
ssh-keygen -q -t ed25519 -N '' -f /fixture/successor-host
new_hash=$(awk '{print $2}' /fixture/successor-host.pub | base64 -d | sha256sum | cut -d' ' -f1)
test "$new_hash" != "$old_hash"
active="v1:$authority:$new_activation:$new_hash"
gid=$(id -g dotfixture)
cp -p /etc/dot/profiles/fixture.json /etc/dot/profiles/fixture-retired.json
new_key=$(awk '{print $2}' /fixture/successor-host.pub)
# The base64 key may contain slash. Use a delimiter that is outside base64.
# Rewrite profile explicitly rather than relying on textual substitution.
printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/client","host_key":"%s","authority_id":"%s","activation_id":"%s","principal_id":"%s"}' "$new_key" "$authority" "$new_activation" "$owner" > /etc/dot/profiles/fixture.json
chown root:"$gid" /etc/dot/profiles/fixture.json
chmod 0640 /etc/dot/profiles/fixture.json
sed -i "s/$old_activation/$new_activation/;s/$old_hash/$new_hash/" /etc/dot/authority.json
sed 's@/fixture/host$@/fixture/successor-host@' /fixture/sshd_config > /fixture/successor-sshd_config
capture > /fixture/succession-after
cmp /fixture/succession-before /fixture/succession-after
# Root creates the explicit trusted fixture record only after evidence
# checks. This is not a programmatic certification of external fencing.
chain=/etc/dot/succession-$authority.json
printf '{"authority_id":"%s","records":[{"predecessor":"%s","successor":"%s","host":"127.0.0.1","port":"2222","user":"dotfixture","evidence":"/fixture/succession-before + offline-restored + verified listener/SQL drain","approved":true,"fenced":true,"verified":true}]}' "$authority" "$original" "$active" > "$chain"
chown root:"$gid" "$chain"
chmod 0640 "$chain"
sync -f "$chain"
sync -f /etc/dot
# Open only successor, never old host key/activation; DB unchanged.
psql -X -U postgres -v ON_ERROR_STOP=1 -c 'ALTER ROLE dot_fixture_login LOGIN'
sed -i 's/"enabled":false/"enabled":true/' /etc/dot/authority.json
/usr/sbin/sshd -t -f /fixture/successor-sshd_config
/usr/sbin/sshd -D -f /fixture/successor-sshd_config -E /fixture/successor-sshd.log &
pid=$!
trap 'kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true' EXIT
for i in $(seq 1 50); do
  kill -0 "$pid"
  if grep -q 'Server listening on 127.0.0.1 port 2222' /fixture/successor-sshd.log; then break; fi
  sleep 0.1
done
grep -q 'Server listening on 127.0.0.1 port 2222' /fixture/successor-sshd.log
recover() {
  runuser -u dotfixture -- /opt/dot/bin/dot "$1" --remote "$2" --authority "$3" --repository "$repo" --strand "$strand" --owner "$owner" --request "$4" --format json
}
# Removal of trusted record blocks old-key Resolve without creating a row.
mv "$chain" "$chain.disabled"
rc=0
recover resolve fixture "$original" "$absent" > /fixture/successor-unapproved.json || rc=$?
test "$rc" = 5
grep -F '"reason":"AUTHORITY_UNVERIFIED"' /fixture/successor-unapproved.json
# Previously registered collection must not accept an unapproved endpoint.
rc=0
runuser -u dotfixture -- /opt/dot/bin/dot update --workspace /client-fs/work/empty-collection --format json > /fixture/collection-unapproved-successor.json || rc=$?
test "$rc" != 0
! grep -F '"status":"OK"' /fixture/collection-unapproved-successor.json
mv "$chain.disabled" "$chain"
rc=0
recover resolve fixture-retired "$original" "$absent" > /fixture/successor-retired.json || rc=$?
test "$rc" = 5
rc=0
recover resolve fixture "v1:33333333-3333-4333-8333-333333333333:$old_activation:$old_hash" "$absent" > /fixture/successor-other-lineage.json || rc=$?
test "$rc" = 5
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE request_id='$absent'")" = 0
recover result fixture "$original" "$accepted" > /fixture/successor-accepted.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/successor-accepted.json
grep -F "\"authority_binding\":\"$original\"" /fixture/successor-accepted.json
grep -F "\"serving_authority_binding\":\"$active\"" /fixture/successor-accepted.json
grep -F '"revision_id":"00000000-0000-4000-8000-00000000003c"' /fixture/successor-accepted.json
grep -F '"transaction_id":"00000000-0000-4000-8000-00000000003d"' /fixture/successor-accepted.json
recover result fixture "$original" "$barrier" > /fixture/successor-barrier.json
grep -F '"reason":"RESOLVED"' /fixture/successor-barrier.json
grep -F '"input_digest":null' /fixture/successor-barrier.json
recover resolve fixture "$original" "$accepted" > /fixture/successor-accepted-resolve.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/successor-accepted-resolve.json
recover resolve fixture "$original" "$absent" > /fixture/successor-resolved.json
grep -F '"reason":"RESOLVED"' /fixture/successor-resolved.json
grep -F "\"serving_authority_binding\":\"$active\"" /fixture/successor-resolved.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE request_id='$absent' AND outcome=2 AND input_digest IS NULL")" = 1
# Guarded approval from old activation commits exact old key and bytes.
key=$(sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p' /fixture/succession-freeze.json)
full=$(cat /fixture/succession-approval)
test "${#full}" = 64
editor commit -m 'approved before activation rotation' --expect "$full" --format json > /fixture/successor-commit.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/successor-commit.json
grep -F "\"request_id\":\"$key\"" /fixture/successor-commit.json
grep -F "\"input_digest\":\"$full\"" /fixture/successor-commit.json
grep -F "\"authority_binding\":\"$original\"" /fixture/successor-commit.json
grep -F "\"serving_authority_binding\":\"$active\"" /fixture/successor-commit.json
editor status --format json > /fixture/successor-status.json
grep -F '"dirty":false' /fixture/successor-status.json
grep -F "\"authority_binding\":\"$original\"" /fixture/successor-status.json
editor log --limit 1 --format json > /fixture/successor-log.json
grep -F '"sequence":"2"' /fixture/successor-log.json
editor update --format json > /fixture/successor-update.json
grep -F '"sequence":"2"' /fixture/successor-update.json
# Actual approved successor can retain existing original-bound member
# snapshots and register a new customer without rebinding collection lineage.
collection_repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='repository-collection-fixture'")
runuser -u dotfixture -- /opt/dot/bin/dot --remote fixture strand create --repository "$collection_repo" --name succession-customer --format json > /fixture/collection-successor-created.json
new_customer=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$collection_repo' AND name='succession-customer'")
runuser -u dotfixture -- /opt/dot/bin/dot update --workspace /client-fs/work/empty-collection --format json > /fixture/collection-successor-update.json
grep -F '"updated":1' /fixture/collection-successor-update.json
grep -F '"skipped":3' /fixture/collection-successor-update.json
grep -F '"local_state":"READY"' /fixture/collection-successor-update.json
runuser -u dotfixture -- /opt/dot/bin/dot status --workspace "/client-fs/work/empty-collection/$new_customer" --format json > /fixture/collection-successor-member.json
grep -F "\"authority_binding\":\"$original\"" /fixture/collection-successor-member.json
echo 'REPOSITORY_COLLECTION_SUCCESSION complete'
test -z "$(ls -A /client-fs/stage)"
# End disposable successor operation without reopening predecessor.
sed -i 's/"enabled":true/"enabled":false/' /etc/dot/authority.json
kill "$pid"
wait "$pid" || true
trap - EXIT
psql -X -U postgres -v ON_ERROR_STOP=1 -c 'ALTER ROLE dot_fixture_login NOLOGIN'
echo 'SUCCESSION_CLI_FIXTURE complete'
