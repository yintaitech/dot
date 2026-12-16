#!/bin/sh
# Fail closed. Never create/rotate identity, generate credentials, provision a database
# or accept arbitrary sshd options on normal startup.
set -eu
fail() { echo "Dot Authority: required trusted configuration is absent or invalid" >&2; exit 3; }
[ "$#" -eq 0 ] || fail
[ "$(id -u)" -eq 0 ] || fail
[ "$(stat -c '%u:%a' /etc/dot)" = "0:755" ] || fail
for f in authority.json authorized_keys rds-ca.pem ssh_host_ed25519_key; do
  [ -f "/etc/dot/$f" ] && [ ! -L "/etc/dot/$f" ] && [ "$(stat -c '%u:%h' "/etc/dot/$f")" = "0:1" ] || fail
done
[ "$(stat -c '%g:%a' /etc/dot/authority.json)" = "10001:640" ] || fail
[ "$(stat -c '%a' /etc/dot/ssh_host_ed25519_key)" = "600" ] || fail
[ "$(stat -c '%a' /etc/dot/authorized_keys)" = "644" ] || fail
[ "$(stat -c '%a' /etc/dot/rds-ca.pem)" = "644" ] || fail
[ "$(stat -c '%u:%a' /var/lib/dot/spool)" = "10001:700" ] || fail
# The existing local key parser validates all entries as exact per-principal
# restricted forced commands. An empty list is valid; raw SSH keys are not.
if ! /opt/dot/bin/dot admin principal key list --format json >/dev/null; then fail; fi
pub=$(ssh-keygen -y -f /etc/dot/ssh_host_ed25519_key 2>/dev/null) || fail
fingerprint=$(printf '%s\n' "$pub" | awk '{print $2}' | base64 -d | sha256sum | awk '{print $1}')
jq -e --arg fingerprint "$fingerprint" '(.enabled == true) and (.runtime_uid == 10001) and (.host_key_sha256 == $fingerprint)' /etc/dot/authority.json >/dev/null 2>&1 || fail
# The existing dot serve code checks complete authority config, TLS verify-full,
# runtime UID/credentials, operation scope and the actual client command.
mkdir -p /run/sshd
/usr/sbin/sshd -t -f /etc/ssh/dot_sshd_config || fail
exec /usr/sbin/sshd -D -e -f /etc/ssh/dot_sshd_config
