# E0 SQL tests

Run only on a fresh disposable PostgreSQL 17 cluster as its test administrator:
```sh
psql -X -v ON_ERROR_STOP=1 -f tests/sql/setup.sql
psql -X -v ON_ERROR_STOP=1 -f tests/sql/privileges.sql
```
The roles are NOLOGIN fixture roles and tests SET ROLE. Production role provisioning,
TLS/RDS privilege validation and actual authorized service transactions remain later
work. SQL constraints do not implement the DD-01 cross-row acceptance assertions.
No script is a production migration runner or authorizes a live migration.
