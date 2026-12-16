# Sourced by smoke.sh. Uses its disposable PG17 TLS/OpenSSH network only.
# Neither the synthetic clients nor their mounts contain database credentials.
dot_auth() { docker exec "$authority" /opt/dot/bin/dot "$@"; }
armclient() {
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /opt/dot/bin/dot \
   -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs" "$image" "$@"
}
armq() { docker exec "$pg" psql -X -v ON_ERROR_STOP=1 -U postgres -Atc "$1"; }
# Authenticate and validate the actual ordinary role and schema, pre-ARM.
armclient remote status --remote release --format json | jq -e '.status=="OK" and .data.lane=="ordinary" and .data.database=="AVAILABLE"'
armclient repository catalog --remote release --name fixture/synthetic --format json | jq -e '.status=="OK" and (.data.strands|length)>0'

ssh-keygen -q -t ed25519 -N '' -f "$root/manager"
sudo install -o 10001 -g 10001 -m 0600 "$root/manager" "$root/fs/manager"
sudo install -o root -g root -m 0644 "$root/manager.pub" "$root/authority/manager.pub"
sudo install -o root -g root -m 0644 /dev/null "$root/authority/management_authorized_keys"
sudo install -o root -g root -m 0644 /dev/null "$root/authority/management_authorized_keys.lock"
printf '{"host":"authority","port":"2222","user":"dot-admin","identity_file":"/client-fs/manager","host_key":"%s","authority_id":"%s","activation_id":"%s","principal_id":"%s"}\n' \
 "$public" "$authority_id" "$activation_id" "$principal" >"$root/manager-profile"
sudo install -o root -g 10001 -m 0640 "$root/manager-profile" "$root/client/profiles/release-admin.json"
docker exec -i "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE dot_management_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-management-only';
CREATE ROLE dot_host_bootstrap_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-bootstrap-only';
GRANT dot_bootstrap TO dot_management_login, dot_host_bootstrap_login;
GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO dot_runtime, dot_bootstrap;
SQL
docker exec "$pg" sh -ec '{ printf "hostssl all dot_management_login,dot_host_bootstrap_login all scram-sha-256\nhostnossl all dot_management_login,dot_host_bootstrap_login all reject\n"; cat "$PGDATA/pg_hba.conf"; } >/tmp/arm-hba; install -o postgres -g postgres -m 0600 /tmp/arm-hba "$PGDATA/pg_hba.conf"'
armq 'SELECT pg_reload_conf()' | grep -qx t
printf '{"version":"1","database_url":"postgresql://dot_host_bootstrap_login:disposable-bootstrap-only@pg:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}\n' >"$root/bootstrap"
sudo install -o root -g root -m 0600 "$root/bootstrap" "$root/authority/bootstrap.json"
printf '{"version":"1","authority_id":"%s","activation_id":"%s","uid":"10002","database_url":"postgresql://dot_management_login:disposable-management-only@pg:5432/postgres?sslmode=verify-full&sslrootcert=/etc/dot/rds-ca.pem"}\n' \
 "$authority_id" "$activation_id" >"$root/management"
sudo install -o root -g 10002 -m 0640 "$root/management" "$root/authority/management.json"
first=$(dot_auth admin authority grant --principal "$principal" --key-file /etc/dot/manager.pub --format json | jq -er '.data[0].enrollment_id')
second=$(dot_auth admin authority grant --principal "$principal" --key-file /etc/dot/manager.pub --format json | jq -er '.data[0].enrollment_id')
test "$first" = "$second"
rc=0; armclient remote status --remote release-admin --format json >"$root/disabled" || rc=$?
test "$rc" = 5
jq -e '.status=="UNKNOWN" and .data==null' "$root/disabled"
read -r system oid < <(docker exec "$pg" psql -X -U postgres -At -F ' ' -c "SELECT system_identifier,oid FROM pg_control_system(),pg_database WHERE datname=current_database()")
printf '{"version":"1","authority_id":"%s","activation_id":"%s","host":"pg","port":"5432","database":"postgres","system_identifier":"%s","database_oid":"%s"}\n' \
 "$authority_id" "$activation_id" "$system" "$oid" >"$root/binding"
sudo install -o root -g root -m 0644 "$root/binding" "$root/authority/database-binding.json"
docker rm -f "$authority" >/dev/null; start_authority
armclient remote status --remote release-admin --format jsonl | jq -se 'length==3 and .[0].item_count=="1" and .[1].data.lane=="management" and .[1].data.capabilities==["namespace_management","repository_inventory"] and .[2].type=="complete"'
armclient remote status --remote release --format json | jq -e --arg p "$principal" '.status=="OK" and .data.lane=="ordinary" and .data.principal_id==$p'
docker exec --user 10001:10001 "$authority" sh -ec 'test ! -r /etc/dot/management.json'
docker exec --user 10002:10002 "$authority" sh -ec 'test ! -r /etc/dot/authority.json; test ! -r /etc/dot/bootstrap.json; test ! -w /etc/dot/management_authorized_keys'
# Root-local enrollment checks both key registries in either direction.
sudo install -o root -g root -m 0644 "$root/fs/client.pub" "$root/authority/ordinary.pub"
rc=0; dot_auth admin authority grant --principal "$principal" --key-file /etc/dot/ordinary.pub --format json >"$root/collision" || rc=$?
test "$rc" = 4; jq -e '.status=="CONFLICT"' "$root/collision"
rc=0; dot_auth admin principal key add --principal "$principal" --key-file /etc/dot/manager.pub --format json >"$root/ordinary-collision" || rc=$?
test "$rc" = 3
armclient admin namespace list --remote release-admin --format json | jq -e '.status=="OK" and any(.data[]; .name=="fixture")'
ns=$(armclient admin namespace create --remote release-admin --name smoke --format json | jq -er 'select(.authority_outcome=="ACCEPTED")|.data.namespace_id')
armclient admin repository list --remote release-admin --namespace smoke --format json | jq -e '.status=="OK" and .data==[]'
rc=0; armclient admin repository list --remote release-admin --namespace nonexistent --format json >"$root/missing" || rc=$?
test "$rc" = 3; jq -e '.data==null and .authority_outcome==null' "$root/missing"
repo=$(armclient admin repository create --remote release-admin --name smoke/customers --admin "$principal" --format json | jq -er --arg ns "$ns" --arg p "$principal" 'select(.authority_outcome=="ACCEPTED" and .data.namespace_id==$ns and .data.admin==$p)|.data.repository_id')
test "$(armq "SELECT count(*) FROM dot.repositories r JOIN dot.repository_grants g USING(repository_id) WHERE r.repository_id='$repo' AND g.principal_id='$principal' AND g.role=3")" = 1
armclient admin repository list --remote release-admin --namespace smoke --format json | jq -e --arg r "$repo" '(.data|length)==1 and .data[0].repository_id==$r and .data[0].effective_role=="admin"'
armclient repository catalog --remote release --repository "$repo" --format json | jq -e --arg r "$repo" '.data.repository.repository_id==$r and .data.strands==[]'
armclient repository catalog --remote release --name smoke/customers --format jsonl | jq -se --arg r "$repo" 'length==2 and .[0].data.repository_id==$r and .[1].type=="complete"'
rc=0; armclient admin repository create --remote release-admin --name smoke/customers --admin "$principal" --format json >"$root/duplicate" || rc=$?
test "$rc" = 4; jq -e '.status=="CONFLICT" and .authority_outcome=="NOT_ACCEPTED" and .data==null' "$root/duplicate"
rc=0; armclient admin namespace create --remote release --name must-not-exist --format json >"$root/refused" || rc=$?
test "$rc" = 2; test "$(armq "SELECT count(*) FROM dot.namespaces WHERE name='must-not-exist'")" = 0
# A root-enrolled management credential grants only management operations.
# A separately authenticated ordinary profile of this same Principal still
# cannot read a Repository without its own Repository grant.
ungranted=$(dot_auth admin principal create --name "ARM ungranted fixture" --format json | jq -er '.data.principal_id')
for alias in noaccess noaccess-admin; do
 ssh-keygen -q -t ed25519 -N '' -f "$root/$alias"
 sudo install -o 10001 -g 10001 -m 0600 "$root/$alias" "$root/fs/$alias"
 sudo install -o root -g root -m 0644 "$root/$alias.pub" "$root/authority/$alias.pub"
 user=dot; if [ "$alias" = noaccess-admin ]; then user=dot-admin; fi
 jq --arg p "$ungranted" --arg u "$user" --arg f "/client-fs/$alias"    '.principal_id=$p|.user=$u|.identity_file=$f' "$root/manager-profile" >"$root/$alias-profile"
 sudo install -o root -g 10001 -m 0640 "$root/$alias-profile" "$root/client/profiles/$alias.json"
done
dot_auth admin authority grant --principal "$ungranted" --key-file /etc/dot/noaccess-admin.pub --format json | jq -e '.status=="OK"'
dot_auth admin principal key add --principal "$ungranted" --key-file /etc/dot/noaccess.pub --format json | jq -e '.status=="OK"'
armclient remote status --remote noaccess --format json | jq -e --arg p "$ungranted" '.status=="OK" and .data.principal_id==$p'
armclient admin repository list --remote noaccess-admin --namespace smoke --format json | jq -e '.data[0].effective_role=="none"'
rc=0; armclient repository catalog --remote noaccess --repository "$repo" --format json >"$root/noaccess-read" || rc=$?
test "$rc" = 3; jq -e '.status=="DENIED_OR_UNAVAILABLE" and .data==null' "$root/noaccess-read"
test "$(armq "SELECT count(*) FROM dot.repository_grants WHERE principal_id='$ungranted'")" = 0
# A matching trust root and endpoint do not substitute for the witnessed identity.
jq --arg x "$((oid+1))" '.database_oid=$x' "$root/binding" >"$root/bad-binding"
sudo install -o root -g root -m 0644 "$root/bad-binding" "$root/authority/database-binding.json"
for alias in release release-admin; do
 rc=0; armclient remote status --remote "$alias" --format json >"$root/wrong-db" || rc=$?
 test "$rc" = 5; jq -e '.status=="UNKNOWN" and .data==null' "$root/wrong-db"
done
sudo install -o root -g root -m 0644 "$root/binding" "$root/authority/database-binding.json"
# Local delivery failure must never certify acceptance to the caller.
rc=0
docker run --rm --network "$network" --user 10001:10001 --entrypoint /bin/sh  -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" "$image" -ec  '/opt/dot/bin/dot admin namespace create --remote release-admin --name unknown-to-caller --format json >/dev/full' || rc=$?
test "$rc" = 5
test "$(armq "SELECT count(*) FROM dot.namespaces WHERE name='unknown-to-caller'")" = 1
# Database-role separation is verified against the actual authenticated login.
armq 'GRANT dot_runtime TO dot_management_login'
rc=0; armclient remote status --remote release-admin --format json >"$root/wrong-role" || rc=$?
test "$rc" = 5; jq -e '.status=="UNKNOWN" and .data==null' "$root/wrong-role"
armclient remote status --remote release --format json | jq -e '.status=="OK"'
armq 'REVOKE dot_runtime FROM dot_management_login'
# A confirmed database failure after repository insertion but before its
# grant commits must leave neither partial repository nor ACL rows.
docker exec -i "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE FUNCTION public.arm_test_abort_grant() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF EXISTS (SELECT 1 FROM dot.repositories WHERE repository_id=NEW.repository_id AND name='blocked')
 THEN RAISE EXCEPTION 'arm fixture rejects matching initial grant'; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER arm_test_abort_grant BEFORE INSERT ON dot.repository_grants
FOR EACH ROW EXECUTE FUNCTION public.arm_test_abort_grant();
SQL
rc=0; armclient admin repository create --remote release-admin --name smoke/blocked --admin "$principal" --format json >"$root/atomic" || rc=$?
test "$rc" = 5; jq -e '.status=="UNKNOWN" and .authority_outcome=="UNKNOWN" and .data==null' "$root/atomic"
test "$(armq "SELECT count(*) FROM dot.repositories WHERE name='blocked'")" = 0
armq 'DROP TRIGGER arm_test_abort_grant ON dot.repository_grants; DROP FUNCTION public.arm_test_abort_grant()'
test "$(armq "SELECT count(*) FROM dot.repository_grants g LEFT JOIN dot.repositories r USING(repository_id) WHERE r.repository_id IS NULL")" = 0

# Hold a real authenticated SSH session across local revocation and same-key
# re-enrollment. Its old enrollment cannot authorize a later mutation.
printf '[authority]:2222 ssh-ed25519 %s\n' "$public" | sudo tee "$root/fs/arm_known_hosts" >/dev/null
sudo chmod 0644 "$root/fs/arm_known_hosts"
python3 packaging/authority/arm-session-revoke.py "$network" "$image" "$root" "$authority" "$principal" "$authority_id" "$activation_id"
test "$(armq "SELECT count(*) FROM dot.namespaces WHERE name='revoked-session-must-not-create'")" = 0
armclient remote status --remote release-admin --format json | jq -e '.status=="OK"'
# Ordinary authorization is never removed by a host-local manager revocation.
dot_auth admin authority revoke --principal "$principal" --format json | jq -e '.status=="OK"'
rc=0; armclient remote status --remote release-admin --format json >"$root/revoked" || rc=$?
test "$rc" = 5; jq -e '.data==null' "$root/revoked"
armclient repository catalog --remote release --repository "$repo" --format json | jq -e '.status=="OK"'
reenrolled=$(dot_auth admin authority grant --principal "$principal" --key-file /etc/dot/manager.pub --format json | jq -er '.data[0].enrollment_id')
test "$first" != "$reenrolled"
armclient remote status --remote release-admin --format json | jq -e '.status=="OK"'
echo 'DOT_ARM_B_REAL_PG_TLS_SSH complete enabled_lanes=true disabled_refused=true enrollment_rotation=true retired_live_session_refused=true exact_rows=true atomic_rollback=true output_failure_unconfirmed=true wrong_role_refused=true ungranted_catalog_refused=true catalog=true'
