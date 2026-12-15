#!/bin/bash
# Only on the original isolated ext4 TEST host. No host ports or production access.
set -euo pipefail
[[ $# = 3 && ( "$1" = 1000 || "$1" = 10000 ) || $# = 5 && "$1" = 120000 ]] || { echo 'usage: run-isolated.sh 1000|10000 commit tree OR 120000 commit tree formal-plan.json plan-sha256' >&2; exit 2; }
n=$1;commit=$2;tree=$3
formal=0;local_minutes=150;remote_minutes=180
if [ "$n" = 120000 ];then
  formal=1;plan=$(realpath "$4");plan_hash=$5
  [[ "$plan_hash" =~ ^[0-9a-f]{64}$ ]] && test "$(sha256sum "$plan"|cut -d' ' -f1)" = "$plan_hash"
  read -r local_minutes remote_minutes < <(python3 - "$plan" "$commit" "$tree" <<'PYPLAN'
import json,sys
p=json.load(open(sys.argv[1]))
assert p["commit"]==sys.argv[2] and p["tree"]==sys.argv[3] and p["members"]==120000 and p["metadata"]==200000
assert p["calibration_1k"] and p["calibration_10k"] and 0<p["local_minutes"]<=180 and 0<p["remote_minutes"]<=720
assert p["phase_max_seconds"] and p["max_client_rss_kib"]>0 and p["max_authority_rss_kib"]>0 and p["max_owned_inode_count"]>0 and p["max_owned_bytes"]>0
print(p["local_minutes"],p["remote_minutes"])
PYPLAN
)
  test -n "$local_minutes" && test -n "$remote_minutes"
fi
[[ $commit =~ ^[0-9a-f]{40}$ && $tree =~ ^[0-9a-f]{40}$ ]] || exit 2
test "$(uname -s)" = Linux;test "$(uname -m)" = x86_64
src=$(cd "$(dirname "$0")/../.." && pwd -P)
test "$(cat "$src/.scale-source-provenance")" = "$commit $tree"
root=$(mktemp -d "$HOME/dot-scale-$n.XXXXXX")
test "$(findmnt -T "$root" -no FSTYPE)" = ext4
label=$(basename "$root"|tr '[:upper:]' '[:lower:]')
name="$label-pg"; image="$label-ssh:fixture"; cache="$label-go"
mkdir -m 700 "$root/build" "$root/evidence" "$root/local"
cleanup(){
 rc=$?;trap - EXIT;set +e
 if docker inspect "$name" >/dev/null 2>&1;then
   docker inspect --format '{{json .State}}' "$name" >"$root/evidence/container-state.json"
   docker logs "$name" >"$root/evidence/postgres.log" 2>&1
   docker cp "$name:/fixture/scale-repo" "$root/evidence/" 2>/dev/null || true
   docker cp "$name:/fixture/sshd.log" "$root/evidence/" 2>/dev/null || true
   docker rm -fv "$name" >/dev/null 2>&1
 fi
 for mode in metadata physical fresh reserved registered;do docker rm -fv "$label-local-$mode" >/dev/null 2>&1 || true;done
 docker volume rm "$cache" >/dev/null 2>&1 || true
 docker image rm "$image" >/dev/null 2>&1 || true
 printf 'SCALE_ISOLATED_END n=%s status=%s evidence=%s\n' "$n" "$rc" "$root/evidence"
 exit "$rc"
}
trap cleanup EXIT
printf 'SCALE_ISOLATED_START n=%s commit=%s tree=%s root=%s\n' "$n" "$commit" "$tree" "$root"
{ date -u;uname -a;nproc;free -m;df -h "$root";df -i "$root";findmnt -T "$root" -no FSTYPE,OPTIONS;docker version --format '{{.Server.Version}}'; } >"$root/evidence/environment.txt"
if [ "$formal" = 1 ];then cp "$plan" "$root/evidence/formal-plan.json";fi
go_image=golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52
docker volume create "$cache" >/dev/null
docker run --rm --cpus=4 --memory=8g -v "$src:/src:ro" -v "$cache:/go/pkg/mod" -w /src -e GOTOOLCHAIN=local "$go_image" sh -ec 'cp -a /src/. /tmp/source;cd /tmp/source;go mod tidy;cmp /src/go.mod go.mod;cmp /src/go.sum go.sum;go mod verify'
docker run --rm --network none --cpus=4 --memory=8g -v "$src:/src:ro" -v "$cache:/go/pkg/mod:ro" -v "$root/build:/fixture" -w /src -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e GOPROXY=off -e GOSUMDB=off "$go_image" sh -ec 'CGO_ENABLED=0 go build -tags e4measure -o /fixture/dot ./cmd/dot; CGO_ENABLED=0 go test -c -o /fixture/ssh.test ./internal/sshtransport; CGO_ENABLED=0 go test -c -o /fixture/store.test ./internal/store; CGO_ENABLED=0 go test -c -o /fixture/workspace.test ./internal/workspace; CGO_ENABLED=0 go test -c -o /fixture/registrydb.test ./internal/registrydb'
sha256sum "$root/build/"* >>"$root/evidence/environment.txt"
# Each short calibration is a real ext4 fixture on a separate namespace. No
# synthetic publication is classified as a remote checkout.
modes=(physical fresh reserved registered);publication_n=$n
if [ "$formal" = 1 ];then
  # The actual 120k remote checkout covers physical registration and files.
  # Independent metadata quota and 100k publication contention still run.
  modes=(metadata fresh reserved);publication_n=100000
fi
for mode in "${modes[@]}";do
  echo "SCALE_LOCAL_START n=$n mode=$mode"
  flags=(-e DOT_E0_FS_ROOT=/local)
  binary=/fixture/workspace.test
  if [ "$mode" = metadata ];then
    flags+=(-e DOT_REGISTRY_SCALE_METADATA=200000);test_name=TestRegistryMetadataScaleAcceptance;binary=/fixture/registrydb.test
  elif [ "$mode" = physical ];then
    flags+=(-e DOT_REGISTRY_SCALE_PHYSICAL="$n"); test_name=TestRegistryPhysicalScaleAcceptance
  else
    flags+=(-e DOT_REGISTRY_COLLECTION_PUBLICATION="$publication_n");test_name=TestRegistryCollectionPublicationCalibration
    if [ "$mode" = reserved ];then flags+=(-e DOT_REGISTRY_COLLECTION_PUBLICATION_REFRESH=1);fi
    if [ "$mode" = registered ];then flags+=(-e DOT_REGISTRY_COLLECTION_PUBLICATION_REFRESH=registered);fi
  fi
  timeout --signal=TERM --kill-after=15s "${local_minutes}m" docker run --rm --name "$label-local-$mode" --network none --cpus=4 --memory=8g -v "$root/build:/fixture:ro" -v "$root/local:/local" "${flags[@]}" "$go_image" "$binary" -test.v -test.timeout="$((local_minutes-1))m" -test.run "^$test_name$" | tee "$root/evidence/local-$mode.log"
  grep -F -- "--- PASS: $test_name" "$root/evidence/local-$mode.log"
  echo "SCALE_LOCAL_END n=$n mode=$mode"
done
# The actual remote catalogue and SSH materialization are separate evidence.
docker build -t "$image" -f "$src/tests/ssh/Dockerfile" "$src/tests/ssh"
plan_mount=()
if [ "$formal" = 1 ];then plan_mount=(-v "$plan:/scale-plan.json:ro");fi
docker run -d --init --name "$name" --network none --cpus=4 --memory=8g --pids-limit=2048 -e POSTGRES_HOST_AUTH_METHOD=trust -v "$src:/src:ro" -v /client-fs "${plan_mount[@]}" "$image"
waitpg(){ for i in $(seq 1 60);do if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1;then return;fi;sleep 1;done;return 1; }
waitpg
docker exec "$name" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/setup.sql
docker exec "$name" mkdir -m 700 /fixture
for b in dot ssh.test store.test;do docker cp "$root/build/$b" "$name:/fixture/$b";done
docker inspect --format '{{.Image}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}}' "$name" >>"$root/evidence/environment.txt"
docker exec -e DOT_E3_SSH_FIXTURE=1 "$name" bash /src/tests/ssh/fixture.sh prepare
docker restart --time 30 "$name" >/dev/null;waitpg
docker exec -e DOT_E3_SSH_FIXTURE=1 "$name" bash /src/tests/ssh/fixture.sh tls-probe
timeout --signal=TERM --kill-after=15s "${remote_minutes}m" docker exec -e DOT_E3_SSH_FIXTURE=1 -e DOT_SCALE_MEMBERS="$n" -e DOT_SCALE_FORMAL="$formal" "$name" bash /src/tests/ssh/fixture.sh scale | tee "$root/evidence/repo.log"
grep -F "SCALE_REPO complete n=$n " "$root/evidence/repo.log"
if [ "$formal" = 1 ];then grep -Fx 'SCALE_CATALOG_BOUNDARY complete' "$root/evidence/repo.log";fi
