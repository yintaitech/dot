# Sourced by the dedicated ARM-D fixture. Use the exact separately built
# ARM-B CLI pinned by the DW-02 consumer, not private DotWorks source.
old_armclient admin namespace list --remote release-admin --format jsonl |
 jq -se '.[0].type=="begin" and .[-1].type=="complete" and .[-1].item_count=="10000"'
old_armclient repository catalog --remote release --repository fa100000-0000-4000-8001-000000002710 --format jsonl |
 jq -se '.[0].type=="begin" and .[-1].type=="complete" and .[-1].item_count=="10000"'
c1_expect 5 "$d/b-to-c-status" old_armclient remote status --remote release-admin --format json
jq -e '.status=="UNKNOWN" and .data==null' "$d/b-to-c-status"
echo 'DOT_ARM_D_CONSUMER_PIN B_sha=4d2f2a83ee2fe8e0c226d97cf5a3393924506d17 actual_binary=true old_inventory_and_catalog=true C_management_status_incompatible=true adapter_or_ui_executed=false'
# A16 runs the actual pinned B CLI in a fresh separate client container per
# call, with only its own config and SSH key directory. No Authority/PG mounts.
consumer_ns=$(old_armclient admin namespace create --name arm-d-consumer --remote release-admin --format json |
 jq -er 'select(.status=="OK" and .authority_outcome=="ACCEPTED")|.data.namespace_id')
consumer_repo=$(old_armclient admin repository create --name arm-d-consumer/customer --admin "$principal" --remote release-admin --format json |
 jq -er --arg ns "$consumer_ns" 'select(.status=="OK" and .authority_outcome=="ACCEPTED" and .data.namespace_id==$ns)|.data.repository_id')
old_armclient admin namespace list --remote release-admin --format json |
 jq -e --arg id "$consumer_ns" 'any(.data[]; .namespace_id==$id and .name=="arm-d-consumer")'
old_armclient admin repository list --namespace arm-d-consumer --remote release-admin --format jsonl |
 jq -se --arg id "$consumer_repo" 'length==3 and .[-1].type=="complete" and .[1].data.repository_id==$id and .[1].data.effective_role=="admin"'
old_armclient repository catalog --name arm-d-consumer/customer --remote release --format json |
 jq -e --arg id "$consumer_repo" '.status=="OK" and .data.repository.repository_id==$id and .data.strands==[]'
test "$(armq "SELECT count(*) FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) JOIN dot.repository_grants g USING(repository_id)
 WHERE r.repository_id='$consumer_repo' AND n.namespace_id='$consumer_ns' AND g.principal_id='$principal' AND g.role=3")" = 1
echo 'DOT_ARM_D_CONSUMER_WORKFLOW actual_pinned_B=true separate_client=true management_create_find=true independent_sql_grant=true ordinary_read=true no_authority_or_db_mount=true actual_adapter_ui=false'
python3 packaging/authority/arm-d-drop-terminal.py "$network" "$image" "$root" "$principal" "$authority_id" "$activation_id" catalog -
test "$(armq "SELECT count(*) FROM dot.namespaces WHERE name='arm-d-lost'")" = 1
test "$(armq "SELECT count(*) FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) JOIN dot.repository_grants g USING(repository_id)
 WHERE n.name='arm-d-lost' AND r.name='customer' AND g.principal_id='$principal' AND g.role=3")" = 1
echo 'DOT_ARM_D_TERMINAL_SQL independently_confirmed_namespace_and_repository=true exact_rows_and_grant=true no_repeat=true'



sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal" principal
ssh-keygen -q -t ed25519 -N '' -f "$d/arm-d-key"
sudo install -o root -g root -m 0644 "$d/arm-d-key.pub" "$root/fs/arm-d-key.pub"
docker rm -f "$authority" >/dev/null
arm_d_config true
# Real missing-bind negative, distinct from C3's nested file case.
start_measured "$keys_tag"
measured remote status --remote release-admin --format json |
 jq -e '.status=="OK" and (.data.capabilities|index("ordinary_key_management"))==null and (.data.capabilities|index("principal_management"))!=null'
rc=0; measured admin principal key list --principal ffffffff-ffff-4fff-8fff-000000000001 --remote release-admin --format json >"$d/missing-audit" || rc=$?
test "$rc" = 2
jq -e '.status=="UNSUPPORTED"' "$d/missing-audit"
echo 'DOT_ARM_D_MISSING_AUDIT complete actual_optional_image=true ordinary_key_capability_hidden=true principal_management_usable=true'
source packaging/authority/arm-d-key-cap.sh
for key_size in empty representative upper audit; do
 docker rm -f "$authority" >/dev/null
 sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal" "prepare-$key_size"
 start_measured "$keys_tag" -v "$d/audit:/var/log/dot"
 sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal" "keys-$key_size"
done
docker rm -f "$authority" >/dev/null
sudo cp "$d/authorized.before" "$root/authority/authorized_keys"
start_measured "$keys_tag" -v "$d/audit:/var/log/dot"
python3 packaging/authority/arm-d-drop-terminal.py "$network" "$image" "$root" "$principal" "$authority_id" "$activation_id" key "$(cut -d ' ' -f2 "$d/arm-d-key.pub")"
target_fp=$(ssh-keygen -lf "$d/arm-d-key.pub" | cut -d ' ' -f2)
dot_auth admin principal key list --principal ffffffff-ffff-4fff-8fff-000000000001 --format json |
 jq -e --arg fp "$target_fp" '.status=="OK" and (.data|length)==1 and .data[0].fingerprint==$fp'
echo 'DOT_ARM_D_TERMINAL_KEY independently_confirmed_selected_file=true exact_fingerprint=true no_repeat=true'
measured admin principal key revoke --principal ffffffff-ffff-4fff-8fff-000000000001 --fingerprint "$target_fp" --remote release-admin --format json |
 jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"'
python3 packaging/authority/arm-d-revoke.py "$network" "$image" "$root" "$authority" "$principal" "$authority_id" "$activation_id"
measured admin repository list --namespace "arm-d-inventory-$(printf 'n%.0s' {1..220})" --remote release-admin --format jsonl |
 jq -se '.[-1].type=="complete" and .[-1].item_count=="10000"'
