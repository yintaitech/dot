#!/bin/bash
# Only inside disposable SSH/TLS/PG integration fixture.
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
test -z "$(ls -A /client-fs)"
uid=$(id -u dotfixture)
gid=$(id -g dotfixture)
chown root:root /client-fs
chmod 0755 /client-fs
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/registry /client-fs/registry/workspaces /client-fs/stage /client-fs/work
install -m 0600 -o "$uid" -g "$gid" /fixture/client /client-fs/client
install -d -m 0755 /etc/dot/profiles
payload='{"version":1,"entries":[],"creating":null}'
len=${#payload}
test "$len" -lt 256
# Independent shell encoder of the protected record envelope.
{
  printf '\000\000\000\000\000\000\000'
  printf '%b' "\\$(printf '%03o' "$len")"
  printf '%s' "$payload" | openssl dgst -sha256 -binary
  printf '%s' "$payload"
} > /client-fs/registry/state
: > /client-fs/registry/lock
chown "$uid:$gid" /client-fs/registry/{state,lock}
chmod 0600 /client-fs/registry/{state,lock}
read -r dev ino < <(stat -c '%d %i' /client-fs/registry)
exec {fd}</client-fs/registry
mount=$(awk '/^mnt_id:/{print $2}' "/proc/$$/fdinfo/$fd")
exec {fd}<&-
test -n "$mount"
printf '{"version":"1","mode":"trusted-editor","uid":"%s","registry":"/client-fs/registry","device":"%s","inode":"%s","mount":"%s","stage":"/client-fs/stage","workspace_parent":"/client-fs/work","default_profile":"fixture"}' "$uid" "$dev" "$ino" "$mount" > /etc/dot/client.json
printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/client","host_key":"%s","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_id":"00000000-0000-4000-8000-000000000003"}' "$(awk '{print $2}' /fixture/host.pub)" > /etc/dot/profiles/fixture.json
chown root:"$gid" /etc/dot/client.json /etc/dot/profiles/fixture.json
chmod 0640 /etc/dot/client.json /etc/dot/profiles/fixture.json
checkout() {
  runuser -u dotfixture -- /opt/dot/bin/dot --format json checkout --remote fixture --repository 00000000-0000-4000-8000-000000000001 --strand 00000000-0000-4000-8000-000000000002 --revision "$1" --workspace "$2"
}
# Historical R6, not head R7. Independent exact bytes from Python fixture.
checkout 00000000-0000-4000-8000-00000000003c /client-fs/work/r6 > /fixture/checkout.json
grep -F '"schema":"dot-cli/1"' /fixture/checkout.json
grep -F '"local_state":"READY"' /fixture/checkout.json
grep -F '"sequence":"6"' /fixture/checkout.json
grep -F '"count":"4"' /fixture/checkout.json
printf 'hello\n' | cmp - /client-fs/work/r6/facts.md
printf '\000\377\001' | cmp - /client-fs/work/r6/binary.dat
printf '{"keep":true}\n' | cmp - /client-fs/work/r6/keep.json
test -f /client-fs/work/r6/empty.md
test ! -s /client-fs/work/r6/empty.md
test "$(find /client-fs/work/r6 -type f | wc -l)" = 4
# Explicit empty genesis.
checkout 00000000-0000-4000-8000-000000000005 /client-fs/work/genesis > /fixture/genesis.json
grep -F '"sequence":"0"' /fixture/genesis.json
test -z "$(ls -A /client-fs/work/genesis)"
# Nonempty unregistered root must be rejected, even if bytes match target.
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/work/occupied
printf 'hello\n' > /client-fs/work/occupied/facts.md
chown "$uid:$gid" /client-fs/work/occupied/facts.md
if checkout 00000000-0000-4000-8000-00000000003c /client-fs/work/occupied; then
  echo 'nonempty root adopted' >&2
  exit 1
fi
printf 'hello\n' | cmp - /client-fs/work/occupied/facts.md
test -z "$(ls -A /client-fs/stage)"
echo 'CHECKOUT_CLI_FIXTURE complete'
