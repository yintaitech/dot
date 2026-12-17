# Sourced by arm-smoke.sh while both independently enrolled fixture lanes
# are active. Only synthetic credentials and disposable containers are used.
arm_e6_security() (
 set -euo pipefail
 local out="$root/arm-e6-security" fixture_repo fixture_strand fixture_revision alias cfg
 mkdir "$out"
 fixture_repo=$(sudo jq -er .request.repository_id "$root/fs/work/original-commit.json")
 fixture_strand=$(sudo jq -er .request.strand_id "$root/fs/work/original-commit.json")
 fixture_revision=$(sudo jq -er .accepted.revision_id "$root/fs/work/original-commit.json")
 arm_e6_expect() {
   local status=$1 wanted=$2 name=$3 actual=0
   shift 3
   armclient "$@" --format json >"$out/$name.json" || actual=$?
   if [[ $actual != "$wanted" ]]; then
     printf '%s: expected exit %s, got %s\n' "$name" "$wanted" "$actual" >&2
     cat "$out/$name.json" >&2
     return 1
   fi
   jq -e --arg status "$status" '.schema=="dot-cli/1" and .status==$status and .data==null' "$out/$name.json" >/dev/null
 }
 # Preserve exact non-changing data before permission probes.
 capture >"$out/before"
 sudo sha256sum "$root/authority/authorized_keys" "$root/authority/management_authorized_keys" >"$out/keys"
 armclient admin repository list --remote noaccess-admin --namespace fixture --format json |
   jq -e --arg repo "$fixture_repo" 'any(.data[]; .repository_id==$repo and .effective_role=="none")' >/dev/null
 arm_e6_expect DENIED_OR_UNAVAILABLE 3 acl-list admin list --remote noaccess --repository "$fixture_repo"
 arm_e6_expect DENIED_OR_UNAVAILABLE 3 acl-grant admin grant --remote noaccess --repository "$fixture_repo" --principal "$ungranted" --role operator
 arm_e6_expect DENIED_OR_UNAVAILABLE 3 acl-revoke admin revoke --remote noaccess --repository "$fixture_repo" --principal "$principal"
 arm_e6_expect DENIED_OR_UNAVAILABLE 3 strand-list strand list --remote noaccess --repository "$fixture_repo"
 arm_e6_expect DENIED_OR_UNAVAILABLE 3 history-log log --remote noaccess --repository "$fixture_repo" --strand "$fixture_strand" --limit 1
 arm_e6_expect DENIED_OR_UNAVAILABLE 3 history-show show --remote noaccess --repository "$fixture_repo" --strand "$fixture_strand" --revision "$fixture_revision"
 armclient log --remote release --repository "$fixture_repo" --strand "$fixture_strand" --limit 1 --format json |
   jq -e '.schema=="dot-cli/1" and .status=="OK"' >/dev/null
 # Correct principal with the credential belonging to the other lane:
 # verify authentication failure rather than exercising arbitrary commands.
 for alias in ordinary-as-manager manager-as-ordinary wrong-principal; do
   case "$alias" in
    ordinary-as-manager) cfg=$(sudo jq '.user="dot-admin"' "$root/client/profiles/release.json");;
    manager-as-ordinary) cfg=$(jq '.user="dot"' "$root/manager-profile");;
    wrong-principal) cfg=$(jq --arg p "$ungranted" '.principal_id=$p' "$root/manager-profile");;
   esac
   printf '%s\n' "$cfg" >"$out/$alias.profile"
   sudo install -o root -g 10001 -m 0640 "$out/$alias.profile" "$root/client/profiles/$alias.json"
   arm_e6_expect UNKNOWN 5 "$alias" remote status --remote "$alias"
   sudo rm "$root/client/profiles/$alias.json"
 done
 # Management enrollment remains host-local for both live profile types.
 for alias in release release-admin; do
   arm_e6_expect INVALID_INPUT 2 "host-local-list-$alias" admin authority list --remote "$alias"
   arm_e6_expect INVALID_INPUT 2 "host-local-grant-$alias" admin authority grant --remote "$alias" --principal "$principal" --key-file /client-fs/client.pub
   arm_e6_expect INVALID_INPUT 2 "host-local-revoke-$alias" admin authority revoke --remote "$alias" --principal "$principal"
 done
 # Read the running image's resolved sshd policy independently for both users.
 for alias in dot dot-admin; do
   docker exec "$authority" /usr/sbin/sshd -T -f /run/sshd/dot-arm_config \
     -C "user=$alias,host=authority,addr=127.0.0.1" >"$out/sshd-$alias"
   for cfg in 'disableforwarding yes' 'permittty no' 'permituserenvironment no' 'permituserrc no' 'passwordauthentication no'; do
     grep -Fxq "$cfg" "$out/sshd-$alias"
   done
   ! grep -q '^subsystem ' "$out/sshd-$alias" || return 1
 done
 grep -Fxq 'authorizedkeysfile /etc/dot/authorized_keys' "$out/sshd-dot"
 grep -Fxq 'authorizedkeysfile /etc/dot/management_authorized_keys' "$out/sshd-dot-admin"
 # Live JSONL errors are not a complete empty result. Compare known-denied
 # and missing catalog results without confusing the different input selectors.
 local branch_read rc
 for branch_read in "$fixture_repo" 00000000-0000-4000-8000-000000000099; do
   rc=0
   armclient repository catalog --remote noaccess --repository "$branch_read" --format jsonl >"$out/denied-$branch_read.jsonl" || rc=$?
   test "$rc" = 3
   jq -se 'length==1 and .[0].schema=="dot-cli/1" and .[0].type=="error" and .[0].status=="DENIED_OR_UNAVAILABLE" and .[0].data==null and .[0].authority_outcome==null' "$out/denied-$branch_read.jsonl" >/dev/null
 done
 cmp "$out/denied-$fixture_repo.jsonl" "$out/denied-00000000-0000-4000-8000-000000000099.jsonl"
 armclient admin repository list --remote release-admin --namespace fixture --format jsonl |
   jq -se 'length>2 and .[0].type=="begin" and .[-1].type=="complete" and (.[0].item_count|tonumber)==length-2' >/dev/null
 echo 'DOT_ARM_E6_STATUS complete denied_and_missing_indistinguishable=true error_no_complete=true valid_stream_control=true'
 capture >"$out/after"
 cmp "$out/before" "$out/after"
 sudo sha256sum --check --status "$out/keys"
 echo 'DOT_ARM_E6_LANE_SCOPE complete authenticated_lanes=true wrong_identity_denied=true ungranted_acl_and_history_denied=true effective_sshd_policy=true exact_rows_and_keys=true'
 # Prepare a genuine workspace while authorized, then revoke all Repository
 # access. The same principal remains an enrolled Authority manager; this
 # must not let its ordinary key submit the local edit.
 local ordinary_cfg="$out/ordinary-client" client_repo=/client-fs/work/e6-revoked-writer
 mkdir -p "$ordinary_cfg/profiles"
 sudo jq '.default_profile="noaccess"' "$root/client/client.json" >"$out/ordinary-client.json"
 sudo chown root:root "$ordinary_cfg" "$ordinary_cfg/profiles"
 sudo chmod 0755 "$ordinary_cfg" "$ordinary_cfg/profiles"
 sudo install -o root -g 10001 -m 0640 "$out/ordinary-client.json" "$ordinary_cfg/client.json"
 sudo install -o root -g 10001 -m 0640 "$root/client/profiles/noaccess.json" "$ordinary_cfg/profiles/noaccess.json"
 armclient admin grant --remote release --repository "$fixture_repo" --principal "$ungranted" --role operator --format json |
   jq -e '.status=="OK"' >/dev/null
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /opt/dot/bin/dot \
   -v "$ordinary_cfg:/etc/dot:ro" -v "$root/fs:/client-fs" "$image" \
   clone dot@authority:fixture/synthetic.dot "$client_repo" --format json | jq -e '.status=="OK"' >/dev/null
 armclient admin revoke --remote release --repository "$fixture_repo" --principal "$ungranted" --format json |
   jq -e '.status=="OK"' >/dev/null
 armclient admin repository list --remote noaccess-admin --namespace fixture --format json |
   jq -e --arg repo "$fixture_repo" 'any(.data[]; .repository_id==$repo and .effective_role=="none")' >/dev/null
 capture >"$out/write-before"
 cmp "$out/before" "$out/write-before"
 rc=0
 docker run --rm --network "$network" --user 10001:10001 --entrypoint /bin/sh \
   -v "$ordinary_cfg:/etc/dot:ro" -v "$root/fs:/client-fs" "$image" -ec '
     cd "$1"
     printf "unsubmitted fixture edit\n" > customer/facts.md
     status=0
     /opt/dot/bin/dot commit customer -m "must be denied after revocation" --format json >/tmp/denied.json || status=$?
     printf "unsubmitted fixture edit\n" | cmp - customer/facts.md
     cat /tmp/denied.json
     exit "$status"
   ' sh "$client_repo" >"$out/denied-write.json" || rc=$?
 # Commit prepared Pending before the accepting operation. Corresponding
 # authority denial cannot be mistaken for a verified bound terminal.
 test "$rc" = 5
 jq -e '.schema=="dot-cli/1" and .status=="UNKNOWN" and .authority_outcome=="UNKNOWN" and .local_state=="PENDING" and .accepted==null and .terminal==null' "$out/denied-write.json" >/dev/null
 capture >"$out/write-after"
 cmp "$out/write-before" "$out/write-after"
 echo 'DOT_ARM_E6_UNGRANTED_WRITE complete enrolled_manager_role_none=true commit_unknown_no_terminal=true local_edit_preserved=true exact_sql_unchanged=true'

 # Same displayed name in two namespaces must resolve to distinct repositories,
 # with one correct initial grant each; a duplicate in one namespace never writes.
 local ns repo2
 ns=$(armclient admin namespace create --remote release-admin --name e6-second --format json |
      jq -er 'select(.status=="OK" and .authority_outcome=="ACCEPTED").data.namespace_id')
 repo2=$(armclient admin repository create --remote release-admin --name e6-second/customers --admin "$principal" --format json |
      jq -er --arg ns "$ns" 'select(.status=="OK" and .authority_outcome=="ACCEPTED" and .data.namespace_id==$ns).data.repository_id')
 test "$repo" != "$repo2"
 armclient repository catalog --remote release --name smoke/customers --format json |
   jq -e --arg r "$repo" '.status=="OK" and .data.repository.repository_id==$r' >/dev/null
 armclient repository catalog --remote release --name e6-second/customers --format json |
   jq -e --arg r "$repo2" '.status=="OK" and .data.repository.repository_id==$r' >/dev/null
 test "$(armq "SELECT count(*) FROM dot.repositories r JOIN dot.repository_grants g USING(repository_id)
    WHERE (r.repository_id='$repo' OR r.repository_id='$repo2') AND r.name='customers'
    AND g.principal_id='$principal' AND g.role=3")" = 2
 capture >"$out/dual-before"
 arm_e6_expect CONFLICT 4 scoped-duplicate admin repository create --remote release-admin --name e6-second/customers --admin "$principal"
 jq -e '.authority_outcome=="NOT_ACCEPTED"' "$out/scoped-duplicate.json" >/dev/null
 capture >"$out/dual-after"
 cmp "$out/dual-before" "$out/dual-after"
 echo 'DOT_ARM_E6_NAMESPACE complete cross_namespace_same_name=true exact_initial_grants=true same_namespace_duplicate_no_write=true'
)
arm_e6_security

# The replacement endpoint is a different PG cluster presenting the very same
# test-only TLS identity on a separate internal bridge. The original fixture
# is never remapped. A matching witness is the positive control on the same
# reachable endpoint, SSH key, credentials, database and TLS connection.
arm_e6_alternate_cluster() (
 set -euo pipefail
 local alt="$network-e6-pg" alt_authority="$network-e6-authority" alt_net="$network-e6-net"
 local conf="$root/e6-authority" pg_image alt_system alt_oid lane code
 trap 'docker rm -fv "$alt_authority" "$alt" >/dev/null 2>&1 || true; docker network rm "$alt_net" >/dev/null 2>&1 || true' EXIT
 pg_image=$(docker inspect --format '{{.Config.Image}}' "$pg")
 sudo cp -a "$root/authority" "$conf"
 docker network create --internal "$alt_net" >/dev/null
 docker run -d --name "$alt" --network "$alt_net" --network-alias pg \
   -e POSTGRES_HOST_AUTH_METHOD=trust -v "$PWD:/src:ro" "$pg_image" >/dev/null
 alt_ready() {
   local i
   for i in $(seq 1 60); do
     if docker exec "$alt" pg_isready -h 127.0.0.1 -U postgres >/dev/null 2>&1; then return 0; fi
     sleep 1
   done
   return 1
 }
 alt_ready
 docker exec "$alt" psql -X -U postgres -v ON_ERROR_STOP=1 -f /src/tests/sql/setup.sql >/dev/null
 docker cp "$root/pg.key" "$alt:/tmp/release.key"
 docker cp "$root/pg.crt" "$alt:/tmp/release.crt"
 docker exec "$alt" sh -ec 'install -o postgres -g postgres -m 0600 /tmp/release.key "$PGDATA/server.key"; install -o postgres -g postgres -m 0644 /tmp/release.crt "$PGDATA/server.crt"'
 docker exec -i "$alt" psql -X -U postgres -v ON_ERROR_STOP=1 <<'SQL'
CREATE ROLE dot_release_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-release-only';
CREATE ROLE dot_management_login LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE PASSWORD 'disposable-management-only';
GRANT dot_runtime TO dot_release_login;
GRANT dot_bootstrap TO dot_management_login;
GRANT EXECUTE ON FUNCTION pg_catalog.pg_control_system() TO dot_runtime, dot_bootstrap;
ALTER SYSTEM SET ssl = 'on';
ALTER SYSTEM SET ssl_cert_file = 'server.crt';
ALTER SYSTEM SET ssl_key_file = 'server.key';
SQL
 docker exec "$alt" sh -ec '{ printf "hostssl all dot_release_login,dot_management_login all scram-sha-256\nhostnossl all dot_release_login,dot_management_login all reject\n"; cat "$PGDATA/pg_hba.conf"; } >/tmp/e6-hba; install -o postgres -g postgres -m 0600 /tmp/e6-hba "$PGDATA/pg_hba.conf"'
 docker restart --time 30 "$alt" >/dev/null
 alt_ready
 read -r alt_system alt_oid < <(docker exec "$alt" psql -X -U postgres -At -F ' ' -c 'SELECT system_identifier,oid FROM pg_control_system(),pg_database WHERE datname=current_database()')
 test "$alt_system" != "$system"
 alt_start() {
   docker run -d --init --name "$alt_authority" --network "$alt_net" --network-alias authority \
     -v "$conf:/etc/dot" "$image" >/dev/null
   local i
   for i in $(seq 1 30); do
     if docker logs "$alt_authority" 2>&1 | grep -q 'Server listening on'; then return 0; fi
     test "$(docker inspect -f '{{.State.Running}}' "$alt_authority")" = true
     sleep 1
   done
   return 1
 }
 alt_status() {
   docker run --rm --network "$alt_net" --user 10001:10001 --entrypoint /opt/dot/bin/dot \
     -v "$root/client:/etc/dot:ro" -v "$root/fs:/client-fs:ro" "$image" \
     remote status --remote "$1" --format json
 }
 alt_start
 for lane in release release-admin; do
   code=0
   alt_status "$lane" >"$root/alt-$lane.json" || code=$?
   test "$code" = 5
   jq -e '.schema=="dot-cli/1" and .status=="UNKNOWN" and .data==null' "$root/alt-$lane.json" >/dev/null
 done
 jq --arg s "$alt_system" --arg o "$alt_oid" '.system_identifier=$s|.database_oid=$o' "$root/binding" >"$root/alt-witness"
 docker rm -f "$alt_authority" >/dev/null
 sudo install -o root -g root -m 0644 "$root/alt-witness" "$conf/database-binding.json"
 alt_start
 for lane in release release-admin; do
   alt_status "$lane" | jq -e --arg p "$principal" \
     '.schema=="dot-cli/1" and .status=="OK" and .data.principal_id==$p and .data.database=="AVAILABLE"' >/dev/null
 done
 echo 'DOT_ARM_E6_DATABASE_IDENTITY complete different_pg_cluster=true same_tls_endpoint=true wrong_witness_denied_both_lanes=true matching_witness_control=true'
)
arm_e6_alternate_cluster
