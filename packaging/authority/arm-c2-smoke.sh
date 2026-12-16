# Sourced from the normal release-artifact smoke. This inert package is built
# and used only here; none of its binaries or configuration enter dist/GHCR.
c2_fixture() (
 set -euo pipefail
 c2="$root/arm-c2"
 proof_image="dot-arm-c2-fixture:${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
 node="$network-c2"
 trap 'docker rm -f "$node" >/dev/null 2>&1 || true; docker image rm "$proof_image" >/dev/null 2>&1 || true' EXIT
 mkdir "$c2"
 printf "*\n!Dockerfile\n!inert-helper\n!launcher\n" >"$c2/.dockerignore"
 capture > "$c2/rows.before"
 docker run --rm -v "$PWD:/src:ro" -v "$c2:/out" -w /src \
   -e GOTOOLCHAIN=local -e GOFLAGS='-buildvcs=false -mod=readonly' -e CGO_ENABLED=0 -e GOOS=linux -e GOARCH=amd64 \
   golang:1.26.11-bookworm@sha256:ea47ee45f1284d60f9cc09cb2c3bb4f508c256b640bd8bb30342ff13d1adcb52 \
   sh -ec 'go mod download; go mod verify; go build -trimpath -o /out/inert-helper ./packaging/authority/arm-c2/helper; go build -trimpath -o /out/launcher ./packaging/authority/arm-c2/launcher'
 cat > "$c2/Dockerfile" <<'DOCKER'
ARG AUTHORITY_IMAGE=dot-authority:ci
FROM ${AUTHORITY_IMAGE}
RUN apt-get update && apt-get install -y --no-install-recommends sudo && rm -rf /var/lib/apt/lists/*
COPY --chmod=0755 inert-helper launcher /opt/dot/c2/
RUN install -d -m 0755 /fixture /var/empty && cp /opt/dot/c2/inert-helper /opt/dot/c2/other-helper && touch /fixture/extra-fd \
 && digest="$(sha256sum /opt/dot/c2/inert-helper | cut -d " " -f1)" \
 && printf 'Defaults:dot-admin env_reset,!use_pty,!log_input,!log_output,fdexec=always,closefrom=3\ndot-admin ALL=(root:root) CWD=/var/empty TIMEOUT=12s NOPASSWD:NOSETENV: sha256:%s /opt/dot/c2/inert-helper ""\n' "$digest" >/etc/sudoers.d/dot-c2 \
 && chmod 0440 /etc/sudoers.d/dot-c2 && visudo -c
DOCKER
 docker build --build-arg "AUTHORITY_IMAGE=$image" -t "$proof_image" "$c2"
 docker run -d --name "$node" --network none --hostname localhost --entrypoint /bin/sh "$proof_image" -ec '
  . /etc/os-release; test "$VERSION_CODENAME" = bookworm
  ssh-keygen -qt ed25519 -N "" -f /fixture/sshd
  ssh-keygen -qt ed25519 -N "" -f /fixture/client
  printf "restrict,command=\"/opt/dot/c2/launcher\" %s\n" "$(cat /fixture/client.pub)" >/fixture/authorized_keys
  printf "127.0.0.1 %s\n" "$(cat /fixture/sshd.pub)" >/fixture/known_hosts
  printf "inert synthetic sentinel\n" >/fixture/ordinary-key-sentinel
  chmod 0400 /fixture/ordinary-key-sentinel
  exec /usr/sbin/sshd -D -e -f /dev/null -o ListenAddress=127.0.0.1 -o HostKey=/fixture/sshd -o AuthorizedKeysFile=/fixture/authorized_keys -o AllowUsers=dot-admin -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no -o PermitRootLogin=no -o DisableForwarding=yes -o PermitTTY=no -o UsePAM=no
 ' >/dev/null
 c2_ssh() {
  docker exec -i "$node" /usr/bin/ssh -F /dev/null -o BatchMode=yes -o ConnectTimeout=2 -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/fixture/known_hosts -i /fixture/client dot-admin@127.0.0.1 "$@"
 }
 test "$(docker inspect -f '{{.HostConfig.Privileged}}/{{.HostConfig.NetworkMode}}/{{len .Mounts}}' "$node")" = false/none/0
 c2_processes(){
  # Docker needs the PID field to validate namespace membership even
  # though the independent assertions below need only UID and argv.
  docker top "$node" -eo pid,uid,args | awk 'NR>1 {$1=""; sub(/^ +/,""); print}'
 }
 c2_state(){
  docker exec "$node" sha256sum /fixture/ordinary-key-sentinel /fixture/authorized_keys /fixture/sshd.pub
 }
 for _ in $(seq 1 10); do
  if docker exec "$node" test -s /fixture/known_hosts && c2_ssh probe > "$c2/probe" 2>"$c2/probe.stderr"; then break; fi
  sleep 1
 done
 grep -Eq '^C2_OK uid=10002 gid=10002 root=0 pid=[0-9]+$' "$c2/probe" || { cat "$c2/probe.stderr" >&2; return 1; }
 c2_state > "$c2/sentinel.before"
 docker exec "$node" visudo -c
 docker exec "$node" dpkg-query -W sudo openssh-server
 docker exec -u 10002:10002 "$node" /usr/bin/sudo -nl > "$c2/effective"
 grep -Eq '/opt/dot/c2/inert-helper ""' "$c2/effective"
 for mode in args other cwd runas group environment preserve socket ancillary stale; do
  test "$(c2_ssh "$mode")" = "C2_DENIED $mode"
 done
 if docker exec -u 10001:10001 "$node" /usr/bin/sudo -n -- /opt/dot/c2/inert-helper; then return 1; fi
 if docker exec -u 10002:10002 "$node" /opt/dot/c2/inert-helper; then return 1; fi
 docker exec "$node" sh -ec 'cp /opt/dot/c2/inert-helper /fixture/original-helper; printf x >>/opt/dot/c2/inert-helper'
 test "$(c2_ssh wrong-digest)" = 'C2_DENIED wrong-digest'
 docker exec "$node" cp /fixture/original-helper /opt/dot/c2/inert-helper
 test "$(docker exec -e SSH_ORIGINAL_COMMAND=wrong-peer "$node" /opt/dot/c2/launcher)" = "C2_DENIED wrong-peer"
 c2_ssh probe | grep -Eq '^C2_OK uid=10002 gid=10002 root=0 pid=[0-9]+$'
 echo "DOT_ARM_C2_POLICY exact_sudo_and_socket_denials=verified"
 # Require an independently observed root command before canceling the SSH
 # request. The supervisor must reap sudo and no sudo/helper remains alive.
 mkfifo "$c2/cancel.input"
 c2_ssh cancel <"$c2/cancel.input" >"$c2/cancel.out" &
 local cancel_job=$!
 exec {c2_fd}>"$c2/cancel.input"
 local processes
 for _ in $(seq 1 50); do
  processes="$(c2_processes)"
  if grep -Eq '^0 +/opt/dot/c2/inert-helper$' <<<"$processes" && grep -q '^C2_CANCEL_WAIT' "$c2/cancel.out"; then break; fi
  sleep .1
 done
 grep -Eq '^0 +/opt/dot/c2/inert-helper$' <<<"$processes"
 exec {c2_fd}>&-
 wait "$cancel_job"
 grep -Eq '^C2_REAPED sudo_pid=[0-9]+$' "$c2/cancel.out"
 c2_ssh timeout | grep -Eq '^C2_REAPED sudo_pid=[0-9]+$'
 if c2_processes | grep -E '(/usr/bin/sudo.+/opt/dot/c2/inert-helper|/opt/dot/c2/inert-helper$)'; then return 1; fi
 echo "DOT_ARM_C2_SUPERVISION cancel_timeout=verified"
 # Killing the nonroot dispatcher (as its own UID) closes the only
 # request-side socket FD even when the normal supervisor cannot run.
 mkfifo "$c2/death.input"
 c2_ssh parent-death <"$c2/death.input" >"$c2/death.out" &
 local death_job=$! dispatcher
 exec {c2_fd}>"$c2/death.input"
 for _ in $(seq 1 50); do
  processes="$(c2_processes)"
  if grep -Eq '^0 +/opt/dot/c2/inert-helper$' <<<"$processes" && grep -q '^C2_CANCEL_WAIT' "$c2/death.out"; then break; fi
  sleep .1
 done
 grep -Eq '^0 +/opt/dot/c2/inert-helper$' <<<"$processes"
 dispatcher="$(sed -n 's/^C2_CANCEL_WAIT sudo_pid=[0-9]* dispatcher_pid=\([0-9]*\)$/\1/p' "$c2/death.out")"
 test -n "$dispatcher"
 docker exec -u 10002:10002 "$node" /bin/sh -ec 'kill -KILL "$1"' sh "$dispatcher"
 exec {c2_fd}>&-
 if wait "$death_job"; then return 1; fi
 for _ in $(seq 1 50); do
  processes="$(c2_processes)"
  if ! grep -Eq '(/usr/bin/sudo.+/opt/dot/c2/inert-helper|/opt/dot/c2/inert-helper$)' <<<"$processes"; then break; fi
  sleep .1
 done
 if grep -Eq '(/usr/bin/sudo.+/opt/dot/c2/inert-helper|/opt/dot/c2/inert-helper$)' <<<"$processes"; then return 1; fi
 c2_state > "$c2/sentinel.after"
 cmp "$c2/sentinel.before" "$c2/sentinel.after"
 capture > "$c2/rows.after"
 cmp "$c2/rows.before" "$c2/rows.after"
 echo 'DOT_ARM_C2_INERT_BOUNDARY complete bookworm=true sudo_effective=true ssh_forced=true socket_fd0=true kernel_peer=true denied_policy_routes=true ancillary_denied=true cancel_reaped=true timeout_reaped=true dispatcher_death_no_orphan=true wrong_peer_denied=true sentinels_unchanged=true db_rows_unchanged=true'
)
c2_fixture
