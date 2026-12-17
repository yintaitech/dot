#!/bin/bash
# Dedicated PG17 child in an otherwise inert, isolated CI container.
# Killing this database never targets a test's normal PostgreSQL process,
# a host PID, or an external endpoint.
set -euo pipefail
test "${DOT_E6_DURABILITY_RECOVERY:-}" = 1
test -f /.dockerenv
test "$(id -u)" = 0
test $# = 0
test -x /tmp/e64-store.test
root=/tmp/dot-e64-pg
pg=/usr/lib/postgresql/17/bin
mkdir -m 0750 "$root"
chown postgres:postgres "$root"
touch "$root/fixture-owner"
aspg() { /usr/sbin/runuser -u postgres -- "$@"; }
pgctl() { aspg "$pg/pg_ctl" -D "$root/data" -w -t 25 "$@"; }
cleanup() {
  rc=$?
  if [[ -s "$root/data/postmaster.pid" ]]; then pgctl stop -m fast || rc=1; fi
  if [[ $rc != 0 && -f "$root/postgres.log" ]]; then tail -120 "$root/postgres.log"; fi
  exit "$rc"
}
trap cleanup EXIT
aspg "$pg/initdb" -D "$root/data" --auth-local=trust --auth-host=reject --locale=C --encoding=UTF8
cat >> "$root/data/postgresql.conf" <<'CONF'
listen_addresses = ''
unix_socket_directories = '/var/run/postgresql'
fsync = on
synchronous_commit = on
full_page_writes = on
CONF
pgctl -l "$root/postgres.log" start
psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/setup.sql
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE FUNCTION public.e64_terminal_gate() RETURNS trigger LANGUAGE plpgsql AS $gate$
BEGIN
  PERFORM pg_advisory_xact_lock(640217);
  RETURN NEW;
END $gate$;
CREATE TRIGGER e64_terminal_gate BEFORE INSERT ON dot.request_results
FOR EACH ROW EXECUTE FUNCTION public.e64_terminal_gate();
SQL
DOT_E64_CRASH_CLUSTER="$root" /tmp/e64-store.test -test.v -test.timeout 5m -test.run '^TestE64AbnormalPostgresRecovery$' | tee "$root/cases.log"
for c in accepted_lost_reply inflight_uncommitted race_accept_wins race_resolve_wins race_both_uncommitted; do
  grep -F "E6_I02_ABNORMAL_PG case=$c same_cluster=true wal_replay=true" "$root/cases.log"
done
echo 'E6_I02_ABNORMAL_PG complete cases=5 same_cluster=true'
