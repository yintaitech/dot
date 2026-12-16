#!/usr/bin/env bash
# Trusted push workflow only. Never invoked on an untrusted PR.
set -euo pipefail
mode=${1:?main or release}
[[ "$GITHUB_REPOSITORY" == yintaitech/dot ]]
[[ "$GITHUB_EVENT_NAME" == push ]]
[[ "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ ]]
git_url="https://github.com/$GITHUB_REPOSITORY.git"
image="ghcr.io/$GITHUB_REPOSITORY"
semver='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
tmp=$(mktemp -d)
cleanup(){ docker logout ghcr.io >/dev/null 2>&1 || true; rm -rf "$tmp"; }
trap cleanup EXIT
assert_tag() {
 [[ "$mode" == release && "$GITHUB_REF" == "refs/tags/$GITHUB_REF_NAME" && "$GITHUB_REF_NAME" =~ $semver ]] || return 1
 git ls-remote --tags "$git_url" "$GITHUB_REF" "$GITHUB_REF^{}" >"$tmp/ref" || return 1
 python3 packaging/authority/release_guard.py tag "$tmp/ref" "$GITHUB_REF" "$GITHUB_SHA" || return 1
}
[[ "$mode" == main || "$mode" == release ]]
(cd image; sha256sum -c dot-authority.tar.sha256)
(cd dist; sha256sum -c dot-linux-amd64.sha256)
docker load -i image/dot-authority.tar
local_id=$(docker inspect -f '{{.Id}}' dot-authority:ci)
[[ "$local_id" =~ ^sha256:[0-9a-f]{64}$ ]]
observed_revision=$(docker inspect -f '{{ index .Config.Labels "org.opencontainers.image.revision" }}' dot-authority:ci) || exit 1
test "$observed_revision" = "$GITHUB_SHA"
cli_sha=$(sha256sum dist/dot-linux-amd64 | cut -d' ' -f1)
observed_cli=$(docker run --rm --network none --entrypoint sha256sum dot-authority:ci /opt/dot/bin/dot | cut -d' ' -f1) || exit 1
test "$observed_cli" = "$cli_sha"
observed_cli_label=$(docker inspect -f '{{ index .Config.Labels "io.dot.cli.sha256" }}' dot-authority:ci) || exit 1
test "$observed_cli_label" = "$cli_sha"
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
 git ls-remote "$git_url" refs/heads/main > "$tmp/main-ref" || exit 1
 main_head=$(python3 packaging/authority/release_guard.py head "$tmp/main-ref") || exit 1
 if [[ "$main_head" == "$GITHUB_SHA" ]]; then
  docker tag dot-authority:ci "$image:main"
  docker push "$image:main"
 else
  echo 'Main advanced; skipped rolling alias'
 fi
 exit 0
fi
test "$version" = "$GITHUB_REF_NAME"
assert_tag || exit 1
# GitHub release lookup includes drafts, and only successful authenticated
# enumeration proves absence. No network/auth failure interpreted as missing.
release_lookup(){
 gh api --paginate "repos/$GITHUB_REPOSITORY/releases?per_page=100" --jq '.[]' |
   jq -s --arg t "$version" '[.[] | select(.tag_name==$t)]' >"$tmp/releases.json" || return 1
 local n
 n=$(jq -er 'length' "$tmp/releases.json") || return 1
 test "$n" -le 1 || return 1
}
release_lookup || exit 1
release_exists=$(jq -er length "$tmp/releases.json") || exit 1
# Authenticated OCI manifest GET. 404 must explicitly be absent manifest;
# auth, network, malformed response, or ambiguous absence fail closed.
token=$(curl -fsS --max-time 30 --user "$GITHUB_ACTOR:$GH_TOKEN" --get \
  --data-urlencode 'service=ghcr.io' --data-urlencode "scope=repository:$GITHUB_REPOSITORY:pull" \
  https://ghcr.io/token | jq -er '.token | select(type=="string" and length>0)')
echo "::add-mask::$token"
manifest_url="https://ghcr.io/v2/$GITHUB_REPOSITORY/manifests/$version"
probe(){
 local status
 status=$(curl -sS --max-time 60 -H "Authorization: Bearer $token" \
   -H 'Accept: application/vnd.oci.image.manifest.v1+json, application/vnd.docker.distribution.manifest.v2+json' \
   -D "$tmp/headers" -o "$tmp/manifest" -w '%{http_code}' "$manifest_url") || return 1
 python3 packaging/authority/release_guard.py manifest "$status" "$tmp/headers" "$tmp/manifest" "$local_id" || return 1
}
digest=$(probe) || exit 1
if [[ "$digest" == ABSENT ]]; then
 # Existing release with absent image is inconsistent, not permission to
 # rebuild/repoint that version. Restore only via explicit operator recovery.
 test "$release_exists" = 0
 assert_tag || exit 1
 # The serialized job is the sole automated official writer. Recheck tag
 # immediately before write. GHCR itself does not offer create-only tags.
 observed=$(probe) || exit 1
 test "$observed" = ABSENT
 docker tag dot-authority:ci "$image:$version"
 docker push "$image:$version"
 digest=$(probe) || exit 1
 [[ "$digest" =~ ^sha256:[0-9a-f]{64}$ ]]
fi
# A pre-existing manifest with different config id already refused by probe.
# Never re-push a version tag on resume. Fetch binds the registry digest's
# image data to the independently tested CLI and local image config.
docker pull "$image@$digest"
observed_id=$(docker inspect -f '{{.Id}}' "$image@$digest") || exit 1
test "$observed_id" = "$local_id"
observed_cli=$(docker run --rm --network none --entrypoint sha256sum "$image@$digest" /opt/dot/bin/dot | cut -d' ' -f1) || exit 1
test "$observed_cli" = "$cli_sha"
source=dist/source.txt
printf 'version=%s\ncommit=%s\ncli_sha256=%s\nauthority_image_digest=%s\n' "$version" "$GITHUB_SHA" "$cli_sha" "$digest" > "$source"
# Durable draft is identified by exact source record as immutable body.
# Never adopt a manually created unrelated draft or overwrite any asset.
release_lookup || exit 1
release_count=$(jq -er length "$tmp/releases.json") || exit 1
if test "$release_count" = 0; then
 assert_tag || exit 1
 gh release create "$version" --repo "$GITHUB_REPOSITORY" --verify-tag --draft --title "$version" --notes-file "$source"
 release_lookup || exit 1
fi
release_count=$(jq -er length "$tmp/releases.json") || exit 1
test "$release_count" = 1
release_id=$(jq -er '.[0].id' "$tmp/releases.json") || exit 1
[[ "$release_id" =~ ^[0-9]+$ ]]
draft=$(jq -er '.[0].draft | tostring' "$tmp/releases.json") || exit 1
[[ "$draft" == true || "$draft" == false ]]
# Verify exactly matching existing assets (digest metadata from GitHub);
# drafts without our binding, duplicate or unknown assets, missing hashes,
# partial/starter assets all fail closed. No delete/clobber.
audit_assets(){
 gh api --paginate "repos/$GITHUB_REPOSITORY/releases/$release_id/assets?per_page=100" --jq '.[]' | jq -s >"$tmp/assets.json" || return 1
 python3 packaging/authority/release_guard.py release "$tmp/releases.json" "$tmp/assets.json" dist || return 1
}
missing=$(audit_assets) || exit 1
if [[ "$draft" == false ]]; then
 test -z "$missing"
 assert_tag || exit 1
 observed=$(probe) || exit 1
 test "$observed" = "$digest"
 echo "Release $version is already complete; immutable artifacts unchanged."
 exit 0
fi
while IFS= read -r asset; do
 [[ -n "$asset" ]] || continue
 assert_tag || exit 1
 observed=$(probe) || exit 1
 test "$observed" = "$digest"
 # No --clobber and no deleting an existing file; upload only omissions.
 gh release upload "$version" "dist/$asset" --repo "$GITHUB_REPOSITORY"
done <<< "$missing"
release_lookup || exit 1
observed_id=$(jq -er '.[0].id' "$tmp/releases.json") || exit 1
test "$observed_id" = "$release_id"
missing=$(audit_assets) || exit 1
test -z "$missing"
assert_tag || exit 1
observed=$(probe) || exit 1
test "$observed" = "$digest"
gh release edit "$version" --repo "$GITHUB_REPOSITORY" --draft=false
release_lookup || exit 1
observed_id=$(jq -er '.[0].id' "$tmp/releases.json") || exit 1
test "$observed_id" = "$release_id"
observed_draft=$(jq -er '.[0].draft | tostring' "$tmp/releases.json") || exit 1
test "$observed_draft" = false
missing=$(audit_assets) || exit 1
test -z "$missing"
echo "PUBLISHED $version $GITHUB_SHA $cli_sha $digest"
