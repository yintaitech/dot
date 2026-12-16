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
