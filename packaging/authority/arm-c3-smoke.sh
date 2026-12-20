# Sourced after C1/C2 in the disposable Linux Authority artifact regression.
c3_fixture() (
 set -euo pipefail
 c3="$root/arm-c3"
 review_image="dot-arm-c3-fault-fixture:${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
 keys_image="dot-arm-c3-fixture:${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
 trap 'docker image rm "$keys_image" "$review_image" >/dev/null 2>&1 || true' EXIT
 mkdir -p "$c3/build" "$c3/audit"
 capture > "$c3/rows.before"
 sudo sha256sum "$root/authority/management_authorized_keys" > "$c3/management.before"
 sudo chown root:root "$c3/audit"
 sudo chmod 0700 "$c3/audit"
 sudo install -o root -g root -m 0600 /dev/null "$c3/audit/arm-key-audit.jsonl"
 docker run --rm -v "$PWD:/src:ro" -v "$c3/build:/out" -w /src \
   -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=amd64 \
   golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 \
   sh -ec 'go mod download; go mod verify; go build -trimpath -ldflags="-s -w" -o /out/dot-key-helper ./cmd/dot-key-helper'
 install -m 0755 packaging/authority/key-entrypoint.sh "$c3/build/key-entrypoint.sh"
 digest=$(sha256sum "$c3/build/dot-key-helper" | cut -d " " -f1)
 docker build -f packaging/authority/Dockerfile.keys --build-arg "AUTHORITY_IMAGE=$image" -t "$keys_image" "$c3/build"

 c3_config(){
  printf '{"version":"1","authority_id":"%s","activation_id":"%s","principal_management":%s,"ordinary_key_management":true,"helper_sha256":"%s"}\n' "$authority_id" "$activation_id" "$1" "${2:-$digest}" >"$c3/arm-01c.json"
  sudo install -o root -g root -m 0644 "$c3/arm-01c.json" "$root/authority/arm-01c.json"
 }
 restart_c3(){
  docker rm -f "$authority" >/dev/null 2>&1 || true
  docker run -d --init --name "$authority" --network "$network" --network-alias authority \
    -v "$root/authority:/etc/dot" -v "$c3/audit:/var/log/dot" "$@" "$keys_image" >/dev/null
  for _ in $(seq 1 25); do
   if docker logs "$authority" 2>&1 | grep -q 'Server listening on'; then return 0; fi
   test "$(docker inspect -f '{{.State.Running}}' "$authority")" = true
   sleep 1
  done
  return 1
 }
 key_cli(){ armclient admin principal key "$@"; }
 expect_key(){ local rc=0 expected=$1 output=$2; shift 2; key_cli "$@" >"$output" || rc=$?; if test "$rc" != "$expected"; then cat "$output"; return 1; fi; }
 gen_c3_key(){
  ssh-keygen -q -t ed25519 -N '' -f "$c3/$1"
  sudo install -o 10001 -g 10001 -m 0600 "$c3/$1" "$root/fs/$1"
  sudo install -o root -g root -m 0644 "$c3/$1.pub" "$root/fs/$1.pub"
 }
 gen_c3_key c3-key
 gen_c3_key c3-fault-key
 key_fingerprint=$(ssh-keygen -lf "$c3/c3-key.pub" | cut -d ' ' -f2)
 fault_fingerprint=$(ssh-keygen -lf "$c3/c3-fault-key.pub" | cut -d ' ' -f2)
 missing_target=eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee
 # The smoke setup already registered this original actor and other principals.
 foreign_target=$(armq "SELECT principal_id FROM dot.principals WHERE principal_id<>'$principal' ORDER BY principal_id LIMIT 1")
 test -n "$foreign_target"
 docker rm -f "$authority" >/dev/null 2>&1 || true
 c3_config false
 restart_c3
 armclient remote status --remote release-admin --format json | jq -e '.data.capabilities==["namespace_management","ordinary_key_management","repository_inventory"]'
 armclient remote status --remote release --format json | jq -e '.data.capabilities==["asset_history","repository_access","repository_catalog"]'
 c1_expect 2 "$c3/principal-disabled" armclient admin principal create --name must-not-create --remote release-admin --format json
 jq -e '.status=="UNSUPPORTED"' "$c3/principal-disabled"
 expect_key 2 "$c3/ordinary" list --principal "$principal" --remote release --format json
 jq -e '.status=="INVALID_INPUT"' "$c3/ordinary"
 expect_key 3 "$c3/nonexistent" list --principal "$missing_target" --remote release-admin --format json
 jq -e '.status=="DENIED_OR_UNAVAILABLE"' "$c3/nonexistent"
 expect_key 2 "$c3/private" add --principal "$principal" --key-file /client-fs/c3-key --remote release-admin --format json
 jq -e '.status=="INVALID_INPUT"' "$c3/private"
 # Misconfigured audit files must not be used through links. The approved
 # bind directory and management lane stay available, but no key mutation
 # or audit bytes may be published through either alternate directory entry.
 audit_file="$c3/audit/arm-key-audit.jsonl"
 audit_original="$c3/audit/audit-link-control"
 sudo mv "$audit_file" "$audit_original"
 for kind in symlink hardlink; do
  if [[ "$kind" == symlink ]]; then
   sudo ln -s audit-link-control "$audit_file"
  else
   sudo ln "$audit_original" "$audit_file"
  fi
  sudo sha256sum "$root/authority/authorized_keys" "$root/authority/management_authorized_keys" >"$c3/$kind.keys"
  expect_key 3 "$c3/$kind.denied" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
  jq -e '.status=="DENIED_OR_UNAVAILABLE" and .authority_outcome=="NOT_ACCEPTED" and .data==null' "$c3/$kind.denied"
  sudo sha256sum --check --status "$c3/$kind.keys"
  sudo test ! -s "$audit_original"
  sudo test ! -e "$c3/audit/.arm-key-audit-inflight"
  sudo rm "$audit_file"
 done
 sudo mv "$audit_original" "$audit_file"
 echo 'DOT_ARM_E6_AUDIT_LINKS complete symlink_denied=true hardlink_denied=true exact_keys=true audit_unchanged=true'
 expect_key 0 "$c3/before" list --principal "$principal" --remote release-admin --format json
 jq -e --arg fp "$key_fingerprint" 'all(.data[]; .fingerprint!=$fp)' "$c3/before"
 sudo sha256sum "$root/authority/authorized_keys" >"$c3/ordinary.before"
 expect_key 0 "$c3/add" add --principal "$principal" --key-file /client-fs/c3-key.pub --remote release-admin --format json
 jq -e --arg p "$principal" --arg fp "$key_fingerprint" '.status=="OK" and .authority_outcome=="ACCEPTED" and .data==[{principal_id:$p,fingerprint:$fp,algorithm:"ssh-ed25519"}]' "$c3/add"
 sudo sha256sum "$root/authority/authorized_keys" >"$c3/ordinary.added"
 expect_key 0 "$c3/add-again" add --principal "$principal" --key-file /client-fs/c3-key.pub --remote release-admin --format json
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.added" -
 expect_key 4 "$c3/conflict" revoke --principal "$foreign_target" --fingerprint "$key_fingerprint" --remote release-admin --format json
 jq -e '.status=="CONFLICT" and .authority_outcome=="NOT_ACCEPTED"' "$c3/conflict"
 sudo install -o root -g root -m 0644 "$root/manager.pub" "$root/fs/manager.pub"
 expect_key 4 "$c3/management-conflict" add --principal "$principal" --key-file /client-fs/manager.pub --remote release-admin --format json
 jq -e '.status=="CONFLICT"' "$c3/management-conflict"
 expect_key 0 "$c3/list" list --principal "$principal" --remote release-admin --format jsonl
 jq -se --arg fp "$key_fingerprint" '.[-1].type=="complete" and any(.[]; .type=="item" and .data.fingerprint==$fp)' "$c3/list"
 # Verify actual new ordinary SSH admission, not just selected key-file text.
 sudo jq '.identity_file="/client-fs/c3-key"' "$root/client/profiles/release.json" > "$c3/c3-ordinary-profile"
 sudo install -o root -g 10001 -m 0640 "$c3/c3-ordinary-profile" "$root/client/profiles/c3-ordinary.json"
 armclient remote status --remote c3-ordinary --format json | jq -e '.status=="OK" and .data.lane=="ordinary"'
 expect_key 0 "$c3/revoke" revoke --principal "$principal" --fingerprint "$key_fingerprint" --remote release-admin --format json
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 c1_expect 5 "$c3/revoked-ssh" armclient remote status --remote c3-ordinary --format json
 expect_key 0 "$c3/revoke-again" revoke --principal "$principal" --fingerprint "$key_fingerprint" --remote release-admin --format json
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 echo 'DOT_ARM_C3_ORDINARY_KEY complete selected_state=true remote_login=true collision=true idempotent=true'

 # A local response sink failure is never success. Independently reconcile
 # the exact accepted change before revoking through a new operation.
 rc=0
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /bin/sh \
   -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" "$image" -ec \
   'exec /opt/dot/bin/dot admin principal key add --principal "$1" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json >/dev/full' sh "$principal" || rc=$?
 test "$rc" = 5
 expect_key 0 "$c3/reconcile" list --principal "$principal" --remote release-admin --format json
 jq -e --arg fp "$fault_fingerprint" 'any(.data[]; .fingerprint==$fp)' "$c3/reconcile"
 expect_key 0 "$c3/revoke-fault" revoke --principal "$principal" --fingerprint "$fault_fingerprint" --remote release-admin --format json
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -

 # Only the root helper uses the local bootstrap login. A broad membership on
 # that login must deny key mutation while management inventory remains usable.
 armq 'GRANT pg_write_all_data TO dot_host_bootstrap_login' >/dev/null
 expect_key 3 "$c3/bad-bootstrap-role" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
 armclient admin namespace list --remote release-admin --format json | jq -e '.status=="OK"'
 armq 'REVOKE pg_write_all_data FROM dot_host_bootstrap_login' >/dev/null
 # Wrong canonical DB selection, then a separately mounted audit file, both
 # fail closed without changing keys or stopping the original B lane.
 docker rm -f "$authority" >/dev/null
 sudo jq '.database_url |= sub("/postgres\\?"; "/wrong_bootstrap_db?")' "$root/authority/bootstrap.json" >"$c3/mismatch-bootstrap"
 sudo install -o root -g root -m 0600 "$c3/mismatch-bootstrap" "$root/authority/bootstrap.json"
 restart_c3
 expect_key 3 "$c3/wrong-bootstrap-endpoint" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
 armclient admin namespace list --remote release-admin --format json | jq -e '.status=="OK"'
 docker rm -f "$authority" >/dev/null
 sudo install -o root -g root -m 0600 "$root/bootstrap" "$root/authority/bootstrap.json"
 sudo install -o root -g root -m 0600 /dev/null "$c3/nested-audit"
 restart_c3 -v "$c3/nested-audit:/var/log/dot/arm-key-audit.jsonl"
 expect_key 2 "$c3/nested-audit-refused" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
 jq -e '.status=="UNSUPPORTED"' "$c3/nested-audit-refused"
 armclient remote status --remote release-admin --format json | jq -e '(.data.capabilities|index("ordinary_key_management"))==null'
 sudo test ! -s "$c3/nested-audit"
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 echo "DOT_ARM_C3_AUTH_RECHECK bootstrap_role_closure=true exact_bootstrap_endpoint=true nested_audit_mount_denied=true lost_sink_reconciled=true"
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 # Audit is durable and never logs private data, public blob, enrollment,
 # command arguments, or bootstrap DSN. A bad tail fails closed across restart.
 sudo cp "$c3/audit/arm-key-audit.jsonl" "$c3/complete-pairs"
 sudo jq -se '. as $log | length>=10 and length%2==0 and all(range(0;length;2); . as $i | $log[$i].disposition=="ADMITTED" and $log[$i+1].disposition=="OK" and $log[$i].attempt_id==$log[$i+1].attempt_id)' "$c3/complete-pairs"
 docker rm -f "$authority" >/dev/null
 # A complete-looking paired log is not enough when the custody fence stays.
 sudo install -o root -g root -m 0600 /dev/null "$c3/audit/.arm-key-audit-inflight"
 restart_c3
 expect_key 3 "$c3/uncertain-terminal-fenced" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 docker rm -f "$authority" >/dev/null
 sudo mv "$c3/audit/.arm-key-audit-inflight" "$c3/archived-fence"
 sudo sh -c 'printf "{bad tail" >> "$1"' sh "$c3/audit/arm-key-audit.jsonl"
 restart_c3
 expect_key 3 "$c3/fenced" add --principal "$principal" --key-file /client-fs/c3-fault-key.pub --remote release-admin --format json
 sudo sha256sum "$root/authority/authorized_keys" | cmp "$c3/ordinary.before" -
 dot_auth admin principal key revoke --principal "$principal" --fingerprint "$key_fingerprint" --format json | jq -e '.status=="OK"'
 docker rm -f "$authority" >/dev/null
 sudo install -o root -g root -m 0600 /dev/null "$c3/audit/arm-key-audit.jsonl"
 c3_config true
 restart_c3
 armclient remote status --remote release-admin --format json | jq -e '.data.capabilities==["namespace_management","ordinary_key_management","principal_management","repository_inventory"]'
 armclient admin principal list --limit 1 --remote release-admin --format json | jq -e '.status=="OK"'
 expect_key 0 "$c3/post" list --principal "$principal" --remote release-admin --format json
 capture > "$c3/rows.after"
 cmp "$c3/rows.before" "$c3/rows.after"
 sudo sha256sum "$root/authority/management_authorized_keys" | cmp "$c3/management.before" -
 source packaging/authority/arm-c3-review-smoke.sh
 # Close the review-only fault image. Exercise normal commands with the
 # uninstrumented packaged C3 Helper, over the real management SSH lane.
 keys_image="$prod_image"
 c3_config true
 restart_c3
 source packaging/authority/arm-retirement-c3-smoke.sh
 # Export only the uninstrumented image that just passed the actual C3 and
 # retirement tests. The summary includes the helper digest for deployment.
 if [[ -n ${DOT_ARM_KEYS_ARTIFACT_DIR:-} ]]; then
  [[ "$DOT_ARM_KEYS_ARTIFACT_DIR" == /* && -d "$DOT_ARM_KEYS_ARTIFACT_DIR" ]]
  test "$keys_image" = "$prod_image"
  printf '%s\n' "$digest" > "$DOT_ARM_KEYS_ARTIFACT_DIR/helper.sha256"
  docker save "$keys_image" -o "$DOT_ARM_KEYS_ARTIFACT_DIR/image.tar"
  (cd "$DOT_ARM_KEYS_ARTIFACT_DIR"; sha256sum image.tar > image.tar.sha256)
  printf '%s\n' "$keys_image" > "$DOT_ARM_KEYS_ARTIFACT_DIR/local-image.txt"
 fi
 docker rm -f "$authority" >/dev/null
 sudo rm "$root/authority/arm-01c.json"
 start_authority
 echo 'DOT_ARM_C3_REAL_KEY_HELPER complete independent_gates=true real_pg_tls_ssh=true protected_key_files=true tail_fenced_after_restart=true complete_pair_fence=true lost_sink_reconciled=true bootstrap_role_closure=true offline_emergency_revoke=true db_rows_unchanged=true'
)
c3_fixture
