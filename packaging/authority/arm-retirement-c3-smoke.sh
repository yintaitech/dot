# Sourced inside the disposable C3 network, after all unchanged-state
# assertions, with the uninstrumented Authority/Helper selected.
armclient remote status --remote release-admin --features principal_retirement --format json |
 tee "$c3/retirement-capability.json" | jq -e '.status=="OK" and (.data.capabilities|index("principal_retirement"))!=null and (.data.capabilities|index("ordinary_key_management"))!=null'

retire_c3(){
 armclient admin principal retire --remote release-admin --principal "$1" --confirm "$1" --format json
}
target_c3=$(armclient admin principal create --remote release-admin --name 'C3 retirement race fixture' --format json |
 jq -er 'select(.status=="OK")|.data.principal_id')
gen_c3_key c3-race-control
gen_c3_key c3-retirement-race
for k in c3-race-control c3-retirement-race; do
 jq --arg p "$target_c3" --arg f "/client-fs/$k" '.principal_id=$p|.user="dot"|.identity_file=$f'   "$root/manager-profile" >"$c3/$k.profile"
 sudo install -o root -g 10001 -m 0640 "$c3/$k.profile" "$root/client/profiles/$k.json"
done
# Positive control: the same real key-management transport really grants an
# ordinary credential before retirement. The target has no Repository grants.
expect_key 0 "$c3/retirement-control-add" add --principal "$target_c3" --key-file /client-fs/c3-race-control.pub --remote release-admin --format json
jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"' "$c3/retirement-control-add"
armclient remote status --remote c3-race-control --format json |
 jq -e --arg target "$target_c3" '.status=="OK" and .data.principal_id==$target'
test "$(armq "SELECT count(*) FROM dot.repository_grants WHERE principal_id='$target_c3'")" = 0

# Launch both real CLI requests before reading either result. Their order may
# vary; verify admissible intermediate states and the independent final row.
(key_rc=0; key_cli add --principal "$target_c3" --key-file /client-fs/c3-retirement-race.pub --remote release-admin --format json >"$c3/retirement-race-key" || key_rc=$?
 printf '%s\n' "$key_rc" >"$c3/retirement-race-key.exit") &
p_key=$!
(retire_rc=0; retire_c3 "$target_c3" >"$c3/retirement-race-retire" || retire_rc=$?
 printf '%s\n' "$retire_rc" >"$c3/retirement-race-retire.exit") &
p_retire=$!
wait "$p_key"
wait "$p_retire"
key_rc=$(cat "$c3/retirement-race-key.exit")
retire_rc=$(cat "$c3/retirement-race-retire.exit")
case "$key_rc" in
 0) jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"' "$c3/retirement-race-key";;
 3) jq -e '.status=="DENIED_OR_UNAVAILABLE" and .authority_outcome=="NOT_ACCEPTED"' "$c3/retirement-race-key";;
 5) jq -e '.status=="UNKNOWN" and (.authority_outcome==null or .authority_outcome=="UNKNOWN") and .data==null' "$c3/retirement-race-key";;
 8) jq -e '.status=="RETRYABLE" and (.authority_outcome==null or .authority_outcome=="NOT_ACCEPTED")' "$c3/retirement-race-key";;
 *) cat "$c3/retirement-race-key"; exit 1;;
esac
case "$retire_rc" in
 0) jq -e --arg target "$target_c3" '.status=="OK" and .data.principal_id==$target' "$c3/retirement-race-retire";;
 5) jq -e '.status=="UNKNOWN" and (.authority_outcome==null or .authority_outcome=="UNKNOWN") and .data==null' "$c3/retirement-race-retire";;
 8) jq -e '.status=="RETRYABLE" and (.authority_outcome==null or .authority_outcome=="NOT_ACCEPTED")' "$c3/retirement-race-retire";;
 *) cat "$c3/retirement-race-retire"; exit 1;;
esac
# Exact same UUID is safe to reconcile by the documented idempotent CLI.
retire_c3 "$target_c3" | jq -e --arg target "$target_c3" '.status=="OK" and .authority_outcome=="ACCEPTED" and .data.principal_id==$target'
test "$(armq "SELECT count(*) FROM dot.principals WHERE principal_id='$target_c3' AND retired_at IS NOT NULL AND retired_by='$principal'")" = 1
test "$(armq "SELECT count(*) FROM dot.repository_grants WHERE principal_id='$target_c3'")" = 0

# Both the formerly valid key and any racing key must fail admission.
for k in c3-race-control c3-retirement-race; do
 c1_expect 5 "$c3/retirement-$k-denied" armclient remote status --remote "$k" --format json
 jq -e '.status=="UNKNOWN" and .data==null' "$c3/retirement-$k-denied"
done
sudo sha256sum "$root/authority/authorized_keys" >"$c3/retirement-keys.before"
expect_key 3 "$c3/retirement-post-add" add --principal "$target_c3" --key-file /client-fs/c3-retirement-race.pub --remote release-admin --format json
jq -e '.status=="DENIED_OR_UNAVAILABLE" and .authority_outcome=="NOT_ACCEPTED"' "$c3/retirement-post-add"
sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/retirement-keys.before" -
armclient admin principal list-retired --remote release-admin --format json |
 jq -e --arg target "$target_c3" --arg actor "$principal" 'any(.data.principals[]; .principal_id==$target and .retired_by==$actor and (.retired_at|endswith("Z")))'
printf 'DOT_ARM_C3_RETIREMENT_RACE complete real_ssh=true packaged_helper=true pre_retire_ordinary_positive=true post_retire_key_write_denied=true prior_and_race_credentials_denied=true original_operator_attributed=true grant_unchanged=true key_exit=%s retire_exit=%s\n' "$key_rc" "$retire_rc"
