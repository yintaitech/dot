# Sourced only from the isolated, exact-image Authority smoke.
arm_e64_restore() (
  set -euo pipefail
  test "${DOT_E6_DURABILITY_RECOVERY:-0}" = 1
  test "$(docker network inspect -f '{{.Internal}}' "$network")" = true
  tmp="$root/arm-e64-restore"
  mkdir -m 0700 "$tmp"
  restored=dot_arm_e64_stale
  source_activation="$activation_id"
  restored_activation=22222222-2222-4222-8222-222222222264
  fp=$(ssh-keygen -lf "$root/manager.pub" | cut -d ' ' -f2)
  old=$(dot_auth admin authority list --format json |
    jq -er --arg fp "$fp" '.data[]|select(.fingerprint==$fp)|.enrollment_id')
  # Keep the original host fixture separately from the stale backup data.
  # Source is fenced before the restored instance is reachable.
  for f in authority.json management.json bootstrap.json database-binding.json authorized_keys management_authorized_keys; do
    sudo cp -p "$root/authority/$f" "$tmp/$f.original"
  done
  for a in release release-admin noaccess; do sudo cp -p "$root/client/profiles/$a.json" "$tmp/$a.profile"; done
  current_grant=$(armq "SELECT role FROM dot.repository_grants WHERE repository_id='00000000-0000-4000-8000-000000000001' AND principal_id='$principal'")
  test "$current_grant" = 3
  # Positive control: before fencing, this account and key really work.
  ordinary_denied_principal=$(sudo jq -er '.principal_id' "$tmp/noaccess.profile")
  test "$ordinary_denied_principal" != "$principal"
  armclient remote status --remote noaccess --format json |
    jq -e --arg p "$ordinary_denied_principal" '.status=="OK" and .data.lane=="ordinary" and .data.principal_id==$p'
  # Current approval is limited to this exact ordinary key and Principal.
  # Preserve only the corresponding restricted entry, never replay a file
  # containing other credentials merely because one Grant was verified.
  read -r alg key _ < "$root/fs/client.pub"
  test "$alg" = ssh-ed25519
  printf 'restrict,command="/opt/dot/bin/dot serve --principal %s" %s %s\n' "$principal" "$alg" "$key" > "$tmp/ordinary-approved"
  # Require the exact command, algorithm and key blob, ignoring only a
  # trailing OpenSSH comment (not suffixes appended to the key blob).
  test "$(sudo awk -v expected="$(cat "$tmp/ordinary-approved")" '
    index($0, expected) == 1 {
      rest = substr($0, length(expected) + 1)
      if (rest == "" || rest ~ /^[[:blank:]]/) n++
    }
    END { print n+0 }
  ' "$tmp/authorized_keys.original")" = 1
  test "$(sudo wc -l < "$tmp/authorized_keys.original")" -gt 1
  docker exec "$pg" pg_dump -U postgres -d postgres -Fc --schema=dot > "$tmp/stale.dump"
  cp "$root/manager.pub" "$tmp/manager.public"
  dot_auth admin authority revoke --principal "$principal" --fingerprint "$fp" --format json | jq -e '.status=="OK"'
  dot_auth admin authority list --format json |
    jq -e --arg old "$old" 'all(.data[]; .enrollment_id!=$old)'
  # Demonstrate data staleness independently of host-local stale enrollment.
  armq "INSERT INTO dot.namespaces VALUES ('64444444-4444-4444-8444-444444444444','e64-post-backup')" >/dev/null
  docker rm -f "$authority" >/dev/null
  q_recovery() { docker exec "$pg" psql -X -v ON_ERROR_STOP=1 -U postgres -d "$1" -Atc "$2"; }
  q_recovery template1 'ALTER DATABASE postgres ALLOW_CONNECTIONS false'
  q_recovery template1 "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname='postgres'" >/dev/null
  for _ in $(seq 1 50); do
    if [[ $(q_recovery template1 "SELECT count(*) FROM pg_stat_activity WHERE datname='postgres'") == 0 ]]; then break; fi
    sleep .1
  done
  test "$(q_recovery template1 "SELECT count(*) FROM pg_stat_activity WHERE datname='postgres'")" = 0
  test "$(q_recovery template1 "SELECT datallowconn FROM pg_database WHERE datname='postgres'")" = f
  docker exec "$pg" createdb -U postgres --maintenance-db=template1 "$restored"
  docker exec -i "$pg" pg_restore -U postgres --exit-on-error --dbname="$restored" < "$tmp/stale.dump"
  test "$(q_recovery "$restored" "SELECT count(*) FROM dot.namespaces WHERE name='e64-post-backup'")" = 0
  # pg_catalog grants are outside the logical dot schema. Re-establish
  # only the existing read-only identity witness on the synthetic target.
  q_recovery "$restored" 'GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO dot_runtime, dot_bootstrap'

  test "$(q_recovery "$restored" "SELECT role FROM dot.repository_grants WHERE repository_id='00000000-0000-4000-8000-000000000001' AND principal_id='$principal'")" = "$current_grant"
  read -r new_system new_oid < <(docker exec "$pg" psql -X -U postgres -d "$restored" -At -F ' ' -c \
    "SELECT system_identifier, oid FROM pg_control_system(), pg_database WHERE datname=current_database()")
  test -n "$new_system"; test -n "$new_oid"; test "$new_oid" != "$oid"

  # Candidate restore begins with no witness and no active ordinary keys.
  # Deliberately restore the stale management FILE verbatim as a negative
  # control: without the explicit binding the management lane stays closed.
  sudo rm -- "$root/authority/database-binding.json"
  sudo install -o root -g root -m 0644 "$tmp/management_authorized_keys.original" "$root/authority/management_authorized_keys"
  sudo install -o root -g root -m 0644 /dev/null "$root/authority/authorized_keys"
  for f in authority.json management.json bootstrap.json; do
    sudo jq --arg act "$restored_activation" --arg old "$source_activation" --arg db "$restored" \
      'if .activation_id==$old then .activation_id=$act else . end | .database_url |= sub("/postgres\\?";"/"+$db+"?")' \
      "$tmp/$f.original" > "$tmp/$f.restored"
    case "$f" in
      authority.json) group=10001; mode=0640 ;;
      management.json) group=10002; mode=0640 ;;
      bootstrap.json) group=root; mode=0600 ;;
    esac
    sudo install -o root -g "$group" -m "$mode" "$tmp/$f.restored" "$root/authority/$f"
  done
  for a in release release-admin noaccess; do
    sudo jq --arg x "$restored_activation" '.activation_id=$x' "$tmp/$a.profile" > "$tmp/$a.candidate"
    sudo install -o root -g 10001 -m 0640 "$tmp/$a.candidate" "$root/client/profiles/$a.json"
  done
  deny_restore() {
    local rc=0 label=$1; shift
    "$@" > "$tmp/$label" || rc=$?
    test "$rc" = 5
    jq -e '.status=="UNKNOWN" and .data==null' "$tmp/$label"
  }
  start_authority
  deny_restore initial-manager armclient remote status --remote release-admin --format json
  deny_restore initial-ordinary armclient remote status --remote release --format json
  dot_auth admin authority list --format json |
    jq -e --arg old "$old" 'any(.data[]; .enrollment_id==$old)'
  # Root reconciles and removes every stale enrollment, including the last.
  dot_auth admin authority list --format json | jq -r '.data[].principal_id' | sort -u > "$tmp/stale-principals"
  test -s "$tmp/stale-principals"
  while IFS= read -r p; do
    dot_auth admin authority revoke --principal "$p" --format json | jq -e '.status=="OK"'
  done < "$tmp/stale-principals"
  dot_auth admin authority list --format json | jq -e '.data==[]'
  # Explicit current approval of test ordinary identity (already checked
  # against the source and isolated target grant); no stale file reused by
  # default. This part does not claim continuity of stale business content.
  sudo install -o root -g root -m 0644 "$tmp/ordinary-approved" "$root/authority/authorized_keys"
  armclient repository catalog --remote release --name fixture/synthetic --format json |
    jq -e '.status=="OK" and (.data.strands|length)>0'
  # Both ordinary profiles now pin the identical endpoint, host key,
  # Authority and new Activation. The only distinct inputs are identities.
  jq -e --slurpfile positive "$tmp/release.candidate" --arg active "$restored_activation" '
    .activation_id==$active and .principal_id!=$positive[0].principal_id
    and .identity_file!=$positive[0].identity_file
    and (del(.principal_id,.identity_file)==($positive[0]|del(.principal_id,.identity_file)))
  ' "$tmp/noaccess.candidate"
  deny_restore other-ordinary-key armclient remote status --remote noaccess --format json
  deny_restore before-new-enrollment armclient remote status --remote release-admin --format json

  docker rm -f "$authority" >/dev/null
  sudo jq --arg db "$restored" --arg act "$restored_activation" --arg sys "$new_system" --arg oid "$new_oid"     '.database=$db|.activation_id=$act|.system_identifier=$sys|.database_oid=$oid'     "$tmp/database-binding.json.original" > "$tmp/approved.binding"
  sudo install -o root -g root -m 0644 "$tmp/approved.binding" "$root/authority/database-binding.json"
  start_authority
  deny_restore empty-approved-lane armclient remote status --remote release-admin --format json
  fresh=$(dot_auth admin authority grant --principal "$principal" --key-file /etc/dot/manager.pub --format json |
    jq -er '.data[0].enrollment_id')
  test "$fresh" != "$old"
  armclient remote status --remote release-admin --format json |
    jq -e '.status=="OK" and .data.lane=="management" and .data.capabilities==["namespace_management","repository_inventory"]'
  dot_auth admin authority list --format json |
    jq -e --arg old "$old" --arg fresh "$fresh" '(.data|length)==1 and .data[0].enrollment_id==$fresh and all(.data[]; .enrollment_id!=$old)'
  test "$(q_recovery template1 "SELECT datallowconn FROM pg_database WHERE datname='postgres'")" = f
  sudo cmp "$tmp/ordinary-approved" "$root/authority/authorized_keys"

  # Tear down the candidate before resuming the independent smoke suite.
  # This final reset is test-fixture housekeeping, not a restore procedure.
  docker rm -f "$authority" >/dev/null
  docker exec "$pg" dropdb -U postgres --maintenance-db=template1 "$restored"
  q_recovery template1 'ALTER DATABASE postgres ALLOW_CONNECTIONS true'
  armq "DELETE FROM dot.namespaces WHERE name='e64-post-backup'" >/dev/null
  for f in authority.json management.json bootstrap.json database-binding.json authorized_keys management_authorized_keys; do
    sudo cp -p "$tmp/$f.original" "$root/authority/$f"
  done
  for a in release release-admin noaccess; do sudo cp -p "$tmp/$a.profile" "$root/client/profiles/$a.json"; done
  start_authority
  armclient remote status --remote release-admin --format json | jq -e '.status=="OK"'
  echo 'DOT_ARM_E64_A11 logical_stale_restore=true source_fenced=true old_enrollment_disabled=true last_revoked=true fresh_enrollment=true ordinary_independent=true only_verified_key_restored=true other_ordinary_denied=true same_activation_control=true'
)
arm_e64_restore
