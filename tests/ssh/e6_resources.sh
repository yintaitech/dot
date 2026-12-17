#!/bin/bash
# Only the opt-in disposable E6.3 Linux container with the two loop-mounted
# test volumes and independent pinned-history oracle from the workflow.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_E6_RESOURCE_BOUNDARIES:-}" = 1
test -f /.dockerenv
test "$(id -u)" = 0
source /src/tests/ssh/repo_fixture_helpers.sh

out=/fixture/e63-evidence
mkdir -m 0700 "$out"
fixture_add /client-fs/work/e63-descriptor-repo e63-descriptor > /fixture/e63-descriptor-add.json
/fixture/ssh.test -test.v -test.run '^TestOpenSSHE63LargeLegalDescriptor$' | tee "$out/descriptor.log"
grep -E 'E6_L15_REAL_DESCRIPTOR complete bytes=[0-9]+ paths=1000 explicit_pin=true every_asset_verified=true' "$out/descriptor.log"
scope=$(python3 -c 'import json; print(json.load(open("/fixture/e63-descriptor-add.json"))["scope"]["strand_id"])')
test "$(psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT count(*) FROM dot.asset_versions WHERE strand_id='$scope' AND seq=1")" = 1000

# Observe exact authoritative rows for the independently seeded spool fixture
# without copying its large Message bytes repeatedly; hash the raw bytes.
spool_scope=$(python3 -c 'import json; print(json.load(open("/fixture/e63-log-oracle.json"))["strand"])')
spool_oracle() {
  local table
  for table in strands revisions request_results assets asset_versions contents; do
    psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT count(*),md5(coalesce(string_agg(md5(to_jsonb(t)::text),'' ORDER BY md5(to_jsonb(t)::text)),'')) FROM dot.$table t WHERE strand_id='$spool_scope'"
  done
}
spool_oracle >"$out/spool-before"
/fixture/ssh.test -test.v -test.run '^TestOpenSSHE63PhysicalSpoolAndStage$' -test.timeout 7m | tee "$out/spool.log"
grep -F 'E6_L17_L19_PHYSICAL_SPOOL complete exact=536870912 excess=536870913 authority_allocated=true client_allocated=true oracle_hash=true no_partial=true spool_reclaimed=true' "$out/spool.log"
spool_oracle >"$out/spool-after"
cmp "$out/spool-before" "$out/spool-after"
echo 'E6_L17_L19_AUTHORITY_ROWS unchanged=true'

# Real mount crossing on a known loop volume, as the ordinary Unix editor.
cross=/client-fs/work/e6-enospc-blocks/e63-mounted-control
same=/client-fs/work/e63-mounted-control
( set -o noclobber; printf 'e63 cross mount witness\n' >"$cross"; printf 'e63 same mount witness\n' >"$same"; )
chmod 0644 "$cross" "$same"
install -m 0755 /fixture/e63-workspace.test /opt/dot/bin/e63-workspace.test
runuser -u dotfixture -- env DOT_E3_SSH_FIXTURE=1 DOT_E6_ENOSPC_FIXTURE=1 /opt/dot/bin/e63-workspace.test \
  -test.v -test.run '^TestE63ActualExt4MountCrossing$' | tee "$out/mount.log"
grep -F 'E6_L01_EXT4_MOUNT_CROSSING complete distinct_mount_ids=true unprivileged=true same_mount_control=true cross_mount_exdev=true' "$out/mount.log"
rm -- "$cross" "$same" /opt/dot/bin/e63-workspace.test

install -m 0755 /fixture/faultproxy /opt/dot/bin/faultproxy
DOT_E6_ENOSPC_FIXTURE=1 PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e6_enospc.py | tee "$out/enospc.log"
rm -- /opt/dot/bin/faultproxy
for case in BLOCKS INODES; do
  grep -Fx "E6_ENOSPC_$case complete real_ext4=true no_false_ready=true original_key=true exact_rows=true local_bytes_preserved=true" "$out/enospc.log"
done
PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e6_projected_update.py | tee "$out/projected-update.log"
grep -Fx 'E6_W01_L09_PROJECTED_UPDATE complete exact=100000 excess=100001 exact_retry=true ignored_and_untracked_preserved=true no_partial_publication=true selected_base_unchanged=true exact_authority_rows=true' "$out/projected-update.log"
echo 'E6_RESOURCE_FIXTURE complete'
