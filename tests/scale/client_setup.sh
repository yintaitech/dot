#!/bin/bash
set -euo pipefail
test "${DOT_E3_SSH_FIXTURE:-}" = 1
test "$(id -u)" = 0
test "$(findmnt -T /client-fs -no FSTYPE)" = ext4
test -z "$(ls -A /client-fs)"
uid=$(id -u dotfixture);gid=$(id -g dotfixture)
chown root:root /client-fs;chmod 0755 /client-fs
install -d -m 0700 -o "$uid" -g "$gid" /client-fs/registry /client-fs/stage /client-fs/work /var/lib/dot/e4-metrics
install -m 0600 -o "$uid" -g "$gid" /fixture/client /client-fs/client
install -d -m 0755 /etc/dot/profiles
read -r dev ino < <(stat -c '%d %i' /client-fs/registry)
exec {fd}</client-fs/registry
mount=$(awk '/^mnt_id:/{print $2}' "/proc/$$/fdinfo/$fd")
exec {fd}<&-
test -n "$mount"
printf '{"version":"1","mode":"trusted-editor","uid":"%s","registry":"/client-fs/registry","device":"%s","inode":"%s","mount":"%s","stage":"/client-fs/stage","workspace_parent":"/client-fs/work","default_profile":"fixture"}' "$uid" "$dev" "$ino" "$mount" > /etc/dot/client.json
printf '{"host":"127.0.0.1","port":"2222","user":"dotfixture","identity_file":"/client-fs/client","host_key":"%s","authority_id":"11111111-1111-4111-8111-111111111111","activation_id":"22222222-2222-4222-8222-222222222222","principal_id":"00000000-0000-4000-8000-000000000003"}' "$(awk '{print $2}' /fixture/host.pub)" > /etc/dot/profiles/fixture.json
chown root:"$gid" /etc/dot/client.json /etc/dot/profiles/fixture.json;chmod 0640 /etc/dot/client.json /etc/dot/profiles/fixture.json
runuser -u dotfixture -- /opt/dot/bin/dot admin registry init
runuser -u dotfixture -- /opt/dot/bin/dot admin registry verify
