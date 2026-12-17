#!/bin/bash
# Actual Dot client and authority, disposable keys/DB only. The proxy
# is external to the product binaries and suppresses genuine wire bytes.
set -euo pipefail
source /src/tests/ssh/repo_fixture_helpers.sh
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
uid=$(id -u dotfixture)
gid=$(id -g dotfixture)
install -m 0755 /fixture/faultproxy /opt/dot/bin/faultproxy
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/fault-evidence
bash /src/tests/ssh/e6_t08_app_log.sh | tee /fixture/e6-t08-app-log.log
grep -Fx 'E6_T08_LOST_ACK_APP_LOG complete genuine_lost_end=true app_append_failed=true local_terminal_write_failed=true head_advanced=true revoked_denied=true admin_original_exact=true result_rows_unchanged=true pending_preserved=true' /fixture/e6-t08-app-log.log
profile=/etc/dot/profiles/fixture.json
cp -p "$profile" /fixture/fault-profile-original
cp -p /etc/dot/authorized_keys /fixture/fault-keys-original
restore() {
  cp -p /fixture/fault-profile-original "$profile"
  cp -p /fixture/fault-keys-original /etc/dot/authorized_keys
}
trap restore EXIT
repo=$(psql -X -U postgres -Atc "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
owner=00000000-0000-4000-8000-000000000003
test -n "$repo"
for mode in before-control after-control partial-input after-descriptor partial-metadata partial-content lost-end truncated-end finalize-read kill-client; do
  restore
  # Dedicated Genesis and independent expected result counts per case.
  fixture_add "/client-fs/work/fault-$mode" "fault-$mode" > "/fixture/fault-$mode-create.json"
  strand=$(psql -X -U postgres -Atc "SELECT strand_id FROM dot.strands WHERE repository_id='$repo' AND name='fault-$mode'")
  test -n "$strand"
  root="/client-fs/work/fault-$mode/fault-$mode"
  fixture_checkout "$(dirname "$root")" "$(basename "$root")" > "/fixture/fault-$mode-checkout.json"
  grep -F '"sequence":"0"' "/fixture/fault-$mode-checkout.json"
  editor() {
    (cd "$root"; runuser -u dotfixture -- /opt/dot/bin/dot "$@")
  }
  runuser -u dotfixture -- sh -c 'printf "%s\n" "$1" > "$2/facts.md"' sh "reviewed-$mode" "$root"
  editor freeze --format json > "/fixture/fault-$mode-freeze.json"
  key=$(sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p' "/fixture/fault-$mode-freeze.json")
  asset=$(sed -n 's/.*"asset_digest":"\([^"]*\)".*/\1/p' "/fixture/fault-$mode-freeze.json")
  candidate=$(sed -n 's/.*"candidate_path":"\([^"]*\)".*/\1/p' "/fixture/fault-$mode-freeze.json")
  test -n "$key"
  test -n "$candidate"
  be64() {
    local n=$1 shift
    for shift in 56 48 40 32 24 16 8 0; do
      printf '%b' "\\$(printf '%03o' "$(( (n >> shift) & 255 ))")"
    done
  }
  hex_bytes() {
    printf '%b' "$(printf '%s' "$1" | sed 's/../\\x&/g')"
  }
  message="fault $mode"
  {
    printf 'DOT-COMMIT-METADATA-V1\000'
    be64 "${#message}"
    printf '%s\000' "$message"
  } > /fixture/fault-meta
  {
    printf 'DOT-METADATA-BINDING-V1\000\001'
    be64 "$(stat -c %s /fixture/fault-meta)"
    openssl dgst -sha256 -binary /fixture/fault-meta
  } > /fixture/fault-meta-binding
  full=$({
    printf 'DOT-INPUT-BINDING-V2\000'
    hex_bytes "$asset"
    openssl dgst -sha256 -binary /fixture/fault-meta-binding
  } | sha256sum | cut -d' ' -f1)
  test "${#full}" = 64
  # Post-freeze live bytes must survive acceptance and rejection.
  runuser -u dotfixture -- sh -c 'printf "%s\n" "$1" > "$2/facts.md"' sh "later-$mode" "$root"
  ssh-keygen -q -t ed25519 -N '' -f "/fixture/fault-$mode-key"
  install -m 0600 -o "$uid" -g "$gid" "/fixture/fault-$mode-key" "/client-fs/fault-$mode-key"
  printf 'restrict,command="/opt/dot/bin/faultproxy %s %s" %s\n' "$mode" "$owner" "$(cat "/fixture/fault-$mode-key.pub")" >> /etc/dot/authorized_keys
  sed -i "s@/client-fs/client\"@/client-fs/fault-$mode-key\"@" "$profile"
  marker="/client-fs/fault-evidence/$mode"
  rc=0
  if test "$mode" = kill-client; then
    # Keep the root supervisor PID distinct from the actual Dot child.
    # Once the external proxy has the accepted END, kill that exact
    # waiting client. No accepting command is ever retried.
    (cd "$root"; exec runuser -u dotfixture -- /opt/dot/bin/dot commit -m "$message" --expect "$full" --format json) > "/fixture/fault-$mode-commit.json" &
    supervisor=$!
    for i in $(seq 1 200); do
      if test -s "$marker"; then break; fi
      kill -0 "$supervisor"
      sleep 0.05
    done
    test -s "$marker"
    client=$(pgrep -P "$supervisor" -x dot)
    test "$(ps -o uid= -p "$client" | tr -d ' ')" = "$uid"
    kill -KILL "$client"
    wait "$supervisor" || rc=$?
    test "$rc" != 0
    touch /client-fs/fault-evidence/release
  else
    editor commit -m "$message" --expect "$full" --format json > "/fixture/fault-$mode-commit.json" || rc=$?
    if test "$mode" = finalize-read; then
      test "$rc" = 7
      grep -F '"authority_outcome":"ACCEPTED"' "/fixture/fault-$mode-commit.json"
      grep -F '"local_state":"FINALIZATION_REQUIRED"' "/fixture/fault-$mode-commit.json"
      test -s "$marker-snapshot"
      revision=$(sed -n 's/.*"revision_id":"\([^"]*\)".*/\1/p' "$marker")
      grep -F "\"revision_id\":\"$revision\"" "$marker-snapshot"
    else
      test "$rc" = 5
      grep -F '"authority_outcome":"UNKNOWN"' "/fixture/fault-$mode-commit.json"
      grep -F '"local_state":"PENDING"' "/fixture/fault-$mode-commit.json"
    fi
    grep -F "\"request_id\":\"$key\"" "/fixture/fault-$mode-commit.json"
  fi
  test -s "$marker"
  grep -F "\"request_id\":\"$key\"" "$marker"
  restore
  if test "$mode" = kill-client; then
    find /tmp -maxdepth 1 -type d -name "dot-client-*" -uid "$uid" > /fixture/fault-orphan-stage.txt
    while IFS= read -r d;do
      test -d "$d"
      test "$(stat -c %u "$d")" = "$uid"
      for child in "$d"/dot-transfer-v1-*;do
        test -d "$child" || continue
        test "$(ls -A "$child")" = known_hosts
      done
    done < /fixture/fault-orphan-stage.txt
  fi
  editor status --format json > "/fixture/fault-$mode-pending.json"
  if test "$mode" = finalize-read; then
    grep -F '"local_state":"FINALIZATION_REQUIRED"' "/fixture/fault-$mode-pending.json"
    grep -F '"status":"ACCEPTED"' "/fixture/fault-$mode-pending.json"
  else
    grep -F '"local_state":"PENDING"' "/fixture/fault-$mode-pending.json"
  fi
  grep -F "\"request_id\":\"$key\"" "/fixture/fault-$mode-pending.json"
  grep -F "$full" "/fixture/fault-$mode-pending.json"
  printf 'reviewed-%s\n' "$mode" | cmp - "$candidate/facts.md"
  printf 'later-%s\n' "$mode" | cmp - "$root/facts.md"
  # An attempt at another commit must be blocked by the retained Pending
  # even after the ordinary authenticated endpoint is restored.
  rc=0
  editor commit -m 'forbidden fresh key' --format json > "/fixture/fault-$mode-blocked.json" || rc=$?
  test "$rc" = 7
  case "$mode" in
    before-control|after-control|partial-input|after-descriptor|partial-metadata|partial-content) pre_acceptance=1 ;;
    *) pre_acceptance=0 ;;
  esac
  if test "$pre_acceptance" = 1; then
    test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 0
    test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand'")" = 0
    rc=0
    editor result --pending --format json > "/fixture/fault-$mode-result.json" || rc=$?
    test "$rc" = 5
    grep -F '"authority_outcome":"UNKNOWN"' "/fixture/fault-$mode-result.json"
    editor resolve --pending --format json > "/fixture/fault-$mode-resolved.json"
    grep -F '"reason":"RESOLVED"' "/fixture/fault-$mode-resolved.json"
    grep -F "\"request_id\":\"$key\"" "/fixture/fault-$mode-resolved.json"
    test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand' AND request_id='$key' AND outcome=2 AND input_digest IS NULL")" = 1
    test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 0
    test -d "$candidate"
  else
    grep -F '"status":"ACCEPTED"' "$marker"
    grep -F "\"input_digest\":\"$full\"" "$marker"
    test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand' AND request_id='$key' AND outcome=1 AND encode(input_digest,'hex')='$full'")" = 1
    test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE repository_id='$repo' AND strand_id='$strand'")" = 1
    test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE repository_id='$repo' AND strand_id='$strand' AND bytes=convert_to(E'reviewed-$mode\\n','UTF8')")" = 1
    editor result --pending --format json > "/fixture/fault-$mode-result.json"
    grep -F '"authority_outcome":"ACCEPTED"' "/fixture/fault-$mode-result.json"
    grep -F "\"request_id\":\"$key\"" "/fixture/fault-$mode-result.json"
    grep -F "\"input_digest\":\"$full\"" "/fixture/fault-$mode-result.json"
    grep -F '"local_state":"READY"' "/fixture/fault-$mode-result.json"
    test ! -e "$candidate"
  fi
  editor status --format json > "/fixture/fault-$mode-ready.json"
  grep -F '"local_state":"READY"' "/fixture/fault-$mode-ready.json"
  grep -F '"dirty":true' "/fixture/fault-$mode-ready.json"
  printf 'later-%s\n' "$mode" | cmp - "$root/facts.md"
  test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$strand'")" = 1
  # Original-key recovery must reclaim the dead client's scratch itself.
  test -z "$(ls -A /client-fs/stage)"
  printf 'FAULT_CASE %s exact original key recovered\n' "$mode"
done
restore
trap - EXIT
rm /opt/dot/bin/faultproxy
for mode in before-control after-control partial-input after-descriptor partial-metadata partial-content lost-end truncated-end finalize-read kill-client; do
  rm "/client-fs/fault-$mode-key"
done
echo 'LOST_ACK_CLI_FIXTURE complete'
