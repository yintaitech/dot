#!/bin/bash
# Actual authoritative catalog boundary on an isolated synthetic repo, never
# a second physical clone or part of the business customer dataset.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "${DOT_SCALE_FORMAL:-}" = 1
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
SET ROLE dot_bootstrap;
BEGIN;
INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES ('00000000-0000-4000-8aaa-000000000001','catalog-scale-boundary','00000000-0000-4000-8000-0000000000f1');
INSERT INTO dot.repository_grants VALUES ('00000000-0000-4000-8aaa-000000000001','00000000-0000-4000-8000-000000000003',3);
COMMIT;
RESET ROLE;
SET ROLE dot_runtime; BEGIN;
INSERT INTO dot.strands(repository_id,strand_id,name,head_seq)
SELECT '00000000-0000-4000-8aaa-000000000001', ('00000000-0000-4000-8aab-'||lpad(to_hex(n),12,'0'))::uuid, 'customer-'||lpad(n::text,6,'0'),0 FROM generate_series(1,200000) n;
INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest)
SELECT repository_id,strand_id,0,rev,0,sha256(convert_to('DOT-REVISION-CHANGES-V2','UTF8')||decode('00','hex')||uuid_send(repository_id)||uuid_send(strand_id)||uuid_send(rev)||decode(repeat('00',17),'hex'))
FROM (SELECT repository_id,strand_id,replace(strand_id::text,'-8aab-','-8aac-')::uuid rev FROM dot.strands WHERE repository_id='00000000-0000-4000-8aaa-000000000001') AS s;
COMMIT; RESET ROLE;
SQL
DOT_SCALE_CATALOG_BOUNDARY=200000 /fixture/ssh.test -test.v -test.run '^TestOpenSSHRepositoryCatalogScale$' | tee /fixture/scale-repo/catalog-200000.log
grep -F -- '--- PASS: TestOpenSSHRepositoryCatalogScale' /fixture/scale-repo/catalog-200000.log
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
SET ROLE dot_runtime; BEGIN;
INSERT INTO dot.strands(repository_id,strand_id,name,head_seq)
VALUES ('00000000-0000-4000-8aaa-000000000001','00000000-0000-4000-8aab-000000030d41','customer-200001',0);
INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest)
SELECT repository_id,strand_id,0,rev,0,sha256(convert_to('DOT-REVISION-CHANGES-V2','UTF8')||decode('00','hex')||uuid_send(repository_id)||uuid_send(strand_id)||uuid_send(rev)||decode(repeat('00',17),'hex'))
FROM (SELECT '00000000-0000-4000-8aaa-000000000001'::uuid repository_id,'00000000-0000-4000-8aab-000000030d41'::uuid strand_id,'00000000-0000-4000-8aac-000000030d41'::uuid rev) x;
COMMIT; RESET ROLE;
SQL
DOT_SCALE_CATALOG_BOUNDARY=200001 /fixture/ssh.test -test.v -test.run '^TestOpenSSHRepositoryCatalogScale$' | tee /fixture/scale-repo/catalog-200001.log
grep -F -- '--- PASS: TestOpenSSHRepositoryCatalogScale' /fixture/scale-repo/catalog-200001.log
echo 'SCALE_CATALOG_BOUNDARY complete'

# Actual 512 MiB logical batch cap with negligible incremental content bytes.
PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/scale/high_reuse_fixture.py | psql -X -U postgres -v ON_ERROR_STOP=1
DOT_SCALE_FORMAL=1 /fixture/ssh.test -test.v -test.run '^TestOpenSSHScaleHighReuse$' | tee /fixture/scale-repo/high-reuse.log
grep -F -- '--- PASS: TestOpenSSHScaleHighReuse' /fixture/scale-repo/high-reuse.log
