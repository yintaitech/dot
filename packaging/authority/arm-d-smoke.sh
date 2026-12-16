# Sourced only by the explicit ARM-D acceptance run. Real disposable PG17,
# TLS, OpenSSH and ext4 from smoke.sh; never changes a production host.
arm_d_acceptance() (
 set -euo pipefail
 d="$root/arm-d"
 tag="dot-arm-d-measure:${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
 keys_tag="dot-arm-d-keys:${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
 measure_client="$network-arm-d-client"
 trap 'docker rm -f "$measure_client" >/dev/null 2>&1 || true; docker image rm "$keys_tag" "$tag" >/dev/null 2>&1 || true' EXIT
 mkdir -p "$d/bin" "$d/client-metrics" "$d/authority-metrics" "$d/key-image" "$d/audit"
 sudo chmod 1777 "$d/client-metrics" "$d/authority-metrics"
 sudo chown root:root "$d/audit"; sudo chmod 0700 "$d/audit"
 sudo install -o root -g root -m 0600 /dev/null "$d/audit/arm-key-audit.jsonl"
 docker run --rm -v "$PWD:/src:ro" -v "$d/bin:/out" -w /src \
  -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=amd64 \
  golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 \
  sh -ec 'go mod download; go mod verify; go build -trimpath -tags e4measure -o /out/dot ./cmd/dot; go build -trimpath -tags e4measure -o /out/dot-key-helper ./cmd/dot-key-helper'
 install -m 0755 "$d/bin/dot-key-helper" "$d/key-image/dot-key-helper"
 install -m 0755 packaging/authority/key-entrypoint.sh "$d/key-image/key-entrypoint.sh"
 cat >"$d/bin/Dockerfile" <<'DOCKER'
ARG ARM_BASE=dot-authority:ci
FROM ${ARM_BASE}
COPY --chmod=0755 dot /opt/dot/bin/dot
DOCKER
 printf '*\n!Dockerfile\n!dot\n' >"$d/bin/.dockerignore"
 docker build --build-arg "ARM_BASE=$image" -t "$tag" "$d/bin"
 docker build --build-arg "AUTHORITY_IMAGE=$tag" -f packaging/authority/Dockerfile.keys -t "$keys_tag" "$d/key-image"

 # PostgreSQL's own extension provides per-statement observations independent
 # of the CLI or protocol metrics. No product DB role privileges are changed.
 armq "ALTER SYSTEM SET shared_preload_libraries='pg_stat_statements'" >/dev/null
 docker restart --time 30 "$pg" >/dev/null
 ready
 armq 'CREATE EXTENSION pg_stat_statements' >/dev/null
 armq "SELECT pg_stat_statements_reset()" >/dev/null

 docker run -d --init --name "$measure_client" --network "$network" --entrypoint /bin/sh \
  -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" -v "$d/client-metrics:/var/lib/dot/e4-metrics" \
  "$tag" -c 'while :; do sleep 60; done' >/dev/null
 start_measured(){
  local variant="$1"; shift
  docker rm -f "$authority" >/dev/null 2>&1 || true
  docker run -d --init --name "$authority" --network "$network" --network-alias authority \
   -v "$root/authority:/etc/dot" -v "$d/authority-metrics:/var/lib/dot/e4-metrics" \
   "$@" "$variant" >/dev/null
  for _ in $(seq 1 30); do
   if docker logs "$authority" 2>&1 | grep -q 'Server listening on'; then return 0; fi
   test "$(docker inspect -f '{{.State.Running}}' "$authority")" = true
   sleep 1
  done
  return 1
 }
 arm_d_config(){
  local keys=$1
  if [[ $keys == true ]]; then
   dig=$(sha256sum "$d/key-image/dot-key-helper" | cut -d ' ' -f1)
   jq -n --arg a "$authority_id" --arg b "$activation_id" --arg dig "$dig" '{version:"1",authority_id:$a,activation_id:$b,principal_management:true,ordinary_key_management:true,helper_sha256:$dig}' >"$d/features"
  else
   jq -n --arg a "$authority_id" --arg b "$activation_id" '{version:"1",authority_id:$a,activation_id:$b,principal_management:true,ordinary_key_management:false}' >"$d/features"
  fi
  sudo install -o root -g root -m 0644 "$d/features" "$root/authority/arm-01c.json"
 }
 measured() { docker exec -u 10001:10001 "$measure_client" /opt/dot/bin/dot "$@"; }

 docker rm -f "$authority" >/dev/null
 arm_d_config false
 start_measured "$tag"
 echo "DOT_ARM_D_ENV pg=$(armq 'SHOW server_version') pg_stats=$(armq 'SHOW pg_stat_statements.track') filesystem=$(findmnt -T "$d" -no FSTYPE) cpu=$(nproc) arch=$(uname -m) trials_per_size=20"
 sudo python3 packaging/authority/arm-d-measure.py "$d" "$pg" "$measure_client" "$authority" "$principal"
 # Other focused ARM-D checks are kept out of the measured inventory samples.
 source packaging/authority/arm-d-followup.sh

 docker rm -f "$authority" >/dev/null
 sudo rm "$root/authority/arm-01c.json"
 start_authority
 echo 'DOT_ARM_D_ACCEPTANCE complete disposable_pg17_tls_ssh=true production_untouched=true'
)
arm_d_acceptance
