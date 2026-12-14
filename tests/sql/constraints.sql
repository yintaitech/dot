\set ON_ERROR_STOP on
-- Only after setup.sql and privileges.sql, in a disposable database.
SET ROLE dot_runtime;
BEGIN;
INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest)
 VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002',1,'00000000-0000-4000-8000-000000000006',0,'00000000-0000-4000-8000-000000000007','00000000-0000-4000-8000-000000000003','00000000-0000-4000-8000-000000000004',decode('444f542d434f4d4d49542d4d455441444154412d5631000000000000000006e4bfaee694b900','hex'),1,decode('4ca9aa684cbebaf90d87bc45fed1b59457d669ce66f6311e7bfb01bf69ae0889','hex'));
INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by)
 VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002','00000000-0000-4000-8000-000000000003','00000000-0000-4000-8000-000000000004',1,'ACCEPTED',decode('d1b45f641c3f504d14328c56f298d2746c2fd702f5afbdbc82e8924aece9ebe4','hex'),0,1,'00000000-0000-4000-8000-000000000003');
INSERT INTO dot.assets VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002','00000000-0000-4000-8000-000000000008','facts.md',1);
INSERT INTO dot.contents VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002',decode('5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03','hex'),6,decode('68656c6c6f0a','hex'));
INSERT INTO dot.asset_versions VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002','00000000-0000-4000-8000-000000000008',1,'00000000-0000-4000-8000-000000000009',1,decode('5891b5b522d5df086d0ff0b110fbd9d21bb4fc7163af34d08286a2e846f6be03','hex'));
UPDATE dot.strands SET head_seq=1;
COMMIT;
DO $$ BEGIN
 IF (SELECT count(*) FROM dot.revisions)<>2 OR
    (SELECT count(*) FROM dot.request_results WHERE outcome=1)<>1 OR
    (SELECT count(*) FROM dot.asset_versions)<>1 OR
    (SELECT head_seq FROM dot.strands)<>1 THEN
  RAISE EXCEPTION 'fixture did not commit exact rows';
 END IF;
 BEGIN
  UPDATE dot.revisions SET metadata=NULL WHERE seq=1;
  RAISE EXCEPTION 'immutable update allowed';
 EXCEPTION WHEN insufficient_privilege THEN NULL; END;
 BEGIN
  INSERT INTO dot.contents SELECT repository_id,strand_id,decode(repeat('00',32),'hex'),7,bytes FROM dot.contents;
  RAISE EXCEPTION 'length mismatch allowed';
 EXCEPTION WHEN check_violation THEN NULL; END;
 BEGIN
  INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,decided_by)
   SELECT repository_id,strand_id,owner_principal_id,'00000000-0000-4000-8000-000000000010',1,'ACCEPTED',owner_principal_id FROM dot.request_results;
  RAISE EXCEPTION 'accepted without binding allowed';
 EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
RESET ROLE;
SELECT 'E0 SQL constraint smoke checks passed' AS result;
