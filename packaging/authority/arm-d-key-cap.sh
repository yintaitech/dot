# Sourced only inside the disposable ARM-D measured fixture. Real host-local
# root and remote management paths contend on the same key-publication lock.
cap_target=ffffffff-ffff-4fff-8fff-000000000001
cap_other=ffffffff-ffff-4fff-8fff-000000000002
for k in a b c; do
 ssh-keygen -q -t ed25519 -N '' -f "$d/cap-$k"
 sudo install -o root -g root -m 0644 "$d/cap-$k.pub" "$root/fs/cap-$k.pub"
 sudo install -o root -g root -m 0644 "$d/cap-$k.pub" "$root/authority/cap-$k.pub"
done
cap_fingerprint() { ssh-keygen -lf "$d/cap-$1.pub" | cut -d ' ' -f2; }
cap_prepare(){
 docker rm -f "$authority" >/dev/null
 sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal" "prepare-$1"
 start_measured "$keys_tag" -v "$d/audit:/var/log/dot"
}
cap_remote_add(){ measured admin principal key add --principal "$1" --key-file "/client-fs/cap-$2.pub" --remote release-admin --format json; }
cap_local_add(){ dot_auth admin principal key add --principal "$1" --key-file "/etc/dot/cap-$2.pub" --format json; }
cap_remote_count(){
 measured admin principal key list --principal "$1" --remote release-admin --format json |
 jq -er 'select(.status=="OK")|.data|length'
}
cap_file_digest(){ sudo sha256sum "$root/authority/authorized_keys" | cut -d ' ' -f1; }
cap_refused(){
 local lane=$1 key=$2 rc=0
 "cap_${lane}_add" "$cap_target" "$key" >"$d/cap-$lane-refused" || rc=$?
 test "$rc" = 8
 if [[ $lane == remote ]]; then
  jq -e '.status=="LIMIT_EXCEEDED" and .authority_outcome=="NOT_ACCEPTED" and .data==null' "$d/cap-$lane-refused"
 else
  jq -e '.status=="LIMIT_EXCEEDED"' "$d/cap-$lane-refused"
 fi
}

cap_prepare cap99
test "$(cap_remote_count "$cap_target")" = 99
cap_remote_add "$cap_target" a | jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"'
test "$(cap_remote_count "$cap_target")" = 100
cap_before=$(cap_file_digest)
cap_refused local b
cap_refused remote b
cap_local_add "$cap_target" a | jq -e '.status=="OK"'
cap_remote_add "$cap_target" a | jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"'
test "$(cap_file_digest)" = "$cap_before"
cap_local_add "$cap_other" c | jq -e '.status=="OK"'
test "$(cap_remote_count "$cap_other")" = 1
dot_auth admin principal key revoke --principal "$cap_target" --fingerprint "$(cap_fingerprint a)" --format json |
 jq -e '.status=="OK"'
cap_remote_add "$cap_target" b | jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"'
test "$(cap_remote_count "$cap_target")" = 100

cap_prepare cap99
(cap_local_add "$cap_target" a >"$d/cap-race-local";) &
local_job=$!
(cap_remote_add "$cap_target" b >"$d/cap-race-remote";) &
remote_job=$!
local_rc=0; wait "$local_job" || local_rc=$?
remote_rc=0; wait "$remote_job" || remote_rc=$?
test "$(cap_remote_count "$cap_target")" = 100
case "$local_rc:$remote_rc" in
 0:8) winner=a; loser=b; loser_lane=remote ;;
 8:0) winner=b; loser=a; loser_lane=local ;;
 *) echo "unexpected cap race exits=$local_rc:$remote_rc" >&2; return 1 ;;
esac
local_status=$(jq -er '.status' "$d/cap-race-local")
remote_status=$(jq -er '.status' "$d/cap-race-remote")
loser_status=$(jq -er '.status' "$d/cap-race-$loser_lane")
[[ "$loser_status" == LIMIT_EXCEEDED || "$loser_status" == RETRYABLE ]]
if [[ $loser_lane == remote ]]; then
 jq -e '.authority_outcome=="NOT_ACCEPTED"' "$d/cap-race-remote"
fi
# Even an explicitly non-accepting RETRYABLE result reconciles to the
# authoritative 100-key capacity now that both operations have quiesced.
cap_refused "$loser_lane" "$loser"
measured admin principal key list --principal "$cap_target" --remote release-admin --format json |
 jq -e --arg winner "$(cap_fingerprint "$winner")" --arg loser "$(cap_fingerprint "$loser")" \
  '.data|length==100 and any(.[]; .fingerprint==$winner) and all(.[]; .fingerprint!=$loser)'
echo "DOT_ARM_D_KEY_CAP_RACE winner=$winner local_status=$local_status remote_status=$remote_status persisted_keys=100"

cap_prepare legacy101
test "$(cap_remote_count "$cap_target")" = 101
cap_before=$(cap_file_digest)
cap_refused local a
cap_refused remote a
test "$(cap_file_digest)" = "$cap_before"
legacy_fingerprint=$(sudo jq -er '.[-1].fingerprint' "$d/expected-keys.json")
dot_auth admin principal key revoke --principal "$cap_target" --fingerprint "$legacy_fingerprint" --format json |
 jq -e '.status=="OK"'
test "$(cap_remote_count "$cap_target")" = 100
cap_refused remote a
echo 'DOT_ARM_D_KEY_CAP complete per_principal_limit=100 local_and_remote=true idempotent_at_cap=true distinct_101_denied_no_write=true revoke_frees_one=true cross_principal_independent=true local_remote_race=true historical_101_readable_revocable_no_truncation=true'
