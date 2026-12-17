# Called only inside the real disposable C3 smoke, after original oracles.
# Production executable and the independently compiled fault helper use
# the same policy, entrypoint, DB/TLS/SSH route, guards and publisher.
prod_image="$keys_image"
fixture_audit="$c3/audit/arm-key-audit.jsonl"
fixture_fence="$c3/audit/.arm-key-audit-inflight"
fixture_stage="$c3/audit/.review-stage"
fixture_control="$c3/audit/.review-control"
fixture_release="$c3/audit/.review-release"
fixture_released="$c3/audit/.review-released"

test_ok_sudo(){
 docker exec -u 10002:10002 "$authority" /usr/bin/sudo -n -l -- /opt/dot/libexec/dot-key-helper >/dev/null
}
deny_sudo(){
 if docker exec "$@" >/dev/null 2>&1; then return 1; fi
}
test_ok_sudo
deny_sudo -u 10002:10002 "$authority" /usr/bin/sudo -n -l -- /opt/dot/libexec/dot-key-helper unexpected
deny_sudo -u 10002:10002 "$authority" /usr/bin/sudo -n -l -- /bin/sh
deny_sudo -u 10001:10001 "$authority" /usr/bin/sudo -n -l -- /opt/dot/libexec/dot-key-helper
deny_sudo -u 10002:10002 "$authority" /opt/dot/libexec/dot-key-helper
sudo install -m 0755 "$c3/build/dot-key-helper" "$c3/incorrect-helper"
sudo sh -c 'printf x >> "$1"' sh "$c3/incorrect-helper"
restart_c3 -v "$c3/incorrect-helper:/opt/dot/libexec/dot-key-helper:ro"
deny_sudo -u 10002:10002 "$authority" /usr/bin/sudo -n -l -- /opt/dot/libexec/dot-key-helper
expect_key 2 "$c3/incorrect-digest" list --principal "$principal" --remote release-admin --format json
restart_c3
echo 'DOT_ARM_C3_REVIEW_POLICY production_image=true exact_allowed=true arguments_denied=true other_executable_denied=true ordinary_uid_denied=true raw_unprivileged_denied=true digest_denied=true'

mkdir "$c3/review-build"
docker run --rm -v "$PWD:/src:ro" -v "$c3/review-build:/out" -w /src \
  -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=amd64 \
  golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 \
  sh -ec 'go mod download; go mod verify
    go build -trimpath -ldflags="-X main.helper=/opt/dot/libexec/dot-key-helper" -o /out/review-launcher ./packaging/authority/arm-c2/launcher
    go build -trimpath -tags dot_arm_key_review_fixture -ldflags="-s -w" -o /out/dot-key-helper ./cmd/dot-key-helper'
docker exec "$authority" sh -ec 'install -d -m 0755 /fixture; touch /fixture/extra-fd'
docker cp "$c3/review-build/review-launcher" "$authority:/fixture/review-launcher"
mkfifo "$c3/review-stdin"
docker exec -i -u 10002:10002 -e SSH_ORIGINAL_COMMAND=cancel "$authority" /fixture/review-launcher <"$c3/review-stdin" >"$c3/review-launch.out" &
cancel_job=$!
exec {review_stdin}>"$c3/review-stdin"
prod_helper_pid() {
 docker exec "$authority" sh -ec '
  for d in /proc/[0-9]*; do
    [ "$(readlink "$d/exe" 2>/dev/null || true)" = /opt/dot/libexec/dot-key-helper ] || continue
    printf "%s\n" "${d##*/}"
    exit 0
  done
  exit 1'
}
helper_pid=
for _ in $(seq 1 30); do
 helper_pid=$(prod_helper_pid) && break
 sleep .05
done
test -n "$helper_pid"
# The nonroot test launcher actually passed a descriptor for /fixture/extra-fd.
# The packaged sudo policy must remove it before root executes the helper.
docker exec "$authority" sh -ec '
 test "$(stat -c "%u" "/proc/$1")" = 0
 test -d "/proc/$1/fd"
 for f in "/proc/$1/fd/"*; do
  test "$(readlink "$f" || true)" != /fixture/extra-fd
 done
' sh "$helper_pid"
exec {review_stdin}>&-
wait "$cancel_job"
grep -Eq '^C2_REAPED sudo_pid=[0-9]+$' "$c3/review-launch.out"
if prod_helper_pid; then return 1; fi
echo 'DOT_ARM_C3_REVIEW_SUPERVISION production_image=true foreign_fd_closed=true cancel_reaped=true root_helper_gone=true'

install -m 0755 packaging/authority/key-entrypoint.sh "$c3/review-build/key-entrypoint.sh"
review_digest=$(sha256sum "$c3/review-build/dot-key-helper" | cut -d " " -f1)
docker build -f packaging/authority/Dockerfile.keys --build-arg "AUTHORITY_IMAGE=$image" -t "$review_image" "$c3/review-build"
keys_image="$review_image"
open_review(){
 docker rm -f "$authority" >/dev/null 2>&1 || true
 sudo rm -f "$fixture_control" "$fixture_stage" "$fixture_fence" "$fixture_release" "$fixture_released"
 sudo install -o root -g root -m 0600 /dev/null "$fixture_audit"
 if test -n "${1:-}"; then
  printf '%s\n' "$1" >"$c3/control"
  sudo install -o root -g root -m 0600 "$c3/control" "$fixture_control"
 fi
 c3_config true "$review_digest"
 restart_c3
}
fault_add(){
 key_cli add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
}
expect_unknown(){
 jq -e '.status=="UNKNOWN" and .authority_outcome=="UNKNOWN" and .data==null' "$1"
}
key_published(){
 # Confirm the exact derived Ed25519 fingerprint in the real local key file.
 dot_auth admin principal key list --principal "$principal" --format json |
  jq -e --arg fp "$fault_fingerprint" 'any(.data[]; .fingerprint==$fp)'
}
reset_test_key(){
 dot_auth admin principal key revoke --principal "$principal" --fingerprint "$fault_fingerprint" --format json | jq -e '.status=="OK"'
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
}
await_stage(){
 local stage=$1 pid now
 for _ in $(seq 1 60); do
  now=$(sudo cat "$fixture_stage" 2>/dev/null || true)
  if [[ $now =~ ^${stage}\ ([0-9]+)$ ]]; then
   pid="${BASH_REMATCH[1]}"
   # Pre-admission is a synchronous gate; the after-rename crash still
   # requires the real helper to have received its stop signal.
   if [[ $stage == pre-admit ]]; then
    docker exec "$authority" sh -ec 'kill -0 "$1"' sh "$pid" || return 1
    printf '%s\n' "$pid"; return 0
   fi
   if docker exec "$authority" sh -ec 'grep -Eq "^State:[[:space:]]+T" "/proc/$1/status"' sh "$pid"; then
    printf '%s\n' "$pid"; return 0
   fi
  fi
  sleep .1
 done
 echo "Missing stopped C3 review phase: $stage" >&2
 return 1
}
capture >"$c3/review-rows.before"

# Actual logical cap refusal: fill the log with valid complete pairs, leaving
# less than the mandatory full admission+terminal reservation.
open_review
sudo python3 - "$c3/complete-pairs" "$fixture_audit" <<'PY_CAPACITY'
import sys
with open(sys.argv[1], 'rb') as source:
    pair = source.readline() + source.readline()
assert 0 < len(pair) < 2048
cap = 16 << 20
content = pair * (cap // len(pair))
assert cap - 2048 < len(content) <= cap
with open(sys.argv[2], 'wb') as audit:
    audit.write(content)
PY_CAPACITY
sudo sha256sum "$fixture_audit" >"$c3/capacity.before"
expect_key 3 "$c3/capacity" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
sudo sha256sum "$fixture_audit" | cmp "$c3/capacity.before" -
sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -

# At both real durability boundaries inject EIO immediately before the
# specified fsync. The bytes are genuinely selected by the production writer.
for fault in key-directory-sync terminal-sync; do
 open_review "$fault-eio"
 rc=0; fault_add >"$c3/$fault.result" || rc=$?
 test "$rc" = 5; expect_unknown "$c3/$fault.result"
 key_published
 sudo test -f "$fixture_fence"
 expect_key 3 "$c3/$fault.fenced" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
 sudo cp "$fixture_audit" "$c3/$fault.audit"
 if [[ $fault == key-directory-sync ]]; then
  sudo jq -se 'length==2 and .[0].disposition=="ADMITTED" and .[1].disposition=="UNKNOWN"' "$c3/$fault.audit"
 else
  sudo jq -se 'length==2 and .[0].disposition=="ADMITTED" and .[1].disposition=="OK"' "$c3/$fault.audit"
 fi
 reset_test_key
done

# SIGKILL after the actual rename, while the publisher is stopped before
# directory fsync. Reopen the same audit mount and verify persistent fencing.
open_review key-directory-sync-stop
fault_add >"$c3/process-kill.result" &
writing_job=$!
helper_pid=$(await_stage key-directory-sync)
sudo test -f "$fixture_fence"
sudo grep -Fq -- "$(cut -d ' ' -f2 "$c3/c3-fault-key.pub")" "$root/authority/authorized_keys"
docker exec "$authority" sh -ec 'kill -KILL "$1"' sh "$helper_pid"
rc=0; wait "$writing_job" || rc=$?
test "$rc" = 5; expect_unknown "$c3/process-kill.result"
restart_c3
expect_key 3 "$c3/process-kill-fenced" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
sudo jq -se 'length==1 and .[0].disposition=="ADMITTED"' "$fixture_audit"
reset_test_key
echo 'DOT_ARM_C3_REVIEW_MUTATION_FAULTS capacity_refused_before_mutation=true directory_fsync_eio_unknown=true terminal_fsync_eio_unknown=true killed_after_rename_unknown=true restart_fence=true exact_local_reconciliation=true'

# Compete with the genuinely launched helper before root takes the current
# management guard. Exact original enrollment must never be replaced by a
# freshly registered enrollment of the same physical key.
manager_fp=$(ssh-keygen -lf "$root/manager.pub" | cut -d ' ' -f2)
enrolled() {
 dot_auth admin authority list --format json |
  jq -er --arg fp "$manager_fp" '.data[]|select(.fingerprint==$fp)|.enrollment_id'
}
grant_manager() {
 dot_auth admin authority grant --principal "$principal" --key-file /etc/dot/manager.pub --format json |
  jq -er '.data[0].enrollment_id'
}
old_enrollment=$(enrolled)
revocation_guard_refusals=0
review_lock_snapshot() {
 # Capture only kernel lock ownership, never process arguments or environment.
 sudo python3 - "$root/authority/management_authorized_keys.lock" "$race" "$1" <<'PY_REVIEW_LOCK'
import os
import sys

path, race, trial = sys.argv[1:]
st = os.stat(path, follow_symlinks=False)
identity = (os.major(st.st_dev), os.minor(st.st_dev), st.st_ino)
holders = 0
with open("/proc/locks", encoding="ascii") as locks:
    for line in locks:
        fields = line.split()
        if len(fields) < 6 or fields[1] != "FLOCK":
            continue
        major, minor, inode = fields[5].split(":")
        if (int(major, 16), int(minor, 16), int(inode)) != identity:
            continue
        holders += 1
        pid = int(fields[4])
        process = "unavailable"
        try:
            with open(f"/proc/{pid}/status", encoding="ascii") as status:
                safe = {"Name", "State", "NSpid"}
                process = " ".join(repr(line.strip()) for line in status if line.split(":", 1)[0] in safe)
        except OSError:
            pass
        print(f"DOT_ARM_C3_REVIEW_LOCK_HOLDER race={race} trial={trial} mode={fields[3]} host_pid={pid} {process}")
print(f"DOT_ARM_C3_REVIEW_LOCK_SNAPSHOT race={race} trial={trial} holders={holders}")
PY_REVIEW_LOCK
}
revoke_manager_for_race(){
 local rc=0 status trial
 for trial in 1 2 3; do
  rc=0
  dot_auth admin authority revoke --principal "$principal" --fingerprint "$manager_fp" --format json >"$c3/review-local-revoke.json" || rc=$?
  status=$(jq -r '.status' "$c3/review-local-revoke.json")
  printf 'DOT_ARM_C3_REVIEW_LOCAL_REVOKE race=%s attempt=%s exit=%s status=%s\n' "$race" "$trial" "$rc" "$status"
  if [[ "$rc:$status" == 0:OK ]]; then return 0; fi
  # Host-local RETRYABLE is ErrManagementBusy before publication. Never
  # retry unknown results or a generic denial in this concurrency oracle.
  [[ "$rc:$status" == 8:RETRYABLE ]] || return 1
  revocation_guard_refusals=$((revocation_guard_refusals+1))
  review_lock_snapshot "$trial" || echo 'DOT_ARM_C3_REVIEW_LOCK_SNAPSHOT unavailable'
  sleep .1
 done
 return 1
}
for race in revoked re-enrolled; do
 open_review pre-admit-stop
 fault_add >"$c3/$race.result" &
 writing_job=$!
 helper_pid=$(await_stage pre-admit)
 revoke_manager_for_race
 if [[ $race == re-enrolled ]]; then
  replacement=$(grant_manager)
  test "$replacement" != "$old_enrollment"
 fi
 docker exec "$authority" sh -ec 'kill -0 "$1"' sh "$helper_pid"
 printf '%s\n' "$helper_pid" > "$c3/release"
 sudo install -o root -g root -m 0600 "$c3/release" "$c3/.review-release"
 sudo mv "$c3/.review-release" "$fixture_release"
 rc=0; wait "$writing_job" || rc=$?
 # UNKNOWN is not enough: prove the exact helper observed release, not
 # that it timed out or rejected a malformed marker before admission.
 if ! sudo cmp -s "$c3/release" "$fixture_released"; then
  echo "DOT_ARM_C3_REVIEW_RELEASE missing_or_mismatch race=$race" >&2
  return 1
 fi
 printf 'DOT_ARM_C3_REVIEW_RELEASE confirmed race=%s\n' "$race"
 test "$rc" = 5; expect_unknown "$c3/$race.result"
 sudo test ! -s "$fixture_audit"
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 if [[ $race == revoked ]]; then
  old_enrollment=$(grant_manager)
 fi
done
capture >"$c3/review-rows.after"
cmp "$c3/review-rows.before" "$c3/review-rows.after"
echo "DOT_ARM_C3_REVIEW_ENROLLMENT launched_then_revoked=true same_key_reenrolled_rejected=true old_terminal_not_sent=true ordinary_state_unchanged=true db_rows_unchanged=true confirmed_pre_mutation_retries=$revocation_guard_refusals"
