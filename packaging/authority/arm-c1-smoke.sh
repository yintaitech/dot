# Sourced by smoke.sh after ARM-01B. All work is in its disposable network.
# C1 must remain nonroot and work without a privileged helper or sudo.
c1files="$root/arm-c1"
mkdir "$c1files"
c1_expect(){
 local rc=0 expected=$1 output=$2
 shift 2
 "$@" >"$output" || rc=$?
 test "$rc" = "$expected"
}
old_armclient(){
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /opt/dot/bin/dot \
   -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" \
   -v "$DOT_ARM_B_COMPAT_BINARY:/opt/dot/bin/dot:ro" "$image" "$@"
}
disable_c1_auth(){
 docker rm -f "$authority" >/dev/null
 if docker inspect "$authority" >/dev/null 2>&1; then return 1; fi
}
c1_no_principal(){
 test "$(armq "SELECT count(*) FROM dot.principals WHERE display_label='$1'")" = 0
}

c1_expect 2 "$c1files/disabled" armclient admin principal create --remote release-admin --name disabled-must-not-create --format json
jq -e '.status=="UNSUPPORTED" and .authority_outcome==null and .data==null' "$c1files/disabled"
c1_no_principal disabled-must-not-create
c1_wire(){
 python3 packaging/authority/arm-c1-drop.py "$network" "$image" "$root" "$principal" "$authority_id" "$activation_id" "$1"
}
c1_wire disabled
c1_no_principal c1-wire-disabled


# Independently build the exact merged B source using the same pinned Go
# image as the normal CLI build; no legacy binary enters dist or the image.
# Mount only archived source and the empty output directory, not fixture keys.
c1_build_b(){
 local base=4d2f2a83ee2fe8e0c226d97cf5a3393924506d17
 git merge-base --is-ancestor "$base" HEAD
 mkdir "$root/b-source" "$root/b-bin"
 git archive "$base" | tar -x -C "$root/b-source"
 docker run --rm -v "$root/b-source:/src:ro" -v "$root/b-bin:/out" -w /src \
   -e GOTOOLCHAIN=local -e GOFLAGS="-buildvcs=false -mod=readonly" \
   -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=amd64 \
   golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 \
   sh -ec 'go mod download; go mod verify; go build -trimpath -o /out/dot-arm-b-compat ./cmd/dot'
 DOT_ARM_B_COMPAT_BINARY="$root/b-bin/dot-arm-b-compat"
 test -x "$DOT_ARM_B_COMPAT_BINARY"
}
c1_build_b
disable_c1_auth
arm_fixture_b_authority=$DOT_ARM_B_COMPAT_BINARY
start_authority
old_armclient remote status --remote release-admin --format json | jq -e '.status=="OK" and .data.capabilities==["namespace_management","repository_inventory"]'
armclient remote status --remote release-admin --format json | jq -e '.status=="OK" and .data.capabilities==["namespace_management","repository_inventory"]'
c1_expect 2 "$c1files/b-unsupported" armclient admin principal create --remote release-admin --name old-b-must-not-create --format json
jq -e '.status=="UNSUPPORTED" and .authority_outcome==null' "$c1files/b-unsupported"
c1_no_principal old-b-must-not-create
disable_c1_auth
unset arm_fixture_b_authority
printf '{"version":"1","authority_id":"%s","activation_id":"%s","principal_management":true,"ordinary_key_management":false}\n' \
 "$authority_id" "$activation_id" >"$c1files/enabled-config"
sudo install -o root -g root -m 0644 "$c1files/enabled-config" "$root/authority/arm-01c.json"
start_authority

# Use the official immutable release binary as both old client and old
# Authority. No old server runs after any account has been retired.
v100="$c1files/dot-v1.0.0"
curl -fLsS --retry 3 --max-time 90 -o "$v100" https://github.com/yintaitech/dot/releases/download/v1.0.0/dot-linux-amd64
printf '%s  %s\n' 2c3444872c4e82a3191b665035fffd80f6238aef16d35e4a36ed8f21d8006793 "$v100" | sha256sum -c
chmod 0755 "$v100"
v100_armclient(){
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /opt/dot/bin/dot \
   -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" \
   -v "$v100:/opt/dot/bin/dot:ro" "$image" "$@"
}
v100_armclient remote status --remote release-admin --format json |
 jq -e '.status=="OK" and .data.capabilities==["namespace_management","principal_management","repository_inventory"]'
v100_armclient admin principal list --remote release-admin --limit 1 --format json | jq -e '.status=="OK"'
disable_c1_auth
arm_fixture_b_authority=$v100
start_authority
v100_armclient remote status --remote release-admin --format json | jq -e '.status=="OK"'
armclient remote status --remote release-admin --features principal_retirement --format json |
 jq -e '.status=="OK" and (.data.capabilities|index("principal_retirement"))==null'
c1_expect 2 "$c1files/v100-retire-refused" armclient admin principal retire --remote release-admin --principal "$ungranted" --confirm "$ungranted" --format json
jq -e '.status=="UNSUPPORTED" and .reason=="PRINCIPAL_RETIREMENT_NOT_ADVERTISED" and .authority_outcome==null' "$c1files/v100-retire-refused"
c1_expect 2 "$c1files/v100-retired-list-refused" armclient admin principal list-retired --remote release-admin --format json
jq -e '.status=="UNSUPPORTED" and .reason=="PRINCIPAL_RETIREMENT_NOT_ADVERTISED" and .data==null' "$c1files/v100-retired-list-refused"
disable_c1_auth
unset arm_fixture_b_authority
start_authority
echo 'DOT_ARM_RETIREMENT_RELEASE_COMPAT complete v100_on_v101=true v101_on_v100=true legacy_fail_closed=true'

# Verify the catalog contract with the exact released v1.0.1 CLI and
# Authority, before any Principal retirement. Keep the legacy binary out
# of dist and production images. Compare the complete authorized nonempty
# catalog data on both old and new Authority versions.
v101="$c1files/dot-v1.0.1"
curl -fLsS --retry 3 --max-time 90 -o "$v101" https://github.com/yintaitech/dot/releases/download/v1.0.1/dot-linux-amd64
printf '%s  %s\n' d4d1d22500b23ca29cdd9ab071a867076ddc7e00a4dd753d49e4ddc5a07c8162 "$v101" | sha256sum -c
chmod 0755 "$v101"
v101_armclient(){
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /opt/dot/bin/dot \
   -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" \
   -v "$v101:/opt/dot/bin/dot:ro" "$image" "$@"
}
catalog_args=(repository catalog --remote release --name fixture/synthetic --format json)
v101_armclient "${catalog_args[@]}" | jq -ceS 'select(.status=="OK" and (.data.strands|length)>0)|.data' >"$c1files/catalog-v101-on-new"
armclient "${catalog_args[@]}" | jq -ceS 'select(.status=="OK")|.data' >"$c1files/catalog-new-on-new-legacy"
cmp "$c1files/catalog-v101-on-new" "$c1files/catalog-new-on-new-legacy"
v101_armclient remote status --remote release --format json |
 jq -e '.status=="OK" and .data.capabilities==["asset_history","repository_access","repository_catalog"]'
armclient remote status --remote release --features commit_metadata --format json |
 jq -e '.status=="OK" and .data.capabilities==["asset_history","commit_metadata","repository_access","repository_catalog"]'
armclient "${catalog_args[@]}" --features commit_metadata >"$c1files/catalog-new-projection"
jq -e '.status=="OK" and (.data.strands|length)>0 and all(.data.strands[]; (.commitment|test("^[0-9a-f]{64}$")) and (.committed_at|type=="string") and (if .sequence=="0" then (has("message")|not) else (.message|type=="string" and length>0) end) and (has("context")|not))' "$c1files/catalog-new-projection"
jq -cS '.data|.strands |= map(del(.commitment,.committed_at,.message))' "$c1files/catalog-new-projection" >"$c1files/catalog-new-projection-pins"
cmp "$c1files/catalog-v101-on-new" "$c1files/catalog-new-projection-pins"
disable_c1_auth
arm_fixture_b_authority=$v101
start_authority
armclient "${catalog_args[@]}" | jq -ceS 'select(.status=="OK")|.data' >"$c1files/catalog-new-on-v101"
v101_armclient "${catalog_args[@]}" | jq -ceS 'select(.status=="OK")|.data' >"$c1files/catalog-v101-on-v101"
cmp "$c1files/catalog-v101-on-new" "$c1files/catalog-new-on-v101"
cmp "$c1files/catalog-new-on-v101" "$c1files/catalog-v101-on-v101"
c1_expect 5 "$c1files/v101-no-projection" armclient "${catalog_args[@]}" --features commit_metadata
jq -e '.status=="UNKNOWN" and .data==null' "$c1files/v101-no-projection"
c1_expect 5 "$c1files/v101-no-discovery" armclient remote status --remote release --features commit_metadata --format json
jq -e '.status=="UNKNOWN" and .data==null' "$c1files/v101-no-discovery"
disable_c1_auth
unset arm_fixture_b_authority
start_authority
echo 'DOT_CATALOG_METADATA_RELEASE_COMPAT complete old_client_new_authority=true new_client_old_authority=true explicit_projection=true old_feature_fail_closed=true'


docker exec --user 10002:10002 "$authority" sh -ec 'test "$(id -u)" = 10002; test ! -x /usr/bin/sudo; test ! -e /opt/dot/libexec/dot-key-helper'
armclient remote status --remote release-admin --format jsonl | jq -se 'length==3 and .[1].data.capabilities==["namespace_management","principal_management","repository_inventory"]'
armclient remote status --remote release --format json | jq -e '.status=="OK" and .data.capabilities==["asset_history","repository_access","repository_catalog"]'
# A B management client does not recognize the new exact status set.
c1_expect 5 "$c1files/old-management-status" old_armclient remote status --remote release-admin --format json
jq -e '.status=="UNKNOWN" and .data==null' "$c1files/old-management-status"
old_armclient remote status --remote release --format json | jq -e '.status=="OK"'
old_armclient admin namespace list --remote release-admin --format json | jq -e '.status=="OK"'
echo 'DOT_ARM_C1_REAL_B_BINARY_MATRIX complete B_on_B=true C_on_B=true B_on_partial_C=true C_on_partial_C=true'

c1_expect 2 "$c1files/ordinary-denied" armclient admin principal create --remote release --name ordinary-must-not-create --format json
jq -e '.status=="INVALID_INPUT" and .reason=="MANAGEMENT_PROFILE_REQUIRED" and .authority_outcome==null' "$c1files/ordinary-denied"
c1_no_principal ordinary-must-not-create
c1_wire binding
c1_no_principal c1-wire-binding


one=$(armclient admin principal create --remote release-admin --name 'C1 same label' --format json |  jq -er 'select(.status=="OK" and .authority_outcome=="ACCEPTED" and .data.display_label=="C1 same label")|.data.principal_id')
two=$(armclient admin principal create --remote release-admin --name 'C1 same label' --format jsonl |  jq -ser 'select(length==3 and .[1].type=="item" and .[1].authority_outcome=="ACCEPTED" and .[2].type=="complete")|.[1].data.principal_id')
test "$one" != "$two"
test "$(armq "SELECT count(*) FROM dot.principals WHERE display_label='C1 same label' AND principal_id IN ('$one','$two')")" = 2
test "$(armq "SELECT count(*) FROM dot.repository_grants WHERE principal_id IN ('$one','$two')")" = 0

# Independently insert a legacy display label longer than the new limit.
legacy=01000000-0000-4000-8000-000000000056
# Consecutive UUID values make this exact next-row check deterministic.
legacy_empty=01000000-0000-4000-8000-000000000057
armq "INSERT INTO dot.principals VALUES('$legacy',repeat('x',1025)),('$legacy_empty','')"
c1_expect 2 "$c1files/empty-create" armclient admin principal create --remote release-admin --name '' --format json
jq -e '.status=="INVALID_INPUT" and .data==null' "$c1files/empty-create"

cursor=""
: >"$c1files/page-ids"
for i in $(seq 1 20); do
 opts=()
 if [[ -n "$cursor" ]]; then opts=(--after "$cursor"); fi
 armclient admin principal list --remote release-admin --limit 1 "${opts[@]}" --format json >"$c1files/page"
 jq -e '.status=="OK" and .authority_outcome==null and (.data.principals|length)<=1' "$c1files/page"
 jq -er '.data.principals[].principal_id' "$c1files/page" >>"$c1files/page-ids"
 cursor=$(jq -r '.data.next_after' "$c1files/page")
 [[ -n "$cursor" ]] || break
done
test -z "$cursor"
armq 'SELECT principal_id FROM dot.principals ORDER BY principal_id' >"$c1files/sql-ids"
cmp "$c1files/page-ids" "$c1files/sql-ids"
armclient admin principal list --remote release-admin --format json |  jq -e --arg id "$legacy" 'any(.data.principals[]; .principal_id==$id and .display_label_omitted and .display_label_bytes==1025 and .display_label=="")'
armclient admin principal list --remote release-admin --after "$legacy" --limit 1 --format json | \
 jq -e --arg id "$legacy_empty" '.data.principals==[{"principal_id":$id,"display_label":""}]'
armclient admin principal list --remote release-admin --after "$legacy" --limit 1 --format jsonl | \
 jq -se --arg id "$legacy_empty" 'length==3 and .[1].type=="item" and .[1].data=={"principal_id":$id,"display_label":""} and .[2].type=="complete" and .[2].item_count=="1"'

armclient admin principal list --remote release-admin --after ffffffff-ffff-4fff-bfff-ffffffffffff --format jsonl |  jq -se 'length==2 and .[0].type=="begin" and .[1].type=="complete" and .[1].item_count=="0" and .[1].data.next_after==""'

docker exec -i "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE FUNCTION public.c1_principal_null_or_rewrite() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.display_label='c1-suppressed' THEN RETURN NULL; END IF;
 IF NEW.display_label='c1-rewritten' THEN NEW.display_label='c1-unexpected-label'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER c1_principal_bad_insert BEFORE INSERT ON dot.principals
FOR EACH ROW EXECUTE FUNCTION public.c1_principal_null_or_rewrite();
SQL
for defect in c1-suppressed c1-rewritten; do
 c1_expect 6 "$c1files/$defect" armclient admin principal create --remote release-admin --name "$defect" --format json
 jq -e '.status=="INTEGRITY_ERROR" and .authority_outcome=="NOT_ACCEPTED" and .data==null' "$c1files/$defect"
 c1_no_principal "$defect"
done
c1_no_principal c1-unexpected-label
armq 'DROP TRIGGER c1_principal_bad_insert ON dot.principals; DROP FUNCTION public.c1_principal_null_or_rewrite()'

# End-to-end terminal sink failure: one committed row, no CLI success, no retry.
rc=0
docker run --rm --network "$network" --user 10001:10001 --entrypoint /bin/sh \
 -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" "$image" -ec \
 '/opt/dot/bin/dot admin principal create --remote release-admin --name c1-unconfirmed --format json >/dev/full' || rc=$?
test "$rc" = 5
test "$(armq "SELECT count(*) FROM dot.principals WHERE display_label='c1-unconfirmed'")" = 1

# Abandon the real SSH reply at its first result frame; no terminal is
# consumed and the independent SQL oracle, not the caller, proves one row.
c1_wire dropped-ssh-reply
test "$(armq "SELECT count(*) FROM dot.principals WHERE display_label='c1-wire-dropped-ssh-reply'")" = 1

# Opt-in uses the same authenticated ARM connection; legacy status is unchanged.
armclient remote status --remote release-admin --features principal_retirement --format json |
 jq -e '.status=="OK" and (.data.capabilities|index("principal_retirement"))!=null'
armclient remote status --remote release --features principal_retirement --format json |
 jq -e '.status=="OK" and (.data.capabilities|index("principal_retirement"))==null'
# Retirement never deletes identity or silently removes a grant.
retired=$(armclient admin principal create --remote release-admin --name 'C1 retire target' --format json | jq -er '.data.principal_id')
ssh-keygen -q -t ed25519 -N '' -f "$c1files/retire-old-key"
sudo install -o 10001 -g 10001 -m 0600 "$c1files/retire-old-key" "$root/fs/retire-old-key"
sudo install -o root -g root -m 0644 "$c1files/retire-old-key.pub" "$root/authority/retire-old-key.pub"
jq --arg p "$retired" '.principal_id=$p|.user="dot"|.identity_file="/client-fs/retire-old-key"' "$root/manager-profile" >"$c1files/retire-old-profile"
sudo install -o root -g 10001 -m 0640 "$c1files/retire-old-profile" "$root/client/profiles/retire-old.json"
dot_auth admin principal key add --principal "$retired" --key-file /etc/dot/retire-old-key.pub --format json | jq -e '.status=="OK"'
armclient remote status --remote retire-old --format json | jq -e --arg id "$retired" '.status=="OK" and .data.principal_id==$id'
c1_expect 2 "$c1files/mismatched-retire" armclient admin principal retire --remote release-admin --principal "$retired" --confirm "$one" --format json
c1_expect 3 "$c1files/actor-retire" armclient admin principal retire --remote release-admin --principal "$principal" --confirm "$principal" --format json
# This is a distinct Principal with a management SSH enrollment; it must
# not be retired through the web-style management lane.
c1_expect 3 "$c1files/manager-retire" armclient admin principal retire --remote release-admin --principal "$ungranted" --confirm "$ungranted" --format json
armclient remote status --remote noaccess-admin --format json | jq -e '.status=="OK" and .data.lane=="management"'
c1_expect 2 "$c1files/ordinary-retire" armclient admin principal retire --remote release --principal "$retired" --confirm "$retired" --format json
test "$(armq "SELECT count(*) FROM dot.principals WHERE principal_id='$retired' AND retired_at IS NULL")" = 1
# Keep a real ordinary SSH operation authenticated but not yet admitted.
# It must receive no successful result for a new action after retirement.
python3 packaging/authority/arm-c1-drop.py "$network" "$image" "$root" "$retired" "$authority_id" "$activation_id" retire-session
for attempt in 1 2; do
 armclient admin principal retire --remote release-admin --principal "$retired" --confirm "$retired" --format json |
   jq -e --arg id "$retired" '.status=="OK" and .authority_outcome=="ACCEPTED" and .data.principal_id==$id'
done
test "$(armq "SELECT count(*) FROM dot.principals WHERE principal_id='$retired' AND retired_at IS NOT NULL AND retired_by='$principal' AND display_label='C1 retire target'")" = 1
armclient admin principal list --remote release-admin --format json |
 jq -e --arg id "$retired" 'all(.data.principals[]; .principal_id!=$id)'
armclient admin principal list-retired --remote release-admin --format json |
 jq -e --arg id "$retired" --arg by "$principal" '.status=="OK" and (.data.principals|length)==1 and any(.data.principals[]; .principal_id==$id and .display_label=="C1 retire target" and .retired_by==$by and (.retired_at|endswith("Z")))'
# The old public key is still enrolled; the current Dot Authority must
# reject it at admission rather than treating it as a new identity.
sudo grep -F "$(awk '{print $2}' "$c1files/retire-old-key.pub")" "$root/authority/authorized_keys" >/dev/null
c1_expect 5 "$c1files/retired-old-key" armclient remote status --remote retire-old --format json
jq -e '.status=="UNKNOWN" and .data==null' "$c1files/retired-old-key"
echo 'DOT_ARM_PRINCIPAL_RETIRE complete real_ssh=true exact_uuid=true retained_identity=true idempotent=true separate_retired_page=true old_ordinary_denied=true other_manager_preserved=true'


# Credential writers and retirement execute concurrently on disposable
# identities. Assert the durable result independently of shell exit order.
for lane in ordinary management; do
 subject=$(armclient admin principal create --remote release-admin --name "retirement race $lane" --format json | jq -er '.data.principal_id')
 ssh-keygen -q -t ed25519 -N '' -f "$c1files/race-$lane"
 sudo install -o root -g root -m 0644 "$c1files/race-$lane.pub" "$root/authority/race-$lane.pub"
 key_blob=$(awk '{print $2}' "$c1files/race-$lane.pub")
 if [[ "$lane" == ordinary ]]; then
   (dot_auth admin principal key add --principal "$subject" --key-file "/etc/dot/race-$lane.pub" --format json >"$c1files/add-$lane" || :) &
 else
   (dot_auth admin authority grant --principal "$subject" --key-file "/etc/dot/race-$lane.pub" --format json >"$c1files/add-$lane" || :) &
 fi
 writer=$!
 armclient admin principal retire --remote release-admin --principal "$subject" --confirm "$subject" --format json >"$c1files/retire-$lane" || :
 wait "$writer"
 if [[ "$lane" == management ]] && sudo grep -F "$key_blob" "$root/authority/management_authorized_keys" >/dev/null; then
   jq -e '.status=="OK"' "$c1files/add-$lane"
   test "$(armq "SELECT retired_at IS NULL FROM dot.principals WHERE principal_id='$subject'")" = t
   dot_auth admin authority revoke --principal "$subject" --format json | jq -e '.status=="OK"'
 fi
 armclient admin principal retire --remote release-admin --principal "$subject" --confirm "$subject" --format json | jq -e '.status=="OK" and .authority_outcome=="ACCEPTED"'
 test "$(armq "SELECT retired_at IS NOT NULL FROM dot.principals WHERE principal_id='$subject'")" = t
 if [[ "$lane" == management ]]; then
   c1_expect 3 "$c1files/final-$lane" dot_auth admin authority grant --principal "$subject" --key-file "/etc/dot/race-$lane.pub" --format json
   if sudo grep -F "$key_blob" "$root/authority/management_authorized_keys" >/dev/null; then exit 1; fi
 else
   c1_expect 3 "$c1files/final-$lane" dot_auth admin principal key add --principal "$subject" --key-file "/etc/dot/race-$lane.pub" --format json
   sudo install -o 10001 -g 10001 -m 0600 "$c1files/race-$lane" "$root/fs/race-$lane"
   jq --arg p "$subject" '.principal_id=$p|.user="dot"|.identity_file="/client-fs/race-ordinary"' "$root/manager-profile" >"$c1files/race-ordinary-profile"
   sudo install -o root -g 10001 -m 0640 "$c1files/race-ordinary-profile" "$root/client/profiles/race-ordinary.json"
   c1_expect 5 "$c1files/race-ordinary-refused" armclient remote status --remote race-ordinary --format json
   jq -e '.status=="UNKNOWN" and .data==null' "$c1files/race-ordinary-refused"
 fi
done
echo 'DOT_ARM_RETIREMENT_CREDENTIAL_ORDER complete ordinary_key_no_access=true no_management_reenrollment=true authenticated_session_denied=true'

# Operator deactivation is a stop/verify/restart, not a live toggle.
disable_c1_auth
sudo rm "$root/authority/arm-01c.json"
start_authority
c1_expect 2 "$c1files/disabled-after" armclient admin principal list --remote release-admin --format json
jq -e '.status=="UNSUPPORTED" and .data==null' "$c1files/disabled-after"
armclient admin namespace list --remote release-admin --format json | jq -e '.status=="OK"'
test "$(armq "SELECT count(*) FROM dot.principals WHERE principal_id IN ('$one','$two')")" = 2

# A malformed protected opt-in fails closed for C while existing B stays usable.
disable_c1_auth
printf '%s\n' '{"version":"1","principal_management":true,"principal_management":false}' >"$c1files/malformed-config"
sudo install -o root -g root -m 0644 "$c1files/malformed-config" "$root/authority/arm-01c.json"
start_authority
armclient remote status --remote release-admin --format json | jq -e '.status=="OK" and .data.capabilities==["namespace_management","repository_inventory"]'
c1_wire malformed
c1_no_principal c1-wire-malformed
armclient admin namespace list --remote release-admin --format json | jq -e '.status=="OK"'
echo 'DOT_ARM_C1_REAL_NONROOT_PRINCIPAL complete sudo_absent=true default_off=true verified_paging=true historical_empty_label=true direct_wire_denials=true exact_insert=true zero_grants=true suppressed_rewritten_rolled_back=true lost_sink_not_success=true dropped_ssh_reply=true stopped_disable=true'
