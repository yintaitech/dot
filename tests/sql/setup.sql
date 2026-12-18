\set ON_ERROR_STOP on
-- Disposable PostgreSQL fixture only. Run as test cluster administrator.
CREATE ROLE dot_owner NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS;
CREATE ROLE dot_runtime NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS;
CREATE ROLE dot_bootstrap NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS;
CREATE ROLE dot_select_only NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOBYPASSRLS;
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
SELECT current_database() AS db \gset
GRANT CREATE ON DATABASE :"db" TO dot_owner;
SET ROLE dot_owner;
\ir ../../migrations/0001_authority.sql
\ir ../../migrations/0002_runtime_grants.sql
GRANT USAGE ON SCHEMA dot TO dot_select_only;
GRANT SELECT ON dot.repositories TO dot_select_only;
RESET ROLE;
SET ROLE dot_bootstrap;
BEGIN;
INSERT INTO dot.principals VALUES ('00000000-0000-4000-8000-000000000003','synthetic');
INSERT INTO dot.repositories(repository_id,name) VALUES ('00000000-0000-4000-8000-000000000001','synthetic');
INSERT INTO dot.repository_admins VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000003');
COMMIT;
RESET ROLE;

-- Exercise actual upgrade on disposable existing Admin fixture, never elevate
-- legacy Strand ACL in migration. Runtime starts only after this succeeds.
SET ROLE dot_owner;
\ir ../../migrations/0003_repository_roles.sql
\ir ../../migrations/0004_strand_names_and_creation.sql
RESET ROLE;
DO $$ BEGIN
 IF NOT EXISTS(SELECT 1 FROM dot.repository_grants WHERE repository_id='00000000-0000-4000-8000-000000000001' AND principal_id='00000000-0000-4000-8000-000000000003' AND role=3)
 OR to_regclass('dot.strand_grants') IS NOT NULL OR to_regclass('dot.repository_admins') IS NOT NULL THEN
  RAISE EXCEPTION 'repository ACL migration incomplete'; END IF;
END $$;

-- Only the disposable pre-history ACL-migration row can be rebuilt.
BEGIN;
DELETE FROM dot.repository_grants WHERE repository_id='00000000-0000-4000-8000-000000000001';
DELETE FROM dot.repositories WHERE repository_id='00000000-0000-4000-8000-000000000001';
COMMIT;
SET ROLE dot_owner;
\ir ../../migrations/0005_repository_namespaces.sql
\ir ../../migrations/0006_principal_retirement.sql
RESET ROLE;
SET ROLE dot_bootstrap;
BEGIN;
INSERT INTO dot.namespaces VALUES
 ('00000000-0000-4000-8000-0000000000f1','fixture'),
 ('00000000-0000-4000-8000-0000000000f2','other');
INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES
 ('00000000-0000-4000-8000-000000000001','synthetic','00000000-0000-4000-8000-0000000000f1');
INSERT INTO dot.repository_grants VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000003',3);
COMMIT;
RESET ROLE;

-- Check retirement on a disposable identity, including original UUID retention.
SET ROLE dot_bootstrap;
BEGIN;
DO $$
DECLARE subject uuid := '00000000-0000-4000-8000-0000000a0006';
        operator_id uuid := '00000000-0000-4000-8000-000000000003';
        repo uuid := '00000000-0000-4000-8000-000000000001';
        auditor uuid := '00000000-0000-4000-8000-0000000a0007';
BEGIN
 IF dot.retire_principal(operator_id,operator_id)<>'UNAVAILABLE' THEN
  RAISE EXCEPTION 'principal self-retirement admitted';
 END IF;
 INSERT INTO dot.principals(principal_id,display_label) VALUES(auditor,'retirement auditor');
 IF dot.retire_principal(operator_id,auditor)<>'HAS_REPOSITORY_GRANTS' THEN
  RAISE EXCEPTION 'principal with a live grant retired';
 END IF;
 INSERT INTO dot.principals(principal_id,display_label) VALUES(subject,'retirement fixture');
 IF dot.retire_principal(subject,operator_id)<>'RETIRED' THEN
  RAISE EXCEPTION 'principal retirement was not accepted';
 END IF;
 IF dot.retire_principal(subject,operator_id)<>'ALREADY_RETIRED' THEN
  RAISE EXCEPTION 'principal retirement was not idempotent';
 END IF;
 IF NOT EXISTS (
  SELECT 1 FROM dot.principals WHERE principal_id=subject AND retired_at IS NOT NULL
  AND retired_by=operator_id AND display_label='retirement fixture'
 ) THEN RAISE EXCEPTION 'principal identity and retirement provenance not retained'; END IF;
 BEGIN
  INSERT INTO dot.repository_grants VALUES(repo,subject,2);
  RAISE EXCEPTION 'grant admitted for retired Principal';
 EXCEPTION WHEN check_violation THEN NULL;
 END;
END $$;
ROLLBACK;
RESET ROLE;
