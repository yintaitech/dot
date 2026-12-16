#!/usr/bin/env bash
# Trusted push workflow only. Never invoked on an untrusted PR.
set -euo pipefail
mode=${1:?main or release}
[[ "$GITHUB_REPOSITORY" == yintaitech/dot ]]
[[ "$GITHUB_EVENT_NAME" == push ]]
[[ "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ ]]
git_url="https://github.com/$GITHUB_REPOSITORY.git"
image="ghcr.io/${GITHUB_REPOSITORY,,}"
semver='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
tmp=$(mktemp -d)
cleanup(){ docker logout ghcr.io >/dev/null 2>&1 || true; rm -rf "$tmp"; }
trap cleanup EXIT
assert_ref() {
 if [[ "$mode" == main ]]; then
  [[ "$GITHUB_REF" == refs/heads/main ]]
  [[ "$(git ls-remote "$git_url" refs/heads/main | cut -f1)" == "$GITHUB_SHA" ]]
 else
  [[ "$GITHUB_REF" == "refs/tags/$GITHUB_REF_NAME" && "$GITHUB_REF_NAME" =~ $semver ]]
  git ls-remote --tags "$git_url" "$GITHUB_REF" "$GITHUB_REF^{}" >"$tmp/ref"
  python3 packaging/authority/release_guard.py tag "$tmp/ref" "$GITHUB_REF" "$GITHUB_SHA"
 fi
}
[[ "$mode" == main || "$mode" == release ]]
(cd image; sha256sum -c dot-authority.tar.sha256)
(cd dist; sha256sum -c dot-linux-amd64.sha256)
docker load -i image/dot-authority.tar
local_id=$(docker inspect -f '{{.Id}}' dot-authority:ci)
[[ "$local_id" =~ ^sha256:[0-9a-f]{64}$ ]]
test "$(docker inspect -f '{{ index .Config.Labels "org.opencontainers.image.revision" }}' dot-authority:ci)" = "$GITHUB_SHA"
cli_sha=$(sha256sum dist/dot-linux-amd64 | cut -d' ' -f1)
test "$(docker run --rm --network none --entrypoint sha256sum dot-authority:ci /opt/dot/bin/dot | cut -d' ' -f1)" = "$cli_sha"
test "$(docker inspect -f '{{ index .Config.Labels "io.dot.cli.sha256" }}' dot-authority:ci)" = "$cli_sha"
grep -Fx "commit=$GITHUB_SHA" dist/source.txt
grep -Fx "cli_sha256=$cli_sha" dist/source.txt
version=$(docker inspect -f '{{ index .Config.Labels "org.opencontainers.image.version" }}' dot-authority:ci)
grep -Fx "version=$version" dist/source.txt
printf '%s' "$GH_TOKEN" | docker login ghcr.io -u "$GITHUB_ACTOR" --password-stdin
if [[ "$mode" == main ]]; then
 [[ "$GITHUB_REF" == refs/heads/main ]]
 # No active publication is cancelled by a newer CI/dispatch. Only advance
 # the moving preview tag if this is still the current main head.
 target="$image:main-$GITHUB_SHA"
 docker tag dot-authority:ci "$target"
 docker push "$target"
 if assert_ref; then
  docker tag dot-authority:ci "$image:main"
  docker push "$image:main"
 else
  echo 'Main advanced; skipped rolling alias'
 fi
 exit 0
fi
test "$version" = "$GITHUB_REF_NAME"
assert_ref
# GitHub release lookup includes drafts, and only successful authenticated
# enumeration proves absence. No network/auth failure interpreted as missing.
release_lookup(){
 gh api --paginate "repos/$GITHUB_REPOSITORY/releases?per_page=100" --jq '.[]' |
   jq -s --arg t "$version" '[.[] | select(.tag_name==$t)]' >"$tmp/releases.json"
 test "$(jq length "$tmp/releases.json")" -le 1
}
release_lookup
release_exists=$(jq length "$tmp/releases.json")
# Authenticated OCI manifest GET. 404 must explicitly be absent manifest;
# auth, network, malformed response, or ambiguous absence fail closed.
token=$(curl -fsS --max-time 30 --user "$GITHUB_ACTOR:$GH_TOKEN" --get \
  --data-urlencode 'service=ghcr.io' --data-urlencode "scope=repository:${GITHUB_REPOSITORY,,}:pull" \
  https://ghcr.io/token | jq -er '.token | select(type=="string" and length>0)')
echo "::add-mask::$token"
manifest_url="https://ghcr.io/v2/${GITHUB_REPOSITORY,,}/manifests/$version"
probe(){
 local status
 status=$(curl -sS --max-time 60 -H "Authorization: Bearer $token" \
   -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
   -D "$tmp/headers" -o "$tmp/manifest" -w '%{http_code}' "$manifest_url")
 python3 packaging/authority/release_guard.py manifest "$status" "$tmp/headers" "$tmp/manifest" "$local_id"
}
digest=$(probe)
if [[ "$digest" == ABSENT ]]; then
 # Existing release with absent image is inconsistent, not permission to
 # rebuild/repoint that version. Restore only via explicit operator recovery.
 test "$release_exists" = 0
 assert_ref
 # The serialized job is the sole automated official writer. Recheck tag
 # immediately before write. GHCR itself does not offer create-only tags.
 test "$(probe)" = ABSENT
 docker tag dot-authority:ci "$image:$version"
 docker push "$image:$version"
 digest=$(probe)
 [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
fi
# A pre-existing manifest with different config id already refused by probe.
# Never re-push a version tag on resume. Fetch binds the registry digest's
# image data to the independently tested CLI and local image config.
docker pull "$image@$digest"
test "$(docker inspect -f '{{.Id}}' "$image@$digest")" = "$local_id"
test "$(docker run --rm --network none --entrypoint sha256sum "$image@$digest" /opt/dot/bin/dot | cut -d' ' -f1)" = "$cli_sha"
source=dist/source.txt
printf 'version=%s\ncommit=%s\ncli_sha256=%s\nauthority_image_digest=%s\n' "$version" "$GITHUB_SHA" "$cli_sha" "$digest" > "$source"
assets=(dot-linux-amd64 dot-linux-amd64.sha256 LICENSE THIRD_PARTY_NOTICES.md dot-third-party-licenses.tar.gz source.txt)
# Durable draft is identified by exact source record as immutable body.
# Never adopt a manually created unrelated draft or overwrite any asset.
release_lookup
if test "$(jq length "$tmp/releases.json")" = 0; then
 assert_ref
 gh release create "$version" --repo "$GITHUB_REPOSITORY" --verify-tag --draft --title "$version" --notes-file "$source"
 release_lookup
fi
test "$(jq length "$tmp/releases.json")" = 1
release_id=$(jq -er '.[0].id' "$tmp/releases.json")
[[ "$release_id" =~ ^[0-9]+$ ]]
draft=$(jq -er '.[0].draft | tostring' "$tmp/releases.json")
[[ "$draft" == true || "$draft" == false ]]
# Verify exactly matching existing assets (digest metadata from GitHub);
# drafts without our binding, duplicate or unknown assets, missing hashes,
# partial/starter assets all fail closed. No delete/clobber.
audit_assets(){
 gh api --paginate "repos/$GITHUB_REPOSITORY/releases/$release_id/assets?per_page=100" --jq '.[]' | jq -s >"$tmp/assets.json"
 python3 packaging/authority/release_guard.py release "$tmp/releases.json" "$tmp/assets.json" dist
}
missing=$(audit_assets)
if [[ "$draft" == false ]]; then
 test -z "$missing"
 assert_ref
 test "$(probe)" = "$digest"
 echo "Release $version is already complete; immutable artifacts unchanged."
 exit 0
fi
while IFS= read -r asset; do
 [[ -n "$asset" ]] || continue
 assert_ref
 test "$(probe)" = "$digest"
 # No --clobber and no deleting an existing file; upload only omissions.
 gh release upload "$version" "dist/$asset" --repo "$GITHUB_REPOSITORY"
done <<< "$missing"
release_lookup
test "$(jq -er '.[0].id' "$tmp/releases.json")" = "$release_id"
test -z "$(audit_assets)"
assert_ref
test "$(probe)" = "$digest"
gh release edit "$version" --repo "$GITHUB_REPOSITORY" --draft=false
release_lookup
test "$(jq -er '.[0].id' "$tmp/releases.json")" = "$release_id"
test "$(jq -er '.[0].draft | tostring' "$tmp/releases.json")" = false
test -z "$(audit_assets)"
echo "PUBLISHED $version $GITHUB_SHA $cli_sha $digest"
