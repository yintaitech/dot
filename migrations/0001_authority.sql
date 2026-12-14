-- DD-01 V0.4. Execute as the dedicated, non-runtime schema owner in a
-- new dedicated database. Migration is explicit, atomic and one-time.
BEGIN;
CREATE SCHEMA dot;
REVOKE ALL ON SCHEMA dot FROM PUBLIC;
SET LOCAL search_path = dot, pg_catalog;
CREATE TABLE principals (
 principal_id uuid PRIMARY KEY, display_label text NOT NULL
);
CREATE TABLE repositories (
 repository_id uuid PRIMARY KEY, name text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
 lock_guard boolean NOT NULL DEFAULT TRUE CHECK (lock_guard IS TRUE)
);
CREATE TABLE repository_admins (
 repository_id uuid NOT NULL REFERENCES repositories(repository_id),
 principal_id uuid NOT NULL REFERENCES principals(principal_id),
 PRIMARY KEY(repository_id,principal_id)
);
CREATE TABLE strands (
 repository_id uuid NOT NULL REFERENCES repositories(repository_id),
 strand_id uuid NOT NULL, name text NOT NULL, head_seq bigint NOT NULL CHECK(head_seq>=0),
 created_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(repository_id,strand_id)
);
CREATE TABLE strand_grants (
 repository_id uuid NOT NULL, strand_id uuid NOT NULL,
 principal_id uuid NOT NULL REFERENCES principals(principal_id),
 role smallint NOT NULL CHECK(role IN (1,2,3)),
 PRIMARY KEY(repository_id,strand_id,principal_id),
 FOREIGN KEY(repository_id,strand_id) REFERENCES strands(repository_id,strand_id)
);
CREATE TABLE revisions (
 repository_id uuid NOT NULL, strand_id uuid NOT NULL, seq bigint NOT NULL CHECK(seq>=0),
 revision_id uuid NOT NULL, base_seq bigint, transaction_id uuid,
 owner_principal_id uuid REFERENCES principals(principal_id), request_id uuid,
 metadata bytea, accepted_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
 change_count bigint NOT NULL CHECK(change_count>=0),
 change_digest bytea NOT NULL CHECK(octet_length(change_digest)=32),
 PRIMARY KEY(repository_id,strand_id,seq),
 UNIQUE(repository_id,strand_id,revision_id),
 UNIQUE(repository_id,strand_id,transaction_id),
 UNIQUE(repository_id,strand_id,owner_principal_id,request_id),
 UNIQUE(repository_id,strand_id,seq,owner_principal_id,request_id),
 FOREIGN KEY(repository_id,strand_id) REFERENCES strands(repository_id,strand_id),
 FOREIGN KEY(repository_id,strand_id,base_seq) REFERENCES revisions(repository_id,strand_id,seq),
 CHECK((seq=0 AND base_seq IS NULL AND transaction_id IS NULL AND owner_principal_id IS NULL AND request_id IS NULL AND metadata IS NULL AND change_count=0)
 OR (seq>0 AND base_seq IS NOT NULL AND base_seq=seq-1 AND transaction_id IS NOT NULL AND owner_principal_id IS NOT NULL AND request_id IS NOT NULL AND change_count>0))
);
ALTER TABLE strands ADD FOREIGN KEY(repository_id,strand_id,head_seq)
 REFERENCES revisions(repository_id,strand_id,seq) DEFERRABLE INITIALLY DEFERRED;
CREATE TABLE assets (
 repository_id uuid NOT NULL, strand_id uuid NOT NULL, asset_id uuid NOT NULL,
 path text COLLATE "C" NOT NULL, created_seq bigint NOT NULL CHECK(created_seq>0),
 PRIMARY KEY(repository_id,strand_id,asset_id),
 FOREIGN KEY(repository_id,strand_id) REFERENCES strands(repository_id,strand_id),
 FOREIGN KEY(repository_id,strand_id,created_seq) REFERENCES revisions(repository_id,strand_id,seq)
);
CREATE TABLE contents (
 repository_id uuid NOT NULL, strand_id uuid NOT NULL, digest bytea NOT NULL CHECK(octet_length(digest)=32),
 byte_length bigint NOT NULL CHECK(byte_length>=0), bytes bytea NOT NULL,
 PRIMARY KEY(repository_id,strand_id,digest),
 FOREIGN KEY(repository_id,strand_id) REFERENCES strands(repository_id,strand_id),
 CHECK(byte_length=octet_length(bytes))
);
CREATE TABLE asset_versions (
 repository_id uuid NOT NULL, strand_id uuid NOT NULL, asset_id uuid NOT NULL,
 seq bigint NOT NULL CHECK(seq>0), version_id uuid NOT NULL,
 kind smallint NOT NULL, digest bytea,
 PRIMARY KEY(repository_id,strand_id,asset_id,seq),
 UNIQUE(repository_id,strand_id,version_id),
 FOREIGN KEY(repository_id,strand_id,asset_id) REFERENCES assets(repository_id,strand_id,asset_id),
 FOREIGN KEY(repository_id,strand_id,seq) REFERENCES revisions(repository_id,strand_id,seq),
 FOREIGN KEY(repository_id,strand_id,digest) REFERENCES contents(repository_id,strand_id,digest),
 CHECK((kind=1 AND digest IS NOT NULL AND octet_length(digest)=32) OR (kind=2 AND digest IS NULL))
);
-- Storage enum 1=ACCEPTED, 2=NOT_ACCEPTED. Cross-row status, exact
-- commitment and complete history assertions remain service obligations.
CREATE TABLE request_results (
 repository_id uuid NOT NULL, strand_id uuid NOT NULL,
 owner_principal_id uuid NOT NULL REFERENCES principals(principal_id), request_id uuid NOT NULL,
 outcome smallint NOT NULL, reason text NOT NULL,
 input_digest bytea CHECK(input_digest IS NULL OR octet_length(input_digest)=32),
 base_seq bigint, accepted_seq bigint,
 decided_by uuid NOT NULL REFERENCES principals(principal_id),
 decided_at timestamptz NOT NULL DEFAULT CURRENT_TIMESTAMP,
 PRIMARY KEY(repository_id,strand_id,owner_principal_id,request_id),
 UNIQUE(repository_id,strand_id,accepted_seq),
 FOREIGN KEY(repository_id,strand_id) REFERENCES strands(repository_id,strand_id),
 FOREIGN KEY(repository_id,strand_id,base_seq) REFERENCES revisions(repository_id,strand_id,seq),
 FOREIGN KEY(repository_id,strand_id,accepted_seq,owner_principal_id,request_id)
  REFERENCES revisions(repository_id,strand_id,seq,owner_principal_id,request_id) DEFERRABLE INITIALLY DEFERRED,
 CHECK((outcome=1 AND input_digest IS NOT NULL AND base_seq IS NOT NULL AND base_seq>=0
  AND accepted_seq IS NOT NULL AND accepted_seq>0 AND accepted_seq-1=base_seq AND decided_by=owner_principal_id)
 OR (outcome=2 AND accepted_seq IS NULL AND
  (input_digest IS NOT NULL OR (reason='RESOLVED' AND base_seq IS NULL))))
);
ALTER TABLE revisions ADD FOREIGN KEY(repository_id,strand_id,owner_principal_id,request_id)
 REFERENCES request_results(repository_id,strand_id,owner_principal_id,request_id)
 DEFERRABLE INITIALLY DEFERRED;
CREATE INDEX asset_versions_revision_idx ON asset_versions(repository_id,strand_id,seq,asset_id);
CREATE INDEX assets_path_idx ON assets(repository_id,strand_id,path);
CREATE INDEX strand_grants_principal_idx ON strand_grants(principal_id,repository_id,strand_id);
CREATE INDEX repository_admins_principal_idx ON repository_admins(principal_id,repository_id);
REVOKE ALL ON ALL TABLES IN SCHEMA dot FROM PUBLIC;
COMMIT;
