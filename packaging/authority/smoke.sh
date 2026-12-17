#!/usr/bin/env bash
# Runs in a disposable Linux GH-hosted CI VM, using no external DB or credentials.
set -euo pipefail
image=$1
root=$(mktemp -d)
network="dot-release-${GITHUB_RUN_ID:-$$}-${GITHUB_RUN_ATTEMPT:-1}"
pg="$network-pg"; authority="$network-authority"
cleanup() {
  docker rm -f "$authority" "$pg" >/dev/null 2>&1 || true
  docker network rm "$network" >/dev/null 2>&1 || true
  sudo rm -rf "$root"
}
trap cleanup EXIT
test "$(findmnt -T "$root" -no FSTYPE)" = ext4
docker network create --internal "$network" >/dev/null
mkdir "$root/authority" "$root/client" "$root/client/profiles" "$root/fs" "$root/fs/work"
openssl req -x509 -newkey rsa:2048 -nodes -days 1 -subj /CN=dot-release-fixture-ca -keyout "$root/ca.key" -out "$root/authority/rds-ca.pem" >/dev/null 2>&1
openssl req -newkey rsa:2048 -nodes -subj /CN=pg -keyout "$root/pg.key" -out "$root/pg.csr" >/dev/null 2>&1
printf 'subjectAltName=DNS:pg\nextendedKeyUsage=serverAuth\n' >"$root/pg.ext"
openssl x509 -req -days 1 -in "$root/pg.csr" -CA "$root/authority/rds-ca.pem" -CAkey "$root/ca.key" -CAcreateserial -extfile "$root/pg.ext" -out "$root/pg.crt" >/dev/null 2>&1
ssh-keygen -q -t ed25519 -N '' -f "$root/authority/ssh_host_ed25519_key"
ssh-keygen -q -t ed25519 -N '' -f "$root/fs/client"
public=$(awk '{print $2}' "$root/authority/ssh_host_ed25519_key.pub")
fingerprint=$(printf '%s' "$public" | base64 -d | sha256sum | cut -d' ' -f1)
principal=00000000-0000-4000-8000-000000000003
authority_id=11111111-1111-4111-8111-111111111111
activation_id=22222222-2222-4222-8222-222222222222
printf 'restrict,command="/opt/dot/bin/dot serve --principal %s" %s\n' "$principal" "$(cat "$root/fs/client.pub")" > "$root/authority/authorized_keys"
printf '{"enabled":true,"authority_id":"%s","activation_id":"%s","host_key_sha256":"%s","runtime_uid":10001,"database_url":"postgresql://dot_release_login:disposable-release-only@pg:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}\n' "$authority_id" "$activation_id" "$fingerprint" > "$root/authority/authority.json"
printf '{"version":"2","mode":"trusted-editor","uid":"10001","default_profile":"release"}\n' > "$root/client/client.json"
printf '{"host":"authority","port":"2222","user":"dot","identity_file":"/client-fs/client","host_key":"%s","authority_id":"%s","activation_id":"%s","principal_id":"%s"}\n' "$public" "$authority_id" "$activation_id" "$principal" > "$root/client/profiles/release.json"
sudo chown -R root:root "$root/authority" "$root/client" "$root/fs"
sudo chgrp 10001 "$root/authority/authority.json" "$root/client/client.json" "$root/client/profiles/release.json"
sudo chmod 640 "$root/authority/authority.json" "$root/client/client.json" "$root/client/profiles/release.json"
sudo chmod 755 "$root/authority" "$root/client" "$root/client/profiles" "$root/fs"
sudo chmod 644 "$root/authority/authorized_keys" "$root/authority/rds-ca.pem"
sudo chown 10001:10001 "$root/fs/client" "$root/fs/work"
sudo chmod 600 "$root/fs/client"; sudo chmod 700 "$root/fs/work"
# Verify missing config fails before sshd startup.
rc=0; timeout 10 docker run --rm --network none "$image" >/dev/null 2>&1 || rc=$?; test "$rc" = 3
# Negative tests use isolated copies of synthetic configuration, never mutate
# the real mounted config. Require the exact preflight refusal exit code.
bad_config(){
 local kind=$1 rc=0 bad="$root/bad-$1" name="$network-bad-$1"
 sudo cp -a "$root/authority" "$bad"
 case "$kind" in
  mode) sudo chmod 660 "$bad/authority.json" ;;
  host-key) sudo jq '.host_key_sha256="0000000000000000000000000000000000000000000000000000000000000000"' "$bad/authority.json" >"$root/bad-json"
    sudo install -o root -g 10001 -m 0640 "$root/bad-json" "$bad/authority.json" ;;
  key-command) sudo sh -c 'cat "$1" >> "$2"' sh "$root/fs/client.pub" "$bad/authorized_keys" ;;
  *) exit 2 ;;
 esac
 timeout 10 docker run --rm --name "$name" --network none -v "$bad:/etc/dot" "$image" >/dev/null 2>&1 || rc=$?
 docker rm -f "$name" >/dev/null 2>&1 || true
 test "$rc" = 3
 echo "DOT_AUTHORITY_IMAGE_NEGATIVE $kind refused"
}
for kind in mode host-key key-command;do bad_config "$kind";done
docker run -d --name "$pg" --network "$network" --network-alias pg -e POSTGRES_HOST_AUTH_METHOD=trust -v "$PWD:/src:ro" postgres:17.12-bookworm@sha256:1eff563f6c868b9b433566e9f3cf6e5c79fbd3b95bf70ec7277d376cdbfc50d7 >/dev/null
ready() { for i in $(seq 1 60); do if docker exec "$pg" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then return 0; fi; sleep 1; done; return 1; }
ready
docker exec "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/setup.sql >/dev/null
docker cp "$root/pg.key" "$pg:/tmp/release.key"
docker cp "$root/pg.crt" "$pg:/tmp/release.crt"
docker exec "$pg" sh -ec 'install -o postgres -g postgres -m 0600 /tmp/release.key "$PGDATA/server.key"; install -o postgres -g postgres -m 0644 /tmp/release.crt "$PGDATA/server.crt"'
docker exec -i "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE dot_release_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-release-only';
GRANT dot_runtime TO dot_release_login;
ALTER SYSTEM SET ssl = 'on';
ALTER SYSTEM SET ssl_cert_file = 'server.crt';
ALTER SYSTEM SET ssl_key_file = 'server.key';
SQL
docker exec "$pg" sh -ec '{ printf "hostssl all dot_release_login all scram-sha-256\nhostnossl all dot_release_login all reject\n"; cat "$PGDATA/pg_hba.conf"; } >/tmp/release-hba; install -o postgres -g postgres -m 0600 /tmp/release-hba "$PGDATA/pg_hba.conf"'
docker restart --time 30 "$pg" >/dev/null
ready
# Real service on isolated bridge, no host port mapping.
start_authority(){
local binary_flags=()
if [[ -n ${arm_fixture_b_authority:-} ]]; then
  binary_flags=(-v "$arm_fixture_b_authority:/opt/dot/bin/dot:ro")
fi
docker run -d --init --name "$authority" --network "$network" --network-alias authority -v "$root/authority:/etc/dot" "${binary_flags[@]}" "$image" >/dev/null
for i in $(seq 1 30); do
  if docker logs "$authority" 2>&1 | grep -q 'Server listening on'; then break; fi
  test "$(docker inspect -f '{{.State.Running}}' "$authority")" = true
  sleep 1
done
docker logs "$authority" 2>&1 | grep -q 'Server listening on'
}
start_authority
docker run --rm --network "$network" --user 10001:10001 --entrypoint /bin/sh -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs" "$image" -ec '
  d=/opt/dot/bin/dot
  printf "[authority]:2222 ssh-ed25519 %s\n" "$(jq -r .host_key /etc/dot/profiles/release.json)" >/tmp/known_hosts
  rc=0; ssh -F /dev/null -o BatchMode=yes -o StrictHostKeyChecking=yes -o UserKnownHostsFile=/tmp/known_hosts -i /client-fs/client -p 2222 dot@authority "echo unauthorized-shell-marker" >/tmp/denied 2>&1 || rc=$?
  test "$rc" != 0
  ! grep -q unauthorized-shell-marker /tmp/denied
  "$d" clone dot@authority:fixture/synthetic.dot /client-fs/work/repo --format json
  cd /client-fs/work/repo
  mkdir customer; printf "synthetic bytes\n" > customer/facts.md
  "$d" add customer --format json
  "$d" commit customer -m "release smoke" --format json >/client-fs/work/original-commit.json
  grep -F "\"authority_outcome\":\"ACCEPTED\"" /client-fs/work/original-commit.json >/dev/null
  "$d" update customer --format json
  "$d" clone dot@authority:fixture/synthetic.dot /client-fs/work/repo2 --format json
  cmp customer/facts.md /client-fs/work/repo2/customer/facts.md
'
docker exec "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT count(*) FROM dot.request_results WHERE outcome=1" | grep -qx 1
# Snapshot exact SQL rows and bindings, replace only the disposable Authority
# container with the same mount and exact image. Old client/key and request
# remain usable; no fresh Authority identity, new rows, or history rewrite.
capture(){
 local table
 for table in $(docker exec "$pg" psql -X -U postgres -Atc "SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename COLLATE \"C\"");do
  echo "$table"
  docker exec "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "SELECT to_jsonb(t)::text FROM dot.$table t ORDER BY to_jsonb(t)::text COLLATE \"C\""
 done
}
capture > "$root/pre.rows"
sudo sha256sum "$root/authority/authority.json" "$root/authority/ssh_host_ed25519_key" "$root/authority/authorized_keys" >"$root/pre.binding"
old_container=$(docker inspect -f '{{.Id}}' "$authority")
docker rm -f "$authority" >/dev/null
start_authority
test "$(docker inspect -f '{{.Id}}' "$authority")" != "$old_container"
docker run --rm --network "$network" --user 10001:10001 --entrypoint /bin/sh -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs" "$image" -ec '
 d=/opt/dot/bin/dot
 r=/client-fs/work/original-commit.json
 cd /client-fs/work/repo
 "$d" update customer --format json
 "$d" result --remote release --authority "$(jq -r .authority_binding "$r")" --repository "$(jq -r .request.repository_id "$r")" --strand "$(jq -r .request.strand_id "$r")" --owner "$(jq -r .request.principal_id "$r")" --request "$(jq -r .request.request_id "$r")" --format json > /tmp/recovered.json
 jq -S .request "$r" >/tmp/original-key; jq -S .request /tmp/recovered.json >/tmp/recovered-key; cmp /tmp/original-key /tmp/recovered-key
 jq -S .accepted "$r" >/tmp/original-accepted; jq -S .accepted /tmp/recovered.json >/tmp/recovered-accepted; cmp /tmp/original-accepted /tmp/recovered-accepted
 test "$(jq -r .authority_binding /tmp/recovered.json)" = "$(jq -r .authority_binding "$r")"
 printf "synthetic bytes\n"|cmp - customer/facts.md
'
capture > "$root/post.rows";cmp "$root/pre.rows" "$root/post.rows"
sudo sha256sum "$root/authority/authority.json" "$root/authority/ssh_host_ed25519_key" "$root/authority/authorized_keys" >"$root/post.binding"
cmp "$root/pre.binding" "$root/post.binding"
echo 'DOT_AUTHORITY_IMAGE_RECREATED same_authority=true old_client=true exact_original_receipt=true original_rows_unchanged=true'
echo 'DOT_AUTHORITY_IMAGE_PG_SSH_SMOKE complete'

source packaging/authority/arm-smoke.sh

if [[ ${DOT_E6_DURABILITY_RECOVERY:-0} == 1 ]]; then
  source packaging/authority/arm-e64-restore.sh
fi

if [[ ${DOT_E6_ARM_LIMITS:-0} == 1 ]]; then
  source packaging/authority/arm-e63-limits.sh
fi

source packaging/authority/arm-c1-smoke.sh

source packaging/authority/arm-c2-smoke.sh

source packaging/authority/arm-c3-smoke.sh

# Dedicated ARM-D acceptance only; never runs as a normal main/tag publication.
if [[ ${DOT_ARM_D_ACCEPTANCE:-0} == 1 || ${GITHUB_HEAD_REF:-} == acceptance/arm-01d ]]; then
  source packaging/authority/arm-d-smoke.sh
fi
