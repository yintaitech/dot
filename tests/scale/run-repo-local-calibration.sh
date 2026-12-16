#!/bin/bash
# Public synthetic fixture on a disposable GitHub-hosted Ubuntu VM only.
set -euo pipefail
test "${GITHUB_ACTIONS:-}" = true
test "${RUNNER_ENVIRONMENT:-}" = github-hosted
test "$(uname -m)" = x86_64
test "$(findmnt -T "$PWD" -no FSTYPE)" = ext4
src=$(pwd -P); base="$RUNNER_TEMP/dot-local-calibration-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}"
cache="dot-local-calibration-${GITHUB_RUN_ID}-${GITHUB_RUN_ATTEMPT}"; image="$cache:fixture"
mkdir -m 700 "$base" "$base/build"
trap 'docker rm -fv "$cache-1000" "$cache-10000" >/dev/null 2>&1 || true; docker volume rm "$cache" >/dev/null 2>&1 || true; docker image rm "$image" >/dev/null 2>&1 || true' EXIT
printf 'REPO_LOCAL_CALIBRATION_PROVENANCE ';git log -1 --format='commit=%H tree=%T';printf 'HEAD=%s\n' "${GITHUB_SHA}"
uname -smr;nproc;free -m;df -h "$base";df -i "$base";findmnt -T "$src" -no FSTYPE,OPTIONS
go_image=golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52
docker volume create "$cache" >/dev/null
docker run --rm --cpus=4 --memory=8g -v "$src:/src:ro" -v "$cache:/go/pkg/mod" -w /src -e GOTOOLCHAIN=local -e GOFLAGS=-buildvcs=false "$go_image" sh -ec 'cp -a /src/. /tmp/source;cd /tmp/source;go mod tidy;cmp /src/go.mod go.mod;cmp /src/go.sum go.sum;go mod verify'
docker run --rm --network none --cpus=4 --memory=8g -v "$src:/src:ro" -v "$cache:/go/pkg/mod:ro" -v "$base/build:/fixture" -w /src -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e GOPROXY=off -e GOSUMDB=off "$go_image" sh -ec 'CGO_ENABLED=0 go build -tags e4measure -o /fixture/dot ./cmd/dot; CGO_ENABLED=0 go test -c -o /fixture/ssh.test ./internal/sshtransport; CGO_ENABLED=0 go test -c -o /fixture/store.test ./internal/store'
sha256sum "$base/build/"*
docker build -t "$image" -f tests/ssh/Dockerfile tests/ssh
for n in 1000 10000; do
  name="$cache-$n"
  echo "REPO_LOCAL_CALIBRATION_START n=$n"
  docker run -d --init --name "$name" --network none --cpus=4 --memory=8g --pids-limit=2048 -e POSTGRES_HOST_AUTH_METHOD=trust -v "$src:/src:ro" -v /client-fs "$image"
  waitpg(){ for i in $(seq 1 60);do if docker exec "$name" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1;then return;fi;sleep 1;done;return 1; }
  waitpg
  docker inspect --format '{{.Image}} {{.HostConfig.Memory}} {{.HostConfig.NanoCpus}}' "$name"
  docker exec "$name" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/setup.sql
  docker exec "$name" mkdir -m 700 /fixture
  for b in dot ssh.test store.test;do docker cp "$base/build/$b" "$name:/fixture/$b";done
  docker exec -e DOT_E3_SSH_FIXTURE=1 "$name" bash /src/tests/ssh/fixture.sh prepare
  docker restart --time 30 "$name" >/dev/null;waitpg
  docker exec -e DOT_E3_SSH_FIXTURE=1 "$name" bash /src/tests/ssh/fixture.sh tls-probe
  rc=0;timeout --signal=TERM --kill-after=15s 20m docker exec -e DOT_E3_SSH_FIXTURE=1 -e DOT_SCALE_MEMBERS="$n" "$name" bash /src/tests/ssh/fixture.sh repo-local-calibration | tee "$base/$n.log" || rc=$?
  if [ "$rc" != 0 ]; then docker logs "$name" 2>&1 | tail -80; exit "$rc";fi
  grep -F 'REPO_LOCAL_CALIBRATION_COMPLETE ' "$base/$n.log"
  if docker logs "$name" 2>&1 | grep -E 'server process .*exited with exit code [2-9][0-9]*|server process .*terminated by signal|all server processes terminated; reinitializing|automatic recovery in progress'; then exit 1;fi
  docker rm -fv "$name" >/dev/null
done
echo 'REPO_LOCAL_CALIBRATION_ALL complete'
