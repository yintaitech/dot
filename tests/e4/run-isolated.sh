#!/bin/bash
# On the pre-authorized, isolated Linux/ext4 TEST host only. No host ports,
# no production DB/config/containers, no generic cleanup or network changes.
set -euo pipefail
[[ $# = 3 ]] || { echo 'usage: run-isolated.sh base|base-tail|cardinality|capacity|history|diagnostic|wire commit-sha tree-sha' >&2; exit 2; }
profile=$1; commit=$2; tree=$3
[[ $profile = base || $profile = base-tail || $profile = cardinality || $profile = capacity || $profile = history || $profile = diagnostic || $profile = wire ]] || exit 2
[[ $commit =~ ^[0-9a-f]{40}$ && $tree =~ ^[0-9a-f]{40}$ ]] || exit 2
test "$(uname -s)" = Linux; test "$(uname -m)" = x86_64
src=$(cd "$(dirname "$0")/../.." && pwd -P)
# Source archive is made from the named commit, not live working files.
if [ -d "$src/.git" ]; then
  test "$(git -C "$src" rev-parse HEAD)" = "$commit"
  test "$(git -C "$src" rev-parse HEAD^{tree})" = "$tree"
  test -z "$(git -C "$src" status --porcelain)"
else
  test "$(cat "$src/.e4-source-provenance")" = "$commit $tree"
fi
root=$(mktemp -d "$HOME/dot-e4-$profile.XXXXXX")
test "$(findmnt -T "$root" -no FSTYPE)" = ext4
label=$(basename "$root" | tr '[:upper:]' '[:lower:]')
name="$label-pg"; image="$label-ssh:fixture"; cache="$label-go"
mkdir -m 700 "$root/build" "$root/evidence"
cleanup(){
  rc=$?; trap - EXIT; set +e
  if docker inspect "$name" >/dev/null 2>&1; then
    docker inspect --format '{{json .State}}' "$name" >"$root/evidence/container-state.json"
    docker logs "$name" >"$root/evidence/postgres.log" 2>&1
    docker cp "$name:/fixture/e4-$profile" "$root/evidence/" 2>/dev/null || true
    if [ "$profile" = history ]; then docker cp "$name:/fixture/e4-history-full" "$root/evidence/" 2>/dev/null || true; fi
    docker cp "$name:/var/lib/dot/e4-metrics" "$root/evidence/" 2>/dev/null || true
    docker rm -fv "$name" >/dev/null 2>&1
  fi
  docker volume rm "$cache" >/dev/null 2>&1 || true
  docker image rm "$image" >/dev/null 2>&1 || true
  printf 'E4_ISOLATED_END profile=%s status=%s evidence=%s\n' "$profile" "$rc" "$root/evidence"
  exit "$rc"
}
trap cleanup EXIT
printf 'E4_ISOLATED_START profile=%s commit=%s tree=%s root=%s\n' "$profile" "$commit" "$tree" "$root"
{ date -u; uname -a; nproc; free -m; df -h "$root"; findmnt -T "$root" -no FSTYPE,OPTIONS; docker version --format '{{.Server.Version}}'; } >"$root/evidence/environment.txt"
# Reuse pinned E3 build and dependency verification, with dedicated cache.
go_image=golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52
docker volume create "$cache" >/dev/null
docker run --rm --cpus=4 --memory=8g -v "$src:/src:ro" -v "$cache:/go/pkg/mod" -w /src -e GOTOOLCHAIN=local "$go_image" sh -ec 'cp -a /src/. /tmp/source; cd /tmp/source; go mod tidy; cmp /src/go.mod go.mod; cmp /src/go.sum go.sum; go mod verify'
docker run --rm --network none --cpus=4 --memory=8g -v "$src:/src:ro" -v "$cache:/go/pkg/mod:ro" -v "$root/build:/fixture" -w /src -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e GOPROXY=off -e GOSUMDB=off "$go_image" sh -ec 'CGO_ENABLED=0 go build -tags e4measure -o /fixture/dot ./cmd/dot; CGO_ENABLED=0 go test -c -o /fixture/ssh.test ./internal/sshtransport; CGO_ENABLED=0 go test -c -o /fixture/store.test ./internal/store'
sha256sum "$root/build/dot" >>"$root/evidence/environment.txt"
docker build -t "$image" -f "$src/tests/ssh/Dockerfile" "$src/tests/ssh"
docker run -d --init --name "$name" --network none --cpus=4 --memory=8g --pids-limit=2048 -e POSTGRES_HOST_AUTH_METHOD=trust -v "$src:/src:ro" -v /client-fs "$image"
waitpg(){ for i in $(seq 1 60); do if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then return; fi; sleep 1; done; return 1; }
waitpg
docker exec "$name" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/setup.sql
docker exec "$name" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/privileges.sql
docker exec "$name" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/constraints.sql
docker exec "$name" python3 /src/tests/oracle/e1_sql.py | docker exec -i "$name" psql -X -U postgres -v ON_ERROR_STOP=1
docker exec "$name" mkdir -m 700 /fixture
for b in dot ssh.test store.test; do docker cp "$root/build/$b" "$name:/fixture/$b"; done
docker inspect --format '{{.Image}} {{json .HostConfig.Resources}}' "$name" >>"$root/evidence/environment.txt" 2>/dev/null || docker inspect --format '{{.Image}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}}' "$name" >>"$root/evidence/environment.txt"
docker exec -e DOT_E3_SSH_FIXTURE=1 "$name" bash /src/tests/ssh/fixture.sh prepare
docker restart --time 30 "$name" >/dev/null; waitpg
docker exec -e DOT_E3_SSH_FIXTURE=1 "$name" bash /src/tests/ssh/fixture.sh tls-probe
# At most 3 hours per registered profile. No retry or silent partial pass.
timeout --signal=TERM --kill-after=15s 180m docker exec -e DOT_E3_SSH_FIXTURE=1 -e DOT_E4_PROFILE="$profile" "$name" bash /src/tests/ssh/fixture.sh e4 | tee "$root/evidence/bench.log"
grep -F "E4_${profile^^} complete" "$root/evidence/bench.log"
