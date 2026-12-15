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
tls-probe|run)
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
/fixture/ssh.test -test.v -test.run '^TestOpenSSH(Log|Snapshot)Fixture$'
bash /src/tests/ssh/checkout_fixture.sh
/fixture/ssh.test -test.v -test.run '^TestOpenSSHCommitFixture$' | tee /fixture/commit-wire.log
grep -F -- '--- PASS: TestOpenSSHCommitFixture' /fixture/commit-wire.log
test "$(psql -X -U postgres -Atc "SELECT head_seq FROM dot.strands WHERE strand_id='00000000-0000-4000-8000-0000000000a3'")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.contents WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND bytes=decode('00ff020a','hex')")" = 1
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND outcome=1")" = 2
test "$(psql -X -U postgres -Atc "SELECT count(*) FROM dot.request_results WHERE strand_id='00000000-0000-4000-8000-0000000000a3' AND outcome=2 AND reason='RESOLVED'")" = 1
echo 'COMMIT_WIRE_FIXTURE complete'
# An arbitrary command must fail, even with the authorized client key.
printf 'dot-fixture ssh-ed25519 %s\n' "$(awk '{print $2}' /fixture/host.pub)" > /fixture/known
if /usr/bin/ssh -F /dev/null -T -oBatchMode=yes -oStrictHostKeyChecking=yes -oHostKeyAlias=dot-fixture -oUserKnownHostsFile=/fixture/known -oGlobalKnownHostsFile=/dev/null -i /fixture/client -p 2222 dotfixture@127.0.0.1 'id'; then
  echo 'arbitrary command unexpectedly succeeded' >&2
  exit 1
fi
test -z "$(ls -A /var/lib/dot/spool)"
