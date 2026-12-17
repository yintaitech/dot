# Opt-in, sourced by smoke.sh after arm-smoke.sh. This uses the disposable
# PostgreSQL/TLS/SSH fixture only. The Catalog test seeds transport metadata;
# it neither clones the catalog nor runs physical Workspace scale acceptance.
arm_e63_limits() (
 set -euo pipefail
 local out="$root/arm-e63-limits" ns=ea630000-0000-4000-8000-000000000001
 local repos=ea630000-0000-4000-8000-000000000002 catalog=ea630000-0000-4000-8000-000000000003
 local existing n rc
 mkdir "$out"
 capture >"$out/prior"
 existing=$(armq 'SELECT count(*) FROM dot.namespaces')
 n=$((100000-existing))
 test "$n" -gt 90000
 seed_namespaces() {
   armq "INSERT INTO dot.namespaces
     SELECT ('ea630000-0000-4000-8001-'||lpad(to_hex(i),12,'0'))::uuid,
            'e63-'||lpad(i::text,6,'0')||repeat('$3',$4)
     FROM generate_series($1,$2) i" >/dev/null
 }
 seed_repos() {
   armq "INSERT INTO dot.repositories(repository_id,namespace_id,name)
     SELECT ('ea630000-0000-4000-8002-'||lpad(to_hex(i),12,'0'))::uuid,
            '$repos', 'e63-'||lpad(i::text,6,'0')||repeat('$3',$4)
     FROM generate_series($1,$2) i" >/dev/null
 }
 expect_limit() {
   local label=$1 actual=0
   shift
   armclient "$@" --format jsonl >"$out/error" || actual=$?
   test "$actual" = 8
   python3 packaging/authority/arm-e63-limits.py error "$out/error"
   printf 'DOT_ARM_E63_LIMIT %s exit=8 terminal_only=true\n' "$label"
 }
 compare() {
   local count=$1 sql=$2 layout=$3
   shift 3
   docker exec "$pg" psql -X -U postgres -v ON_ERROR_STOP=1 -Atc "$sql" >"$out/oracle"
   armclient "$@" --format jsonl >"$out/response"
   python3 packaging/authority/arm-e63-limits.py "$layout" "$out/response" "$out/oracle" "$count"
   rm "$out/oracle" "$out/response"
 }
 local ns_query="SELECT json_build_object('namespace_id',namespace_id,'name',name)
    FROM dot.namespaces ORDER BY namespace_id"
 local -a ns_cli=(admin namespace list --remote release-admin)
 seed_namespaces 1 "$n" x 0
 compare 100000 "$ns_query" namespace "${ns_cli[@]}"
 seed_namespaces "$((n+1))" "$((n+1))" x 0
 expect_limit namespace_rows_plus_one "${ns_cli[@]}"
 armq "DELETE FROM dot.namespaces WHERE namespace_id=('ea630000-0000-4000-8001-'||lpad(to_hex($((n+1))),12,'0'))::uuid;
       UPDATE dot.namespaces SET name=name||repeat('<',245) WHERE namespace_id::text LIKE 'ea630000-0000-4000-8001-%'" >/dev/null
 # Each of >90,000 valid labels includes 245 '<' bytes, each six JSON
 # bytes on Go's canonical wire (before UUIDs, names, and envelope overhead).
 test "$((n*245*6))" -gt "$((128<<20))" || test "$((n*(245*6+36+10)))" -gt "$((128<<20))"
 expect_limit namespace_wire_bytes "${ns_cli[@]}"
 armq "DELETE FROM dot.namespaces WHERE namespace_id::text LIKE 'ea630000-0000-4000-8001-%';
       INSERT INTO dot.namespaces VALUES ('$repos','e63-inventory'),('$ns','e63-catalog')" >/dev/null

 local repo_query="SELECT json_build_object('namespace_id',n.namespace_id,'namespace_name',n.name,
       'repository_id',r.repository_id,'name',n.name||'/'||r.name,'effective_role','none')
     FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id)
     WHERE n.namespace_id='$repos' ORDER BY r.repository_id"
 local -a repo_cli=(admin repository list --remote release-admin --namespace e63-inventory)
 seed_repos 1 100000 x 0
 compare 100000 "$repo_query" repository "${repo_cli[@]}"
 seed_repos 100001 100001 x 0
 expect_limit repository_rows_plus_one "${repo_cli[@]}"
 armq "DELETE FROM dot.repositories WHERE repository_id='ea630000-0000-4000-8002-0000000186a1';
       UPDATE dot.repositories SET name=name||repeat('<',245) WHERE namespace_id='$repos'" >/dev/null
 test "$((100000*245*6))" -gt "$((128<<20))"
 expect_limit repository_wire_bytes "${repo_cli[@]}"
 armq "DELETE FROM dot.repositories WHERE namespace_id='$repos';
       INSERT INTO dot.repositories(repository_id,namespace_id,name) VALUES ('$catalog','$ns','limits');
       INSERT INTO dot.repository_grants(repository_id,principal_id,role) VALUES ('$catalog','$principal',3)" >/dev/null

 seed_strands() {
   armq "BEGIN;
     CREATE TEMP TABLE e63_members ON COMMIT DROP AS SELECT
       ('ea630000-0000-4000-8003-'||lpad(to_hex(i),12,'0'))::uuid AS s,
       ('ea630000-0000-4000-8004-'||lpad(to_hex(i),12,'0'))::uuid AS r,
       'e63-'||lpad(i::text,6,'0') AS name FROM generate_series($1,$2) i;
     INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) SELECT '$catalog',s,name,0 FROM e63_members;
     INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest)
       SELECT '$catalog',s,0,r,0,sha256(convert_to('DOT-REVISION-CHANGES-V2','UTF8')||decode('00','hex')||
          uuid_send('$catalog')||uuid_send(s)||uuid_send(r)||decode(repeat('00',17),'hex')) FROM e63_members;
     COMMIT" >/dev/null
 }
 local catalog_query="SELECT json_build_object('repository_id',a.repository_id,'repository_name',n.name||'/'||rp.name,
     'strand_id',a.strand_id,'strand_name',a.name,'revision_id',r.revision_id,'sequence',r.seq::text,'effective_role','admin')
     FROM dot.strands a JOIN dot.revisions r ON (r.repository_id,r.strand_id,r.seq)=(a.repository_id,a.strand_id,a.head_seq)
     JOIN dot.repositories rp ON rp.repository_id=a.repository_id JOIN dot.namespaces n ON n.namespace_id=rp.namespace_id
     WHERE a.repository_id='$catalog' ORDER BY a.strand_id"
 local -a catalog_cli=(repository catalog --remote release --repository "$catalog")
 seed_strands 1 200000
 compare 200000 "$catalog_query" catalog "${catalog_cli[@]}"
 seed_strands 200001 200001
 expect_limit catalog_rows_plus_one "${catalog_cli[@]}"
 armq "BEGIN;
       DELETE FROM dot.revisions WHERE repository_id='$catalog' AND strand_id='ea630000-0000-4000-8003-000000030d41';
       DELETE FROM dot.strands WHERE repository_id='$catalog' AND strand_id='ea630000-0000-4000-8003-000000030d41';
       UPDATE dot.namespaces SET name=name||repeat('<',244) WHERE namespace_id='$ns';
       UPDATE dot.repositories SET name=name||repeat('<',249) WHERE repository_id='$catalog';
       COMMIT" >/dev/null
 # Each encoded member repeats the qualified Repository name; these two
 # legal labels alone exceed the spool budget at this fixture row count.
 test "$((200000*(244+249)*6))" -gt "$((512<<20))"
 expect_limit catalog_wire_bytes "${catalog_cli[@]}"
 armq "BEGIN;
       DELETE FROM dot.revisions WHERE repository_id='$catalog';
       DELETE FROM dot.strands WHERE repository_id='$catalog';
       DELETE FROM dot.repository_grants WHERE repository_id='$catalog';
       DELETE FROM dot.repositories WHERE repository_id='$catalog';
       DELETE FROM dot.namespaces WHERE namespace_id IN ('$ns','$repos');
       COMMIT" >/dev/null
 capture >"$out/after"
 cmp "$out/prior" "$out/after"
 echo 'DOT_ARM_E63_A18 complete exact_sql_streams=true row_boundaries=true escaped_wire_budgets=true clean_fixture=true'
)
arm_e63_limits
