# Sourced by the dedicated ARM-D fixture. Use the exact separately built
# ARM-B CLI pinned by the DW-02 consumer, not private DotWorks source.
old_armclient admin namespace list --remote release-admin --format jsonl |
 jq -se '.[0].type=="begin" and .[-1].type=="complete" and .[-1].item_count=="10000"'
old_armclient repository catalog --remote release --repository fa100000-0000-4000-8001-000000002710 --format jsonl |
 jq -se '.[0].type=="begin" and .[-1].type=="complete" and .[-1].item_count=="10000"'
c1_expect 5 "$d/b-to-c-status" old_armclient remote status --remote release-admin --format json
jq -e '.status=="UNKNOWN" and .data==null' "$d/b-to-c-status"
echo 'DOT_ARM_D_CONSUMER_PIN B_sha=4d2f2a83ee2fe8e0c226d97cf5a3393924506d17 actual_binary=true old_inventory_and_catalog=true C_management_status_incompatible=true adapter_or_ui_executed=false'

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
for key_size in empty representative upper audit; do
 docker rm -f "$authority" >/dev/null
 sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal" "prepare-$key_size"
 start_measured "$keys_tag" -v "$d/audit:/var/log/dot"
 sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal" "keys-$key_size"
done
docker rm -f "$authority" >/dev/null
sudo cp "$d/authorized.before" "$root/authority/authorized_keys"
start_measured "$keys_tag" -v "$d/audit:/var/log/dot"
python3 packaging/authority/arm-d-revoke.py "$network" "$image" "$root" "$authority" "$principal" "$authority_id" "$activation_id"
measured admin repository list --namespace "arm-d-inventory-$(printf 'n%.0s' {1..220})" --remote release-admin --format jsonl |
 jq -se '.[-1].type=="complete" and .[-1].item_count=="10000"'
