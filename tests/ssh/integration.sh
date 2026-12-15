#!/bin/sh
# Only in a newly created network-none disposable PG container.
set -eu
test "$DOT_E3_SSH_FIXTURE" = 1
test "$(id -u)" = 0
test -f /.dockerenv
test ! -e /etc/dot
test ! -e /fixture-client
umask 077
dpkg-query -W openssh-server openssh-client openssl
ssh -V
openssl version
useradd -u 23456 -m -s /bin/sh dotfixture
passwd -d dotfixture >/dev/null
install -d -m 0755 /etc/dot /opt/dot /opt/dot/bin /var/lib/dot /run/sshd
install -d -m 0700 /fixture-client
install -d -m 0700 -o dotfixture -g dotfixture /var/lib/dot/spool
install -m 0755 /e3/dot /opt/dot/bin/dot
ssh-keygen -q -t ed25519 -N '' -f /etc/dot/ssh_host_ed25519_key
ssh-keygen -q -t ed25519 -N '' -f /fixture-client/client
ssh-keygen -q -t ed25519 -N '' -f /fixture-client/wrong
cp /etc/dot/ssh_host_ed25519_key.pub /fixture-client/host.pub
key=$(awk '{print $2}' /fixture-client/host.pub)
printf 'dot-pinned-authority ssh-ed25519 %s\n' "$key" > /fixture-client/known_hosts
hash=$(printf '%s' "$key" | base64 -d | sha256sum | cut -d ' ' -f 1)
printf 'restrict,command="/opt/dot/bin/dot serve --principal 00000000-0000-4000-8000-000000000003" %s\n' "$(cat /fixture-client/client.pub)" > /etc/dot/authorized_keys
chmod 0644 /etc/dot/authorized_keys
cat > /etc/dot/sshd_config <<'EOF'
Port 2222
ListenAddress 127.0.0.1
HostKey /etc/dot/ssh_host_ed25519_key
PidFile /run/sshd/dot-fixture.pid
AuthorizedKeysFile /etc/dot/authorized_keys
StrictModes yes
PermitRootLogin no
AllowUsers dotfixture
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitEmptyPasswords no
AuthenticationMethods publickey
UsePAM no
PermitUserEnvironment no
PermitTTY no
DisableForwarding yes
X11Forwarding no
PermitUserRC no
LogLevel ERROR
EOF
install -d -m 0700 /fixture-client/tls
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=Dot synthetic CA' -keyout /fixture-client/tls/ca.key -out /etc/dot/rds-ca.pem >/dev/null 2>&1
openssl req -newkey rsa:2048 -nodes -subj '/CN=127.0.0.1' -keyout /fixture-client/tls/server.key -out /fixture-client/tls/server.csr >/dev/null 2>&1
printf 'subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\n' > /fixture-client/tls/server.ext
openssl x509 -req -in /fixture-client/tls/server.csr -CA /etc/dot/rds-ca.pem -CAkey /fixture-client/tls/ca.key -CAcreateserial -days 1 -extfile /fixture-client/tls/server.ext -out /fixture-client/tls/server.crt >/dev/null 2>&1
chmod 0644 /etc/dot/rds-ca.pem
install -o postgres -g postgres -m 0600 /fixture-client/tls/server.key "$PGDATA/dot-server.key"
install -o postgres -g postgres -m 0644 /fixture-client/tls/server.crt "$PGDATA/dot-server.crt"
psql -X -U postgres -d postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE dot_fixture_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS PASSWORD 'synthetic-fixture-only';
GRANT dot_runtime TO dot_fixture_login;
ALTER SYSTEM SET ssl = on;
ALTER SYSTEM SET ssl_cert_file = 'dot-server.crt';
ALTER SYSTEM SET ssl_key_file = 'dot-server.key';
SQL
printf 'local all postgres trust\nhostssl postgres dot_fixture_login 127.0.0.1/32 scram-sha-256\nhost all all all reject\n' > "$PGDATA/pg_hba.conf"
psql -X -U postgres -d postgres -v ON_ERROR_STOP=1 -c 'SELECT pg_reload_conf();'
i=0
until PGPASSWORD=synthetic-fixture-only psql -X 'host=127.0.0.1 port=5432 user=dot_fixture_login dbname=postgres sslmode=verify-full sslrootcert=/etc/dot/rds-ca.pem' -Atc 'SELECT ssl FROM pg_stat_ssl WHERE pid=pg_backend_pid()' | grep -qx t; do
    i=$((i+1))
    test "$i" -lt 20
    sleep 1
done
cat > /etc/dot/authority.json <<EOF
{"enabled":true,"authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","host_key_sha256":"$hash","runtime_uid":23456,"database_url":"postgresql://dot_fixture_login:synthetic-fixture-only@127.0.0.1:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}
EOF
chown root:dotfixture /etc/dot/authority.json
chmod 0640 /etc/dot/authority.json
/usr/sbin/sshd -t -f /etc/dot/sshd_config
/usr/sbin/sshd -f /etc/dot/sshd_config -E /fixture-client/sshd.log
DOT_E3_SSH_FIXTURE=1 /e3/sshtransport.test -test.v -test.run '^TestOpenSSHLog$'
psql -X -U postgres -d postgres -v ON_ERROR_STOP=1 -c "DELETE FROM dot.repository_grants WHERE repository_id='00000000-0000-4000-8000-000000000001' AND principal_id='00000000-0000-4000-8000-000000000003';"
DOT_E3_SSH_FIXTURE=1 DOT_E3_SSH_EXPECT_DENIED=1 /e3/sshtransport.test -test.v -test.run '^TestOpenSSHLog$'
psql -X -U postgres -d postgres -v ON_ERROR_STOP=1 -c "INSERT INTO dot.repository_grants VALUES ('00000000-0000-4000-8000-000000000001','00000000-0000-4000-8000-000000000003',3);"
cp /etc/dot/rds-ca.pem /fixture-client/tls/original-ca.pem
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj '/CN=Wrong synthetic CA' -keyout /fixture-client/tls/wrong-ca.key -out /etc/dot/rds-ca.pem >/dev/null 2>&1
chmod 0644 /etc/dot/rds-ca.pem
DOT_E3_SSH_FIXTURE=1 DOT_E3_SSH_EXPECT_DENIED=1 /e3/sshtransport.test -test.v -test.run '^TestOpenSSHLog$'
cp /fixture-client/tls/original-ca.pem /etc/dot/rds-ca.pem
DOT_E3_SSH_FIXTURE=1 /e3/sshtransport.test -test.v -test.run '^TestOpenSSHLog$'
test -z "$(ls -A /var/lib/dot/spool)"
