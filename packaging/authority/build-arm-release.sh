#!/usr/bin/env bash
# Prepare an opt-in derivative from an already published, immutable base.
set -euo pipefail
base_name=ghcr.io/yintaitech/dot
v="$1"
out="$(realpath "$2")"
[[ "$v" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]
test "$GITHUB_REPOSITORY" = yintaitech/dot
commit=$(git rev-parse "refs/tags/$v^{commit}")
git merge-base --is-ancestor "$commit" origin/main
# The C3 fixture builds from this tree. Refuse to use a helper or packaging
# input that differs from the tagged source even if testing a workflow PR.
git diff --exit-code "$commit" HEAD -- go.mod go.sum cmd internal \
  packaging/authority/Dockerfile.keys packaging/authority/key-entrypoint.sh
gh api "repos/yintaitech/dot/releases/tags/$v" > "$out/release.json"
jq -e --arg v "$v" '.tag_name==$v and .draft==false and .prerelease==false' "$out/release.json" >/dev/null
curl -fsSL --proto '=https' --proto-redir '=https' --retry 2 --max-time 60 \
  "https://github.com/yintaitech/dot/releases/download/$v/source.txt" -o "$out/base-source.txt"
source_hash=$(sha256sum "$out/base-source.txt" | cut -d' ' -f1)
jq -e --arg hash "sha256:$source_hash" \
  '[.assets[]|select(.name=="source.txt" and .state=="uploaded")|.digest]==[$hash]' "$out/release.json" >/dev/null
grep -Fx "version=$v" "$out/base-source.txt"
grep -Fx "commit=$commit" "$out/base-source.txt"
cli=$(sed -n 's/^cli_sha256=//p' "$out/base-source.txt")
base_digest=$(sed -n 's/^authority_image_digest=//p' "$out/base-source.txt")
[[ "$cli" =~ ^[0-9a-f]{64}$ && "$base_digest" =~ ^sha256:[0-9a-f]{64}$ ]]
base="$base_name@$base_digest"
docker pull --platform linux/amd64 "$base"
test "$(docker image inspect -f '{{index .Config.Labels "org.opencontainers.image.revision"}}' "$base")" = "$commit"
test "$(docker run --rm --network none --entrypoint /opt/dot/bin/dot "$base" --version)" = "dot $v"
test "$(docker run --rm --network none --entrypoint sha256sum "$base" /opt/dot/bin/dot | cut -d' ' -f1)" = "$cli"
DOT_ARM_KEYS_ARTIFACT_DIR="$out" bash packaging/authority/smoke.sh "$base"
test -s "$out/image.tar" && test -s "$out/helper.sha256" && test -s "$out/local-image.txt"
