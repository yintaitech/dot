
-- Keep original Principal UUIDs for accepted history and recovery.
BEGIN;
ALTER TABLE dot.principals ADD COLUMN retired_at timestamptz;
ALTER TABLE dot.principals ADD COLUMN retired_by uuid REFERENCES dot.principals(principal_id);
ALTER TABLE dot.principals ADD CONSTRAINT principal_retirement_provenance
 CHECK ((retired_at IS NULL AND retired_by IS NULL) OR
        (retired_at IS NOT NULL AND retired_by IS NOT NULL AND retired_by <> principal_id));

-- The ordinary/bootstrap grant writers have no UPDATE privilege on Principal
-- rows. Hold a shared row lock here until their grant transaction ends.
CREATE FUNCTION dot.guard_active_grantee() RETURNS trigger
 LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
BEGIN
 PERFORM 1 FROM dot.principals WHERE principal_id = NEW.principal_id
  AND retired_at IS NULL FOR SHARE;
 IF NOT FOUND THEN
  RAISE EXCEPTION 'a repository grant requires an active Principal' USING ERRCODE = '23514';
 END IF;
 RETURN NEW;
END $$;
REVOKE ALL ON FUNCTION dot.guard_active_grantee() FROM PUBLIC;
CREATE TRIGGER active_repository_grantee
 BEFORE INSERT OR UPDATE OF principal_id, role ON dot.repository_grants
 FOR EACH ROW EXECUTE FUNCTION dot.guard_active_grantee();

-- Serialized against all grant creation; no implicit revocation or
-- last-Administrator removal. The application independently verifies the
-- current management identity and target eligibility before calling this.
CREATE FUNCTION dot.retire_principal(target uuid, actor uuid) RETURNS text
 LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog AS $$
DECLARE retired timestamptz;
BEGIN
 IF target IS NULL OR actor IS NULL OR actor = target OR NOT EXISTS (
   SELECT 1 FROM dot.principals WHERE principal_id=actor AND retired_at IS NULL
 ) THEN RETURN 'UNAVAILABLE'; END IF;
 SELECT retired_at INTO retired FROM dot.principals WHERE principal_id=target FOR UPDATE;
 IF NOT FOUND THEN RETURN 'UNAVAILABLE'; END IF;
 IF retired IS NOT NULL THEN RETURN 'ALREADY_RETIRED'; END IF;
 IF EXISTS (SELECT 1 FROM dot.repository_grants WHERE principal_id=target) THEN
  RETURN 'HAS_REPOSITORY_GRANTS';
 END IF;
 UPDATE dot.principals SET retired_at=clock_timestamp(), retired_by=actor
  WHERE principal_id=target AND retired_at IS NULL
  RETURNING retired_at INTO retired;
 IF NOT FOUND OR retired IS NULL THEN RETURN 'UNAVAILABLE'; END IF;
 RETURN 'RETIRED';
END $$;
REVOKE ALL ON FUNCTION dot.retire_principal(uuid,uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION dot.retire_principal(uuid,uuid) TO dot_bootstrap;
COMMIT;

