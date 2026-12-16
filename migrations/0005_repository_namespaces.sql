-- Repo-Local candidate has not been deployed. Do not silently assign,
-- rename, or migrate an existing authority's repositories.
BEGIN;
LOCK TABLE dot.repositories IN ACCESS EXCLUSIVE MODE;
DO $$
BEGIN
 IF EXISTS (SELECT 1 FROM dot.repositories) THEN
  RAISE EXCEPTION 'repository namespaces require an empty catalog or an explicitly reviewed disposition';
 END IF;
END $$;
CREATE TABLE dot.namespaces (
 namespace_id uuid PRIMARY KEY,
 name text COLLATE "C" NOT NULL UNIQUE
 CHECK (octet_length(name) BETWEEN 1 AND 255 AND name NOT IN ('.','..','.dot','.dotignore')
        AND position('/' in name)=0 AND position(':' in name)=0 AND position(chr(92) in name)=0
        AND name !~ ('['||chr(1)||'-'||chr(31)||chr(127)||']'))
);
ALTER TABLE dot.repositories ADD COLUMN namespace_id uuid NOT NULL REFERENCES dot.namespaces(namespace_id);
ALTER TABLE dot.repositories ALTER COLUMN name TYPE text COLLATE "C";
ALTER TABLE dot.repositories ADD CONSTRAINT repository_directory_name
 CHECK (octet_length(name) BETWEEN 1 AND 255 AND name NOT IN ('.','..','.dot','.dotignore')
        AND position('/' in name)=0 AND position(':' in name)=0 AND position(chr(92) in name)=0
        AND name !~ ('['||chr(1)||'-'||chr(31)||chr(127)||']'));
ALTER TABLE dot.repositories ADD CONSTRAINT repository_namespace_name UNIQUE(namespace_id,name);
GRANT SELECT ON dot.namespaces TO dot_runtime,dot_bootstrap;
GRANT INSERT ON dot.namespaces TO dot_bootstrap;
COMMIT;
