\set ON_ERROR_STOP on
-- Session must belong to isolated cluster administrator; SET ROLE exercises
-- effective grants as nonowner. No production invocation.
SET ROLE dot_select_only;
DO $$ BEGIN
 BEGIN
  PERFORM 1 FROM dot.repositories FOR SHARE;
  RAISE EXCEPTION 'SELECT-only unexpectedly acquired SHARE lock';
 EXCEPTION WHEN insufficient_privilege THEN NULL; END;
 BEGIN
  PERFORM 1 FROM dot.repositories FOR UPDATE;
  RAISE EXCEPTION 'SELECT-only unexpectedly acquired UPDATE lock';
 EXCEPTION WHEN insufficient_privilege THEN NULL; END;
END $$;
RESET ROLE;
SET ROLE dot_runtime;
BEGIN;
SELECT repository_id FROM dot.repositories FOR SHARE;
COMMIT;
BEGIN;
SELECT repository_id FROM dot.repositories FOR UPDATE;
COMMIT;
BEGIN;
SELECT repository_id FROM dot.repositories FOR UPDATE;
INSERT INTO dot.strands(repository_id,strand_id,name,head_seq)
 VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002','fixture',0);
INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest)
 VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000002',0,'00000000-0000-4000-8000-000000000005',0,decode('600eec6d85ba38cbbc420997f2f22f2e9f8330c5f06021dd36b74c7321360578','hex'));
COMMIT;
BEGIN;
SELECT strand_id FROM dot.strands FOR SHARE;
COMMIT;
BEGIN;
SELECT repository_id FROM dot.repositories FOR UPDATE;
SELECT strand_id FROM dot.strands FOR UPDATE;
UPDATE dot.strands SET head_seq=0;
UPDATE dot.repository_grants SET role=2;
DELETE FROM dot.repository_grants;
INSERT INTO dot.repository_grants VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000003',3);
DO $$ BEGIN
 BEGIN
  UPDATE dot.repository_grants SET role=1;
  RAISE EXCEPTION 'legacy role accepted';
 EXCEPTION WHEN check_violation THEN NULL; END;
END $$;
ROLLBACK;
DO $$ DECLARE tab text; BEGIN
 BEGIN
  UPDATE dot.repositories SET name='forbidden';
  RAISE EXCEPTION 'repository rename allowed';
 EXCEPTION WHEN insufficient_privilege THEN NULL; END;
 BEGIN
  UPDATE dot.repositories SET lock_guard=false;
  RAISE EXCEPTION 'guard changed';
 EXCEPTION WHEN check_violation THEN NULL; END;
 BEGIN
  UPDATE dot.repositories SET lock_guard=NULL;
  RAISE EXCEPTION 'guard null';
 EXCEPTION WHEN not_null_violation THEN NULL; END;
 FOREACH tab IN ARRAY ARRAY['revisions','contents','assets','asset_versions','request_results'] LOOP
  IF has_table_privilege(current_user,'dot.'||tab,'UPDATE') OR has_any_column_privilege(current_user,'dot.'||tab,'UPDATE') OR has_table_privilege(current_user,'dot.'||tab,'DELETE') THEN
   RAISE EXCEPTION 'history mutation grants on %',tab;
  END IF;
  BEGIN
   EXECUTE format('DELETE FROM dot.%I',tab);
   RAISE EXCEPTION 'history delete allowed on %',tab;
  EXCEPTION WHEN insufficient_privilege THEN NULL; END;
 END LOOP;
 IF has_schema_privilege(current_user,'dot','CREATE') OR has_table_privilege(current_user,'dot.principals','INSERT') OR has_table_privilege(current_user,'dot.repositories','INSERT') THEN
  RAISE EXCEPTION 'runtime excessive privileges';
 END IF;
END $$;
RESET ROLE;
SELECT 'E0 SQL privilege smoke checks passed' AS result;
