#!/bin/bash
# Disposable fixture only. Root is the trusted external Harness.
set -euo pipefail
source /src/tests/ssh/repo_fixture_helpers.sh
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
useradd -U -M -d /nonexistent -s /usr/sbin/nologin dotagent
command -v pgrep >/dev/null
agent_uid=$(id -u dotagent)
agent_gid=$(id -g dotagent)
editor_uid=$(id -u dotfixture)
editor_gid=$(id -g dotfixture)
test "$agent_uid" != "$editor_uid"
test "$agent_gid" != "$editor_gid"
root="/client-fs/work/agent-fixture/catalog child"
repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='catalog child'")
test -n "$strand"
fixture_checkout "$(dirname "$root")" "$(basename "$root")" > /fixture/agent-checkout.json
grep -F '"sequence":"0"' /fixture/agent-checkout.json
root_id=$(stat -c '%d:%i' "$root")
# Actual DAC denial outside the sandbox too. Only the trusted fixture can
# change live-root group access, and never grants access to its parent.
for p in /client-fs/work/agent-fixture/.dot/registry.sqlite /client-fs/work/agent-fixture/.dot/locks /client-fs/client /client-fs/catalog-reader /etc/dot/authority.json /etc/dot/profiles/fixture.json /client-fs/work/r6-repo/fixture/facts.md; do
  runuser -u dotagent -- sh -c 'test ! -r "$1" && test ! -w "$1" && ! head -c 1 "$1" >/dev/null 2>&1 && ! ( : >> "$1" ) 2>/dev/null' sh "$p"
done
runuser -u dotagent -- sh -c 'test ! -r /var/lib/dot/spool && test ! -w /var/lib/dot/spool && test ! -x /var/lib/dot/spool'
rc=0
runuser -u dotagent -- /opt/dot/bin/dot status --workspace "$root" --format json || rc=$?
test "$rc" = 3
editor() {
  (cd "$root"; runuser -u dotfixture -- /opt/dot/bin/dot "$@")
}
agent_drained() {
  local rc=0
  pgrep -u "$agent_uid" >/dev/null || rc=$?
  test "$rc" = 1
}
agent_edit() {
  # No other process under this dedicated UID is allowed to survive the
  # phase. The fixture owns the exact child and waits for it to exit.
  agent_drained
  chgrp "$agent_gid" "$root"
  chmod 0770 "$root"
  if test -f "$root/facts.md"; then
    chgrp "$agent_gid" "$root/facts.md"
    chmod 0660 "$root/facts.md"
  fi
  DOT_AGENT_PROBE=1 DOT_AGENT_UID="$agent_uid" DOT_AGENT_GID="$agent_gid" DOT_AGENT_PHASE="$1" timeout 20s /fixture/ssh.test -test.v -test.run '^TestIsolatedAgentProbe$' < /dev/null
  agent_drained
  # Revoke the actual separate identity's access before any protected
  # scan. No Agent process or writable fd remains; editor owns root.
  chgrp "$editor_gid" "$root"
  chmod 0700 "$root"
  chown "$editor_uid:$editor_gid" "$root/facts.md"
  chmod 0600 "$root/facts.md"
  test "$(stat -c '%d:%i' "$root")" = "$root_id"
  runuser -u dotagent -- sh -c 'test ! -r "$1" && test ! -w "$1"' sh "$root/facts.md"
}
agent_edit first
printf 'agent reviewed\n' | cmp - "$root/facts.md"
# Fake .dot is a reserved path, not registry authority or an adoption hint.
rc=0
editor freeze --format json > /fixture/agent-fake-marker.json || rc=$?
test "$rc" != 0
test -f "$root/.dot"
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 0
rm "$root/.dot"
editor freeze --format json > /fixture/agent-freeze.json
candidate=$(sed -n 's/.*"candidate_path":"\([^"]*\)".*/\1/p' /fixture/agent-freeze.json)
asset=$(sed -n 's/.*"asset_digest":"\([^"]*\)".*/\1/p' /fixture/agent-freeze.json)
key=$(sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p' /fixture/agent-freeze.json)
test -n "$candidate"
test -n "$key"
printf 'agent reviewed\n' | cmp - "$candidate/facts.md"
runuser -u dotagent -- sh -c 'test ! -r "$1" && test ! -w "$1"' sh "$candidate/facts.md"
be64() {
  local n=$1 shift
  for shift in 56 48 40 32 24 16 8 0; do
    printf '%b' "\\$(printf '%03o' "$(( (n >> shift) & 255 ))")"
  done
}
hex_bytes() {
  printf '%b' "$(printf '%s' "$1" | sed 's/../\\x&/g')"
}
message='isolated reviewed edit'
{
  printf 'DOT-COMMIT-METADATA-V1\000'
  be64 "${#message}"
  printf '%s\000' "$message"
} > /fixture/agent-metadata
{
  printf 'DOT-METADATA-BINDING-V1\000\001'
  be64 "$(stat -c %s /fixture/agent-metadata)"
  openssl dgst -sha256 -binary /fixture/agent-metadata
} > /fixture/agent-metadata-binding
full=$({
  printf 'DOT-INPUT-BINDING-V2\000'
  hex_bytes "$asset"
  openssl dgst -sha256 -binary /fixture/agent-metadata-binding
} | sha256sum | cut -d' ' -f1)
test "${#full}" = 64
# Trusted external review record, outside Agent access; bind original
# scope/key/base from the verified freeze and independently computed input.
printf '%s\n%s\n' "$key" "$full" > /fixture/agent-approval
chmod 0600 /fixture/agent-approval /fixture/agent-freeze.json
sync -f /fixture/agent-approval
agent_edit later
printf 'agent reviewed\n' | cmp - "$candidate/facts.md"
printf 'later agent edit\n' | cmp - "$root/facts.md"
editor commit -m "$message" --expect "$full" --format json > /fixture/agent-accepted.json
grep -F '"authority_outcome":"ACCEPTED"' /fixture/agent-accepted.json
grep -F "\"request_id\":\"$key\"" /fixture/agent-accepted.json
grep -F "\"input_digest\":\"$full\"" /fixture/agent-accepted.json
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'agent reviewed\\n','UTF8')")" = 1
printf 'later agent edit\n' | cmp - "$root/facts.md"
editor status --format json > /fixture/agent-after.json
grep -F '"dirty":true' /fixture/agent-after.json
test -z "$(ls -A /client-fs/stage)"
echo 'AGENT_ISOLATION_FIXTURE complete'
