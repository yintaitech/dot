#!/bin/bash
# Runs ONLY inside a disposable container with loopback networking.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
test -x /usr/sbin/sshd
test -x /fixture/dot
test -x /fixture/ssh.test
case "${1:-}" in
prepare)
install -d -m 0755 /run/sshd /opt/dot/bin /var/lib/dot /etc/dot
install -m 0755 /fixture/dot /opt/dot/bin/dot
useradd -M -d /nonexistent -s /bin/sh dotfixture
# Unlock the disposable account without enabling password authentication.
usermod -p '*' dotfixture
uid=$(id -u dotfixture)
gid=$(id -g dotfixture)
install -d -m 0700 -o "$uid" -g "$gid" /var/lib/dot/spool
ssh-keygen -q -t ed25519 -N '' -f /fixture/host
ssh-keygen -q -t ed25519 -N '' -f /fixture/client
printf 'restrict,command="/opt/dot/bin/dot serve --principal 00000000-0000-4000-8000-000000000003" %s\n' "$(cat /fixture/client.pub)" > /etc/dot/authorized_keys
chmod 0644 /etc/dot/authorized_keys
cat > /fixture/sshd_config <<'EOF'
Port 2222
ListenAddress 127.0.0.1
HostKey /fixture/host
AuthorizedKeysFile /etc/dot/authorized_keys
StrictModes yes
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
PermitRootLogin no
AllowUsers dotfixture
DisableForwarding yes
PermitTTY no
PermitUserEnvironment no
PermitUserRC no
UsePAM no
PidFile /fixture/sshd.pid
EOF
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=dot-fixture-ca -keyout /fixture/ca.key -out /etc/dot/rds-ca.pem >/dev/null 2>&1
openssl req -newkey rsa:2048 -nodes -subj /CN=127.0.0.1 -keyout /fixture/pg.key -out /fixture/pg.csr >/dev/null 2>&1
printf 'subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\n' > /fixture/pg.ext
openssl x509 -req -days 1 -in /fixture/pg.csr -CA /etc/dot/rds-ca.pem -CAkey /fixture/ca.key -CAcreateserial -extfile /fixture/pg.ext -out /fixture/pg.crt >/dev/null 2>&1
install -m 0600 -o postgres /fixture/pg.key /var/lib/postgresql/data/server.key
install -m 0644 -o postgres /fixture/pg.crt /var/lib/postgresql/data/server.crt
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE dot_fixture_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-test-only';
GRANT dot_runtime TO dot_fixture_login;
CREATE ROLE dot_fixture_bootstrap LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-bootstrap-only';
GRANT dot_bootstrap TO dot_fixture_bootstrap;
ALTER SYSTEM SET ssl = 'on';
ALTER SYSTEM SET ssl_cert_file = 'server.crt';
ALTER SYSTEM SET ssl_key_file = 'server.key';
ALTER SYSTEM SET log_connections = 'on';
ALTER SYSTEM SET log_disconnections = 'on';
ALTER SYSTEM SET log_error_verbosity = 'verbose';
SQL
# Place a password-only TLS rule ahead of the fixture's permissive rules.
{ printf 'hostssl postgres dot_fixture_login 127.0.0.1/32 scram-sha-256\nhostnossl postgres dot_fixture_login 127.0.0.1/32 reject\nhostssl postgres dot_fixture_bootstrap 127.0.0.1/32 scram-sha-256\nhostnossl postgres dot_fixture_bootstrap 127.0.0.1/32 reject\n'; cat /var/lib/postgresql/data/pg_hba.conf; } > /fixture/hba
install -m 0600 -o postgres /fixture/hba /var/lib/postgresql/data/pg_hba.conf
hash=$(awk '{print $2}' /fixture/host.pub | base64 -d | sha256sum | cut -d' ' -f1)
printf '{"enabled":true,"authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","host_key_sha256":"%s","runtime_uid":%s,"database_url":"postgresql://dot_fixture_login:disposable-test-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}\n' "$hash" "$uid" > /etc/dot/authority.json
chown root:"$gid" /etc/dot/authority.json
chmod 0640 /etc/dot/authority.json
  # The workflow restarts this disposable container once, so the final
  # postmaster and all backends start with the configured TLS context.
  exit 0
  ;;
tls-probe|run|e4|scale|repo-local|repo-local-calibration|e5-recovery|e5-restart-seed|e5-restart-verify)
  ;;
*)
  exit 2
  ;;
esac
# These two independent libpq connections precede all Go/SSH operations.
# A backend crash or TLS downgrade is a failure, not a retryable test.
for probe in 1 2; do
  PGPASSWORD=disposable-test-only psql 'postgresql://dot_fixture_login@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem' -X -v ON_ERROR_STOP=1 -Atc 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()' | grep -qx t
  psql -X -U postgres -v ON_ERROR_STOP=1 -Atc 'SELECT NOT pg_is_in_recovery()' | grep -qx t
done
echo 'INDEPENDENT_TLS_PROBES complete'
if [ "$1" = tls-probe ]; then
  /fixture/store.test -test.v -test.run '^TestPostgresTLSLifecycle$' | tee /fixture/tls-probe.log
  grep -F -- '--- PASS: TestPostgresTLSLifecycle' /fixture/tls-probe.log
  psql -X -U postgres -v ON_ERROR_STOP=1 -Atc 'SELECT NOT pg_is_in_recovery()' | grep -qx t
  echo 'DIRECT_PGX_TLS_PROBES complete'
  exit 0
fi
# PostgreSQL must not be the PID namespace's orphan reaper. In earlier
# runs a different PID than the authenticated backend exited with sshd-like
# status 255/141 and triggered postmaster recovery.
init_name=$(cat /proc/1/comm)
pg_pid=$(head -n 1 /var/lib/postgresql/data/postmaster.pid)
test "$pg_pid" != 1
printf 'fixture init=%s postmaster_pid=%s\n' "$init_name" "$pg_pid"
/usr/sbin/sshd -t -f /fixture/sshd_config
/usr/sbin/sshd -D -f /fixture/sshd_config -E /fixture/sshd.log &
sshd_pid=$!
trap 'kill "$sshd_pid" 2>/dev/null || true; wait "$sshd_pid" 2>/dev/null || true' EXIT
for i in $(seq 1 50); do
  kill -0 "$sshd_pid"
  if grep -q 'Server listening on 127.0.0.1 port 2222' /fixture/sshd.log; then break; fi
  sleep 0.1
done
grep -q 'Server listening on 127.0.0.1 port 2222' /fixture/sshd.log
if [ "$1" = e5-restart-seed ] || [ "$1" = e5-restart-verify ]; then
  bash /src/tests/ssh/e5_pg_restart_fixture.sh "${1#e5-restart-}"
  exit 0
fi
if [ "$1" = e5-recovery ]; then
  bash /src/tests/ssh/e5_recovery_fixture.sh
  exit 0
fi
if [ "$1" = repo-local ]; then
  bash /src/tests/ssh/repo_local_fixture.sh
  exit 0
fi
if [ "$1" = repo-local-calibration ]; then
  bash /src/tests/scale/repo_local_client_setup.sh
  PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/scale/repo_local_calibration.py "${DOT_SCALE_MEMBERS:?}"
  exit 0
fi
if [ "$1" = scale ]; then
  bash /src/tests/scale/client_setup.sh
  PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/scale/repo_trial.py "${DOT_SCALE_MEMBERS:?}"
  if [ "${DOT_SCALE_FORMAL:-}" = 1 ];then bash /src/tests/scale/catalog_boundary.sh;fi
  exit 0
fi
/fixture/ssh.test -test.v -test.run '^TestOpenSSH(Log|Snapshot)Fixture$'
if [ "$1" = run ]; then
  bash /src/tests/ssh/repo_local_fixture.sh
  # E5.3C only uses existing isolated PG/SSH/Repository-local fixture.
  PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e5_identity_caller.py | tee /fixture/e5-identity.log
  grep -Fx 'E5C_IDENTITY_FIXTURE complete M01=pass M02=pass M03=pass' /fixture/e5-identity.log
  PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e5_cli_contract.py | tee /fixture/e5-cli-contract.log
  grep -Fx 'E5C_CLI_CONTRACT complete' /fixture/e5-cli-contract.log
  grep -Fx 'E6_Q01_SINGLE_STRAND complete same_repository_rejected=true cross_repository_rejected=true exact_rows=true no_pending=true single_strand_two_assets=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_INCOMPATIBLE_PEER actual_client=true protocol=2 exit=3 no_protected_output=true exact_rows=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_CORRUPT_PENDING exit=6 no_terminal=true state_retained=true exact_rows=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_REJECTED_FINALIZE exit=7 original_rejection_retained=true recovered=true exact_rows=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_ADD_PUBLICATION exit=7 verified_created=true exact_genesis_replayed=true exact_rows=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_READ_IDLE exit=8 no_partial_output=true exact_rows=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_BINDING_MISMATCH exit=9 pending_retained=true exact_original_receipt=true exact_rows=true' /fixture/e5-cli-contract.log
  grep -Fx 'E6_A06_BINDING_PENDING_RECOVERY result_exit=9 resolve_exit=9 no_terminal=true fresh_commit_blocked=true local_bytes_unchanged=true exact_original_receipt=true exact_rows=true' /fixture/e5-cli-contract.log
  PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e5_file_path_metadata_boundaries.py | tee /fixture/e5-file-path-metadata.log
  grep -Fx 'E5D_FILE_PATH_METADATA complete' /fixture/e5-file-path-metadata.log
fi
bash /src/tests/ssh/checkout_fixture.sh
if [ "$1" = run ]; then bash /src/tests/ssh/principal_fixture.sh; fi
if [ "$1" = e4 ]; then
  case "${DOT_E4_PROFILE:-}" in
    base|base-tail|cardinality|capacity|history|diagnostic|wire) ;;
    *) echo 'invalid E4 profile' >&2; exit 2 ;;
  esac
  install -d -m 0700 -o "$(id -u dotfixture)" -g "$(id -g dotfixture)" /var/lib/dot/e4-metrics
  if [ "$DOT_E4_PROFILE" = capacity ]; then
    bash /src/tests/ssh/e4_capacity.sh | tee /fixture/e4-capacity.log
  elif [ "$DOT_E4_PROFILE" = history ]; then
    python3 /src/tests/ssh/e4_history.py full | tee /fixture/e4-history.log
    grep -Fx "E4_HISTORY_FULL complete revisions=100000" /fixture/e4-history.log
    echo "E4_HISTORY complete"
  elif [ "$DOT_E4_PROFILE" = diagnostic ]; then
    python3 /src/tests/ssh/e4_query_diagnostic.py | tee /fixture/e4-diagnostic.log
  else
    python3 /src/tests/ssh/e4_caller.py "$DOT_E4_PROFILE" | tee "/fixture/e4-$DOT_E4_PROFILE.log"
  fi
  exit 0
fi
python3 /src/tests/ssh/permission_caller.py | tee /fixture/permission-caller.log
for case in P01 P02 P03 P04 P05 P06 P07_SNAPSHOT P08 P09 P10; do
  grep -Fx "PERMISSION_${case} complete" /fixture/permission-caller.log
done
grep -Fx 'E6_T07_T08_AUTHENTICATED_OWNERS complete same_id_distinct_owners=true known_absent_denials_match=true exact_rows=true' /fixture/permission-caller.log
grep -Fx 'WIRE_READ_REQUEST_MATRIX complete cases=24 positive_controls=3' /fixture/permission-caller.log
test "$(grep -c '^WIRE_READ_REQUEST_REJECTED ' /fixture/permission-caller.log)" = 24
grep -Fx 'P07_SSH_READ_MATRIX complete boundaries=12 positive_controls=3' /fixture/permission-caller.log
test "$(grep -c '^P07_SSH_READ_BOUNDARY ' /fixture/permission-caller.log)" = 12
test "$(grep -c '^P07_SSH_READ_CONTROL ' /fixture/permission-caller.log)" = 3
# A separately enrolled fixture Principal may commit on this repository
# without sharing the original Principal's request namespace.
wire_repo=00000000-0000-4000-8000-000000000001
wire_other=00000000-0000-4000-8000-0000000000e2
runuser -u dotfixture -- /opt/dot/bin/dot admin grant --remote fixture --repository "$wire_repo" --principal "$wire_other" --role operator --format json >/fixture/wire-other-grant.json
/fixture/ssh.test -test.v -test.run '^TestOpenSSHCommitFixture$' | tee /fixture/commit-wire.log
grep -F -- '--- PASS: TestOpenSSHCommitFixture' /fixture/commit-wire.log
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE strand_id='00000000-0000-4000-8000-0000000000a3'")" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND bytes=decode('00ff020a','hex')")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND outcome=1")" = 3
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND outcome=2 AND reason='RESOLVED'")" = 1
grep -F 'E6_T07_AUTHENTICATED_ACCEPT complete same_request_two_owners=true exact_receipts=true old_replay_after_head=true' /fixture/commit-wire.log
test "$(psql -X -U postgres -Atc "SELECT string_agg(accepted_seq::text,',' ORDER BY accepted_seq) FROM dot.request_results WHERE repository_id='$wire_repo' AND strand_id='00000000-0000-4000-8000-0000000000a3' AND request_id='00000000-0000-4000-8000-0000000000c1' AND outcome=1")" = '1,3'
test "$(psql -X -U postgres -Atc "SELECT owner_principal_id FROM dot.request_results WHERE repository_id='$wire_repo' AND strand_id='00000000-0000-4000-8000-0000000000a3' AND accepted_seq=3")" = "$wire_other"
runuser -u dotfixture -- /opt/dot/bin/dot admin revoke --remote fixture --repository "$wire_repo" --principal "$wire_other" --format json >/fixture/wire-other-revoke.json
echo 'COMMIT_WIRE_FIXTURE complete'
# An arbitrary command must fail, even with the authorized client key.
printf 'dot-fixture ssh-ed25519 %s\n' "$(awk '{print $2}' /fixture/host.pub)" > /fixture/known
if /usr/bin/ssh -F /dev/null -T -oBatchMode=yes -oStrictHostKeyChecking=yes -oHostKeyAlias=dot-fixture -oUserKnownHostsFile=/fixture/known -oGlobalKnownHostsFile=/dev/null -i /fixture/client -p 2222 dotfixture@127.0.0.1 'id'; then
  echo 'arbitrary command unexpectedly succeeded' >&2
  exit 1
fi
test -z "$(ls -A /var/lib/dot/spool)"

/fixture/ssh.test -test.v -test.run '^TestOpenSSHIdleFixture$' | tee /fixture/idle.log
grep -F -- '--- PASS: TestOpenSSHIdleFixture' /fixture/idle.log
echo 'IDLE_SSH_FIXTURE complete'

python3 --version
python3 /src/tests/ssh/scenario_caller.py | tee /fixture/scenario-caller.log
for marker in SCENARIO_S1_SUBSET SCENARIO_S2_SUBSET SCENARIO_S3_SUBSET SCENARIO_S4_SHORT_SUBSET; do
  grep -F "$marker complete" /fixture/scenario-caller.log
done
for marker in SCENARIO_S1_CALLER_REJECT SCENARIO_S2_CALLER_REJECT SCENARIO_S3_CALLER_REJECT; do
  grep -E "^$marker reason=[A-Z_]+ cli_calls=0 rows_unchanged=true local_preserved=true$" /fixture/scenario-caller.log
done
grep -Fx 'SCENARIO_S1_OPAQUE_CONTROL identical_rejected_bytes_accepted=true' /fixture/scenario-caller.log
for scenario in S1 S2 S3; do
  grep -Fx "E6_1_${scenario}_SCHEMA_REFACTOR old_pin_exact=true new_pin_exact=true offline_history_unchanged=true old_immutable_rows_preserved=true same_cli=true peer_rows_unchanged=true" /fixture/scenario-caller.log
done
grep -Fx 'E6_1_S1_SHARED_IDENTIFIER both_accepted=true exact_peer_rows=true exact_metadata=true' /fixture/scenario-caller.log
grep -Fx 'E6_1_S2_STALE_R1_AFTER_R3 head=3 history_unchanged=true exact_conflict_receipt=true local_preserved=true research_unchanged=true' /fixture/scenario-caller.log
grep -Fx 'E6_1_S2_EXACT_PRIOR correction=true provenance=true absent_context=true deleted_history_exact=true' /fixture/scenario-caller.log
grep -Fx 'E6_1_S3_EXACT_DETAIL old_binary=true exact_diff=true content_diff_not_supported=true' /fixture/scenario-caller.log
bash /src/tests/ssh/approval_fixture.sh
bash /src/tests/ssh/lost_ack_fixture.sh
bash /src/tests/ssh/agent_fixture.sh
# Full longitudinal acceptance is a separate bounded phase, after the
# short scenarios and fault regressions. A timeout/failure is not PASS.
case "${DOT_E3_LONGITUDINAL:-full}" in
regression)
  echo 'SCENARIO_S4_LONG NOT_RUN reason=regular_regression'
  ;;
full)
  timeout --signal=TERM --kill-after=15s 150m python3 /src/tests/ssh/scenario_caller.py --longitudinal | tee /fixture/longitudinal.log
  grep -F 'SCENARIO_S4_LONG complete revisions=3000' /fixture/longitudinal.log
  test "$(grep -c '^LONGITUDINAL_RECEIPT ' /fixture/longitudinal.log)" = 3000
  ;;
*)
  echo 'invalid longitudinal mode' >&2
  exit 2
  ;;
esac
# A real CLI/SSH/PG smoke; normal regression is never a benchmark result.
python3 /src/tests/ssh/e4_caller.py smoke | tee /fixture/e4-smoke.log
grep -Fx 'E4_SMOKE complete samples=5' /fixture/e4-smoke.log
python3 /src/tests/ssh/e4_history.py smoke | tee /fixture/e4-history-smoke.log
grep -Fx 'E4_HISTORY_SMOKE complete revisions=20' /fixture/e4-history-smoke.log
PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e5_history_10k.py | tee /fixture/e5-history-10k.log
grep -Fx 'E5C_HISTORY_10K complete revisions=10000 exact_ranges=5000..4901,4900..4801 combined_equivalent=true' /fixture/e5-history-10k.log
# E6.1 regular regression exercises the same assertions on a small prefix.
# Maximum history is explicit and never inferred from the smoke.
case "${DOT_E6_HISTORY_CAPACITY:-0}" in
  0) e6_history_mode=smoke; e6_history_count=221 ;;
  1) e6_history_mode=full; e6_history_count=100000 ;;
  *) echo 'invalid E6 history acceptance mode' >&2; exit 2 ;;
esac
PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e6_history_combined.py "$e6_history_mode" | tee /fixture/e6-history-combined.log
for phase in healthy revoked regranted corrupt restored clean; do
  grep -F "E6_H05_ISOLATION phase=$phase exact_authority_rows=true exact_grants=true exact_commitment=true spool_empty=true" /fixture/e6-history-combined.log
done
grep -F "E6_H05_ISOLATION complete revisions=$e6_history_count phases=6 independent_sql=true" /fixture/e6-history-combined.log
grep -F "E6_H05_WIRE complete revisions=$e6_history_count" /fixture/e6-history-combined.log
grep -Fx "E6_H05_CLI complete revisions=$e6_history_count exact_full=true fixed_pin=true exact_metadata=true" /fixture/e6-history-combined.log
if [ "${DOT_E5_PHYSICAL_LIMITS:-0}" = 1 ]; then
  bash /src/tests/ssh/e5_local_capacity.sh | tee /fixture/e5-local-capacity.log
  grep -Fx 'E5D_L09_REPO_LOCAL_CHECKOUT complete exact=100000 excess=100001 assets=8334 ready_unchanged=true authority_unchanged=true' /fixture/e5-local-capacity.log
fi
if [ "${DOT_E6_RESOURCE_BOUNDARIES:-0}" = 1 ]; then
  bash /src/tests/ssh/e6_resources.sh
fi
if [ "${DOT_E6_DURABILITY_RECOVERY:-0}" = 1 ]; then
  PYTHONDONTWRITEBYTECODE=1 python3 /src/tests/ssh/e64_workspace_order.py | tee /fixture/e64-workspace-order.log
  grep -Fx 'E6_W04_PRODUCTION_ORDER init=true add_wal=true freeze=true commit_pending_and_ready=true clone=true update_cursor=true real_strace=true omission_rejected=true send_after_pending=true cleanup_after_ready=true reversed_barriers_rejected=true' /fixture/e64-workspace-order.log
fi
bash /src/tests/ssh/succession_fixture.sh prepare

# Offline verification is a separate local operator operation. Prepare an
# independent read-only credential, then explicitly close admission and
# fence runtime/bootstrap logins. Never reopen the predecessor activation.
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE dot_fixture_verify LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS PASSWORD 'disposable-verify-only';
GRANT USAGE ON SCHEMA dot TO dot_fixture_verify;
GRANT SELECT ON ALL TABLES IN SCHEMA dot TO dot_fixture_verify;
SQL
# Force the independent verifier to use password-authenticated TLS.
{ printf 'hostssl postgres dot_fixture_verify 127.0.0.1/32 scram-sha-256\nhostnossl postgres dot_fixture_verify 127.0.0.1/32 reject\n'; cat /var/lib/postgresql/data/pg_hba.conf; } > /fixture/verify-hba
install -m 0600 -o postgres /fixture/verify-hba /var/lib/postgresql/data/pg_hba.conf
psql -X -U postgres -Atc 'SELECT pg_reload_conf()' | grep -qx t
printf '%s' '{"version":"1","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","database_url":"postgresql://dot_fixture_verify:disposable-verify-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem","maintenance_evidence":"isolated-fixture-fence"}' > /etc/dot/offline-verify.json
chmod 0600 /etc/dot/offline-verify.json
rc=0
/opt/dot/bin/dot verify --authority --format json > /fixture/verify-enabled.json || rc=$?
test "$rc" = 3
grep -F '"status":"DENIED_OR_UNAVAILABLE"' /fixture/verify-enabled.json
sed -i 's/"enabled":true/"enabled":false/' /etc/dot/authority.json
rc=0
/opt/dot/bin/dot verify --authority --format json > /fixture/verify-unfenced.json || rc=$?
test "$rc" = 3
grep -F '"status":"MAINTENANCE_REQUIRED"' /fixture/verify-unfenced.json
kill "$sshd_pid"
wait "$sshd_pid" || true
trap - EXIT
psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
ALTER ROLE dot_fixture_login NOLOGIN;
ALTER ROLE dot_fixture_bootstrap NOLOGIN;
SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename IN ('dot_fixture_login','dot_fixture_bootstrap');
SQL
# Observe the required offline precondition before each positive or
# deliberate corruption verification. A psql process exiting does not
# necessarily mean its backend has already left pg_stat_activity.
# This waits only for actual drainage, never retries an authority command
# or relaxes the verifier's independent pre/post maintenance checks.
wait_offline_drain() {
  local i count
  for i in $(seq 1 50); do
    count=$(psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid()") || return 1
    if test "$count" = 0; then return 0; fi
    sleep 0.1
  done
  echo "OFFLINE_VERIFY_DRAIN_BLOCKED sessions=$count" >&2
  return 1
}
wait_offline_drain
rc=0
runuser -u dotfixture -- /opt/dot/bin/dot verify --authority --format json || rc=$?
test "$rc" = 3
# A still-running ordinary SQL connection is not accepted as offline.
psql -X -U postgres -c 'SELECT pg_sleep(30)' >/fixture/active-session.log 2>&1 &
active=$!
for i in $(seq 1 50); do
  if test "$(psql -X -U postgres -Atc "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND query='SELECT pg_sleep(30)'")" = 1; then break; fi
  sleep 0.1
done
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() AND query='SELECT pg_sleep(30)'")" = 1
rc=0
/opt/dot/bin/dot verify --authority --format json > /fixture/verify-active.json || rc=$?
test "$rc" = 3
grep -F '"status":"MAINTENANCE_REQUIRED"' /fixture/verify-active.json
psql -X -U postgres -Atc "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE pid<>pg_backend_pid() AND query='SELECT pg_sleep(30)'"
wait "$active" || true
wait_offline_drain
if /opt/dot/bin/dot verify --authority --format json > /fixture/offline-healthy.json; then
  :
else
  rc=$?
  cat /fixture/offline-healthy.json >&2
  echo "OFFLINE_VERIFY_HEALTHY_FAILED rc=$rc" >&2
  # Diagnostic only; never retry the command or relax the offline fence.
  psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT backend_type,coalesce(state,''),count(*) FROM pg_stat_activity WHERE datname=current_database() AND pid<>pg_backend_pid() GROUP BY 1,2 ORDER BY 1,2" >&2
  exit "$rc"
fi
grep -F '"integrity":"VERIFIED"' /fixture/offline-healthy.json
grep -F '"continuity_verified":false' /fixture/offline-healthy.json
grep -F '"external_fencing_verified":false' /fixture/offline-healthy.json
# Corrupt one historical content blob without changing its declared length.
# Only this disposable test operator may rewrite history; verifier must fail
# without modifying/repairing it or producing success.
psql -X -U postgres -v ON_ERROR_STOP=1 -c "UPDATE dot.contents SET bytes=decode('00ff030a','hex') WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND bytes=decode('00ff020a','hex')"
wait_offline_drain
rc=0
/opt/dot/bin/dot verify --authority --format json > /fixture/offline-corrupt.json || rc=$?
test "$rc" = 6
grep -F '"status":"INTEGRITY_ERROR"' /fixture/offline-corrupt.json
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND bytes=decode('00ff030a','hex')")" = 1
psql -X -U postgres -v ON_ERROR_STOP=1 -c "UPDATE dot.contents SET bytes=decode('00ff020a','hex') WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND bytes=decode('00ff030a','hex')"
wait_offline_drain
if /opt/dot/bin/dot verify --authority --format jsonl > /fixture/offline-restored.jsonl; then
  :
else
  rc=$?; cat /fixture/offline-restored.jsonl >&2
  echo "OFFLINE_VERIFY_RESTORED_FAILED rc=$rc" >&2
  exit "$rc"
fi
grep -F '"type":"complete"' /fixture/offline-restored.jsonl
grep -F '"integrity":"VERIFIED"' /fixture/offline-restored.jsonl
rm /etc/dot/offline-verify.json
echo 'OFFLINE_VERIFY_CLI_FIXTURE complete'
bash /src/tests/ssh/succession_fixture.sh run
