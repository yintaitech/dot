-- Run after trusted inventory/disposition of existing names, with old
-- admissions fenced. This preflight never renames or deletes authority data.
BEGIN;
LOCK TABLE dot.strands IN ACCESS EXCLUSIVE MODE;
ALTER TABLE dot.strands ALTER COLUMN name TYPE text COLLATE "C";
ALTER TABLE dot.strands ADD CONSTRAINT strand_directory_name
 CHECK (octet_length(name) BETWEEN 1 AND 255 AND name NOT IN ('.','..','.dot','.dotignore')
        AND position('/' in name)=0 AND position(chr(92) in name)=0
        AND name !~ ('['||chr(1)||'-'||chr(31)||chr(127)||']'));
ALTER TABLE dot.strands ADD CONSTRAINT strand_scoped_name UNIQUE(repository_id,name);
CREATE TABLE dot.strand_creation_receipt (
 repository_id uuid NOT NULL REFERENCES dot.repositories(repository_id),
 owner_principal_id uuid NOT NULL REFERENCES dot.principals(principal_id),
 request_id uuid NOT NULL,
 request_digest bytea NOT NULL CHECK(octet_length(request_digest)=32),
 original_authority_binding text NOT NULL,
 proposed_strand_id uuid NOT NULL,
 name text COLLATE "C" NOT NULL CHECK(octet_length(name) BETWEEN 1 AND 255),
 outcome text NOT NULL CHECK(outcome IN ('CREATED','REJECTED')),
 genesis_revision_id uuid,
 rejected_reason text,
 PRIMARY KEY(repository_id,owner_principal_id,request_id),
 FOREIGN KEY(repository_id,proposed_strand_id,genesis_revision_id)
    REFERENCES dot.revisions(repository_id,strand_id,revision_id),
 CHECK ((outcome='CREATED' AND genesis_revision_id IS NOT NULL AND rejected_reason IS NULL)
     OR (outcome='REJECTED' AND genesis_revision_id IS NULL AND rejected_reason IS NOT NULL
         AND rejected_reason IN ('NAME_CONFLICT','STRAND_ID_CONFLICT')))
);
CREATE UNIQUE INDEX strand_creation_once ON dot.strand_creation_receipt(repository_id,proposed_strand_id) WHERE outcome='CREATED';
GRANT SELECT, INSERT ON dot.strand_creation_receipt TO dot_runtime;
COMMIT;
