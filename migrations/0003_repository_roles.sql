-- Repository-level ACL only. Apply with authority admission closed and all
-- old sessions fenced. Never silently elevate a legacy Strand grant.
BEGIN;
LOCK TABLE dot.repository_admins, dot.strand_grants IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
 IF EXISTS (SELECT 1 FROM dot.strand_grants) THEN
  RAISE EXCEPTION 'legacy Strand grants require explicit disposition before repository-role migration';
 END IF;
END $$;
CREATE TABLE dot.repository_grants (
 repository_id uuid NOT NULL REFERENCES dot.repositories(repository_id),
 principal_id uuid NOT NULL REFERENCES dot.principals(principal_id),
 role smallint NOT NULL CHECK (role IN (2,3)),
 PRIMARY KEY(repository_id,principal_id)
);
CREATE INDEX repository_grants_principal_idx ON dot.repository_grants(principal_id,repository_id);
INSERT INTO dot.repository_grants(repository_id,principal_id,role)
 SELECT repository_id,principal_id,3 FROM dot.repository_admins;
DROP TABLE dot.strand_grants;
DROP TABLE dot.repository_admins;
GRANT SELECT, INSERT, DELETE ON dot.repository_grants TO dot_runtime;
GRANT UPDATE(role) ON dot.repository_grants TO dot_runtime;
GRANT SELECT, INSERT ON dot.repository_grants TO dot_bootstrap;
COMMIT;
