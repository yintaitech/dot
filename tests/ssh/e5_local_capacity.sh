#!/bin/bash
# Dedicated L09 test after the existing disposable test authority and
# Repository-local fixture are ready. Never part of ordinary CI.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_E5_PHYSICAL_LIMITS:-}" = 1
test "$(id -u)" = 0
test -f /.dockerenv
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
# Both business and protected generations consume physical inodes.
test "$(df -Pi /client-fs | awk 'END {print $4}')" -ge 250000
test "$(df -Pk /client-fs | awk 'END {print $4}')" -ge 1572864
root=/client-fs/work/e5-local-capacity
name=e4-manifest-capacity
repo=00000000-0000-4000-8000-000000000001
evidence=/fixture/e5-local-capacity
test ! -e "$root"
mkdir -m 700 "$evidence"
dot(){ runuser -u dotfixture -- /opt/dot/bin/dot "$@"; }
in_repo(){ (cd "$root"; dot "$@"); }
sql(){ psql -X -U postgres -d postgres -At -v ON_ERROR_STOP=1 -c "$1"; }

# Establish a valid Repo-local context before seeding the new Strand. This
# exercises individual current checkout, not whole-repository scale clone.
dot clone dotfixture@127.0.0.1:fixture/synthetic.dot "$root" --format json >"$evidence/initial.json"
test ! -e "$root/$name"
DOT_E4_CAPACITY=1 /fixture/store.test -test.v -test.run '^TestPostgresE4ManifestEntryBoundary$' >"$evidence/authority.log"
scope=$(sed -nE 's/.*E4_ENTRY_BOUNDARY exact=100000 assets=8334 excess=REJECT scope=([0-9a-f-]{36}) pin=.*/\1/p' "$evidence/authority.log")
pin=$(sed -nE 's/.*final_pin=([0-9a-f-]{36})$/\1/p' "$evidence/authority.log")
[[ $scope =~ ^[0-9a-f-]{36}$ && $pin =~ ^[0-9a-f-]{36}$ ]]
observe(){
  sql "SELECT json_build_array(r.revision_id,s.head_seq,r.change_digest)::text FROM dot.strands s JOIN dot.revisions r ON (s.repository_id,s.strand_id,s.head_seq)=(r.repository_id,r.strand_id,r.seq) WHERE s.repository_id='$repo' AND s.strand_id='$scope'"
  sql "WITH latest AS (SELECT DISTINCT ON (v.asset_id) v.asset_id,v.version_id,v.kind,v.digest FROM dot.asset_versions v JOIN dot.strands s USING(repository_id,strand_id) WHERE v.repository_id='$repo' AND v.strand_id='$scope' AND v.seq<=s.head_seq ORDER BY v.asset_id,v.seq DESC) SELECT json_build_array(a.path,l.asset_id,l.version_id,encode(l.digest,'hex'),c.byte_length)::text FROM latest l JOIN dot.assets a ON a.repository_id='$repo' AND a.strand_id='$scope' AND a.asset_id=l.asset_id JOIN dot.contents c USING(repository_id,strand_id,digest) WHERE l.kind=1 ORDER BY a.path COLLATE \"C\""
  sql "SELECT count(*) FROM dot.request_results WHERE repository_id='$repo' AND strand_id='$scope'"
}
observe >"$evidence/before"
test "$(wc -l <"$evidence/before")" -eq 8336
in_repo checkout "$name" --revision "$pin" --format json >"$evidence/checkout.json"
test "$(find "$root/$name" -mindepth 1 | wc -l)" -eq 100000
test "$(find "$root/$name" -type f | wc -l)" -eq 8334
test -z "$(find "$root/$name" -type f ! -empty -print -quit)"
in_repo status "$name" --format json >"$evidence/exact.json"
runuser -u dotfixture -- sh -eu -c 'printf "preserve on refusal\n" > "$1"' sh "$root/$name/.e5-excess"
rc=0
in_repo status "$name" --format json >"$evidence/excess.json" || rc=$?
test "$rc" -eq 8
test "$(find "$root/$name" -mindepth 1 | wc -l)" -eq 100001
printf 'preserve on refusal\n' | cmp - "$root/$name/.e5-excess"
observe >"$evidence/after"
cmp "$evidence/before" "$evidence/after"
runuser -u dotfixture -- rm "$root/$name/.e5-excess"
in_repo status "$name" --format json >"$evidence/after.json"
python3 - "$repo" "$scope" "$pin" "$evidence" <<'PYASSERT'
import json, sys
from pathlib import Path
repo, strand, pin, where = sys.argv[1:]
where = Path(where)
read = lambda p: json.loads((where / f"{p}.json").read_bytes())
head, seq, _ = json.loads((where / "before").open().readline())
assert head == pin
scope = {"repository_id": repo, "strand_id": strand}
c = read("checkout")
assert c["status"] == "OK" and c["command"] == "checkout" and c["scope"] == scope
assert c["data"]["revision_id"] == pin and c["data"]["sequence"] == str(seq)
assert c["data"]["count"] == "8334"
digest = c["data"]["manifest_digest"]
assert len(bytes.fromhex(digest)) == 32
for label in ("exact", "after"):
    s = read(label)
    assert s["status"] == "OK" and s["command"] == "status" and s["scope"] == scope
    assert s["local_state"] == "READY" and s["data"]["base_revision_id"] == pin
    assert s["data"]["base_sequence"] == str(seq) and s["data"]["manifest_digest"] == digest
    assert s["data"]["dirty"] is False and s["data"]["changes"] == []
assert read("excess")["status"] == "LIMIT_EXCEEDED" and read("excess").get("data") is None
PYASSERT
printf 'E5D_L09_REPO_LOCAL_CHECKOUT complete exact=100000 excess=100001 assets=8334 ready_unchanged=true authority_unchanged=true\n'
