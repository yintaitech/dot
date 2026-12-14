-- Roles dot_runtime and dot_bootstrap must already exist as independent,
-- restricted nonowners. Operator verifies role memberships/database access.
BEGIN;
REVOKE ALL ON SCHEMA dot FROM dot_runtime, dot_bootstrap;
REVOKE ALL ON ALL TABLES IN SCHEMA dot FROM dot_runtime, dot_bootstrap;
GRANT USAGE ON SCHEMA dot TO dot_runtime, dot_bootstrap;
GRANT SELECT ON ALL TABLES IN SCHEMA dot TO dot_runtime;
GRANT INSERT ON dot.strands, dot.revisions, dot.assets, dot.asset_versions,
 dot.contents, dot.request_results, dot.repository_admins, dot.strand_grants TO dot_runtime;
GRANT DELETE ON dot.repository_admins, dot.strand_grants TO dot_runtime;
GRANT UPDATE(lock_guard) ON dot.repositories TO dot_runtime;
GRANT UPDATE(head_seq) ON dot.strands TO dot_runtime;
GRANT UPDATE(role) ON dot.strand_grants TO dot_runtime;
GRANT SELECT ON dot.principals, dot.repositories, dot.repository_admins TO dot_bootstrap;
GRANT INSERT ON dot.principals, dot.repositories, dot.repository_admins TO dot_bootstrap;
COMMIT;
