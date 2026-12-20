#!/usr/bin/env bash
# This job publishes only the exact tested archive from the isolated build job.
set -euo pipefail
umask 077
v="$1"
p="$(realpath "$2")"
[[ "$v" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
test "$GITHUB_REPOSITORY" = yintaitech/dot
test "$GITHUB_REF" = refs/heads/main
test "$GITHUB_EVENT_NAME" = workflow_dispatch
tmp=$(mktemp -d)
trap 'docker logout ghcr.io >/dev/null 2>&1 || true; rm -rf -- "$tmp"' EXIT
commit=$(sed -n 's/^commit=//p' "$p/base-source.txt")
cli=$(sed -n 's/^cli_sha256=//p' "$p/base-source.txt")
base_digest=$(sed -n 's/^authority_image_digest=//p' "$p/base-source.txt")
helper=$(cat "$p/helper.sha256")
local_ref=$(cat "$p/local-image.txt")
[[ "$commit" =~ ^[0-9a-f]{40}$ && "$cli" =~ ^[0-9a-f]{64}$ && "$helper" =~ ^[0-9a-f]{64}$ &&
   "$base_digest" =~ ^sha256:[0-9a-f]{64}$ && "$local_ref" =~ ^dot-arm-c3-fixture:[0-9]+-[0-9]+$ ]]
grep -Fx "version=$v" "$p/base-source.txt"
assert_tag() {
  git ls-remote --tags "https://github.com/$GITHUB_REPOSITORY.git" "refs/tags/$v" "refs/tags/$v^{}" >"$tmp/ref" &&
    python3 packaging/authority/release_guard.py tag "$tmp/ref" "refs/tags/$v" "$commit"
}
assert_tag
(cd "$p"; sha256sum -c image.tar.sha256)
docker load -i "$p/image.tar"
local_id=$(docker image inspect -f '{{.Id}}' "$local_ref")
[[ "$local_id" =~ ^sha256:[0-9a-f]{64}$ ]]
test "$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$local_ref")" = "$commit"
test "$(docker run --rm --network none --entrypoint /opt/dot/bin/dot "$local_ref" --version)" = "dot $v"
test "$(docker run --rm --network none --entrypoint sha256sum "$local_ref" /opt/dot/bin/dot | cut -d' ' -f1)" = "$cli"
test "$(docker run --rm --network none --entrypoint sha256sum "$local_ref" /opt/dot/libexec/dot-key-helper | cut -d' ' -f1)" = "$helper"
printf '%s' "$GH_TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
image="ghcr.io/$GITHUB_REPOSITORY"
target="$image:$v-arm"
token=$(curl -fsS --max-time 30 --user "$GITHUB_ACTOR:$GH_TOKEN" --get \
  --data-urlencode 'service=ghcr.io' --data-urlencode "scope=repository:$GITHUB_REPOSITORY:pull" \
  https://ghcr.io/token | jq -er '.token | select(type=="string" and length>0)')
echo "::add-mask::$token"
probe() {
 local status
 status=$(curl -sS --max-time 60 -H "Authorization: Bearer $token" \
   -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
   -D "$tmp/headers" -o "$tmp/manifest" -w '%{http_code}' "https://ghcr.io/v2/$GITHUB_REPOSITORY/manifests/$v-arm") || return 1
 python3 packaging/authority/release_guard.py manifest "$status" "$tmp/headers" "$tmp/manifest" "$local_id"
}
digest=$(probe)
if [[ "$digest" == ABSENT ]]; then
  assert_tag
  test "$(probe)" = ABSENT
  docker tag "$local_ref" "$target"
  docker push "$target"
  digest=$(probe)
fi
[[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
docker pull "$image@$digest"
test "$(docker inspect -f '{{.Id}}' "$image@$digest")" = "$local_id"
assert_tag
printf 'Published %s\nImage: %s@%s\nSource: %s\nBase: %s\nCLI SHA256: %s\nARM helper SHA256: %s\n' \
  "$target" "$image" "$digest" "$commit" "$base_digest" "$cli" "$helper" | tee -a "$GITHUB_STEP_SUMMARY"
