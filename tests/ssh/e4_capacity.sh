#!/bin/bash
# Dedicated isolated full boundary fixture, not ordinary CI.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_E4_PROFILE:-}" = capacity
mkdir -m 700 /fixture/e4-capacity
DOT_E4_CAPACITY=1 /fixture/store.test -test.v -test.run '^TestPostgresE4ManifestEntryBoundary$' | tee /fixture/e4-capacity/authority.log
line=$(grep 'E4_ENTRY_BOUNDARY exact=100000 assets=8334 excess=REJECT' /fixture/e4-capacity/authority.log)
scope=$(sed -n 's/.*scope=\([0-9a-f-]*\) pin=.*/\1/p' <<< "$line")
pin=$(sed -n 's/.*pin=\([0-9a-f-]*\).*/\1/p' <<< "$line")
[[ $scope =~ ^[0-9a-f-]{36}$ && $pin =~ ^[0-9a-f-]{36}$ ]]
# The final accepted state still has exactly 100,000 entries. Test current
# no-change commit against that legal head rather than the earlier pin.
final_pin=$(sed -n 's/.*final_pin=\([0-9a-f-]*\).*/\1/p' /fixture/e4-capacity/authority.log)
[[ $final_pin =~ ^[0-9a-f-]{36}$ ]]
root=/client-fs/work/e4-exact-entries
repo=00000000-0000-4000-8000-000000000001
evidence=/fixture/e4-capacity
# Observe the actual authoritative HEAD and current version identities/paths
# independently of CLI responses. The no-op legitimately records a terminal
# outcome, so compare the immutable head/manifest, not all result rows.
capture_head(){
  psql -X -U postgres -At -v ON_ERROR_STOP=1 -c "SELECT r.revision_id::text||'|'||s.head_seq::text FROM dot.strands s JOIN dot.revisions r ON (r.repository_id,r.strand_id,r.seq)=(s.repository_id,s.strand_id,s.head_seq) WHERE s.repository_id='$repo' AND s.strand_id='$scope'"
}
capture_manifest(){
  psql -X -U postgres -At -v ON_ERROR_STOP=1 -c "WITH latest AS (SELECT DISTINCT ON (v.asset_id) v.asset_id,v.version_id,v.kind,v.digest FROM dot.asset_versions v JOIN dot.strands s USING(repository_id,strand_id) WHERE v.repository_id='$repo' AND v.strand_id='$scope' AND v.seq<=s.head_seq ORDER BY v.asset_id,v.seq DESC) SELECT json_build_array(a.path,l.asset_id,l.version_id,encode(l.digest,'hex'),c.byte_length)::text FROM latest l JOIN dot.assets a ON a.repository_id='$repo' AND a.strand_id='$scope' AND a.asset_id=l.asset_id JOIN dot.contents c ON c.repository_id=a.repository_id AND c.strand_id=a.strand_id AND c.digest=l.digest WHERE l.kind=1 ORDER BY a.path COLLATE \"C\""
}
head_manifest(){
  capture_head > "$evidence/head-$1.txt"
  test "$(wc -l < "$evidence/head-$1.txt")" -eq 1
  capture_manifest > "$evidence/manifest-$1.jsonl"
  test "$(wc -l < "$evidence/manifest-$1.jsonl")" -eq 8334
  sha256sum "$evidence/manifest-$1.jsonl" | awk '{print $1}' > "$evidence/manifest-$1.sha256"
}
head_manifest before
test "$(cut -d'|' -f1 "$evidence/head-before.txt")" = "$final_pin"
cli(){ runuser -u dotfixture -- /opt/dot/bin/dot --format json "$@"; }
cli checkout --remote fixture --repository 00000000-0000-4000-8000-000000000001 --strand "$scope" --revision "$final_pin" --workspace "$root" | tee /fixture/e4-capacity/checkout.json
test "$(find "$root" -mindepth 1 | wc -l)" = 100000
test "$(find "$root" -type f | wc -l)" = 8334
test -z "$(find "$root" -type f ! -empty -print -quit)"
head_manifest after-checkout
cmp "$evidence/head-before.txt" "$evidence/head-after-checkout.txt"
cmp "$evidence/manifest-before.sha256" "$evidence/manifest-after-checkout.sha256"
for command in status diff freeze; do cli --workspace "$root" "$command" | tee "/fixture/e4-capacity/$command.json"; done
cli --workspace "$root" commit | tee /fixture/e4-capacity/noop.json
head_manifest after-noop
cmp "$evidence/head-before.txt" "$evidence/head-after-noop.txt"
cmp "$evidence/manifest-before.sha256" "$evidence/manifest-after-noop.sha256"
# Actual physical untracked extra entry must not disappear to satisfy scan.
runuser -u dotfixture -- sh -c 'printf sentinel > "$1/extra-physical"' sh "$root"
rc=0; cli --workspace "$root" status > /fixture/e4-capacity/physical-excess.json || rc=$?
test "$rc" = 8; grep -F 'LIMIT_EXCEEDED' /fixture/e4-capacity/physical-excess.json
printf sentinel | cmp - "$root/extra-physical"
test "$(find "$root" -mindepth 1 | wc -l)" = 100001
head_manifest after-excess
cmp "$evidence/head-before.txt" "$evidence/head-after-excess.txt"
cmp "$evidence/manifest-before.sha256" "$evidence/manifest-after-excess.sha256"
# Remove only the fixture-created extra path, never any user/ignored content.
runuser -u dotfixture -- rm "$root/extra-physical"
cli --workspace "$root" status > /fixture/e4-capacity/status-after-excess.json
head_manifest final
cmp "$evidence/head-before.txt" "$evidence/head-final.txt"
cmp "$evidence/manifest-before.sha256" "$evidence/manifest-final.sha256"
python3 - "$evidence" "$repo" "$scope" "$final_pin" <<'PYASSERT'
import json,sys
from pathlib import Path
evidence,repo,strand,pin=sys.argv[1:]
evidence=Path(evidence)
def get(label,command):
    d=json.loads((evidence/(label+".json")).read_bytes())
    assert d["schema"]=="dot-cli/1" and d["command"]==command,(label,d)
    return d
head,seq=(evidence/"head-before.txt").read_text().strip().split("|")
assert head==pin
scope={"repository_id":repo,"strand_id":strand}
c=get("checkout","checkout")
assert c["scope"]==scope and c["status"]=="OK" and c["local_state"]=="READY"
cd=c["data"]
assert cd["revision_id"]==pin and cd["sequence"]==seq and cd["count"]=="8334"
digest=cd["manifest_digest"]
assert len(bytes.fromhex(digest))==32
for label,command in (("status","status"),("diff","diff"),("status-after-excess","status")):
    d=get(label,command)
    assert d["scope"]==scope and d["status"]=="OK" and d["local_state"]=="READY",(label,d)
    b=d["data"]
    assert b["base_revision_id"]==pin and b["base_sequence"]==seq and b["manifest_digest"]==digest
    assert b["dirty"] is False and b["changes"]==[] and b["ignore_expansion"]==[],(label,b)
f=get("freeze","freeze")
assert f["scope"]==scope and f["status"]=="OK" and f["local_state"]=="READY"
fd=f["data"]
assert fd["base_revision_id"]==pin and fd["base_sequence"]==seq and fd["base_manifest_digest"]==digest
assert fd["changes"]==[] and fd["candidate_complete"] is True and fd["candidate_count"]=="8334" and fd["ignore_expansion"]==[]
n=get("noop","commit")
assert n["status"]=="NOT_ACCEPTED" and n["authority_outcome"]=="NOT_ACCEPTED" and n["reason"]=="NO_CHANGES" and n["local_state"]=="READY"
assert n["request"]["repository_id"]==repo and n["request"]["strand_id"]==strand
assert n["terminal"]["base_revision_id"]==pin and n["terminal"]["base_sequence"]==seq and n["terminal"]["reason"]=="NO_CHANGES"
x=get("physical-excess","status")
assert x["status"]=="LIMIT_EXCEEDED" and x.get("data") is None
print("E4_CAPACITY_ASSERTIONS complete exact_pin clean_status_diff empty_freeze verified_noop unchanged_head_and_manifest")
PYASSERT
printf 'E4_CAPACITY complete exact_entries=100000 assets=8334 physical_excess=REJECT\n'
