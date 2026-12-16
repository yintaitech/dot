"""Synthetic ARM-D actual process/DB oracle. Called only by arm-d-smoke.sh."""
import base64
import hashlib
import json
import math
import os
from pathlib import Path
import statistics
import subprocess
import sys
import uuid

root, pg, client, authority, principal = sys.argv[1:6]
mode = sys.argv[6] if len(sys.argv)>6 else "inventory"
root = Path(root)
logs = [root / "client-metrics", root / "authority-metrics"]
prefix = "arm-d-"
ns_label = prefix + "inventory-" + "n" * 220
samples = []
series = int(os.environ.get("DOT_ARM_D_TRIALS", "20"))
assert series >= 20
CAP = 16 << 20


def command(*args, data=None):
    r=subprocess.run(args,input=data,capture_output=True,timeout=240)
    if r.returncode:
        # Synthetic fixture diagnostics only; never dump whole large replies.
        print("DOT_ARM_D_FAILURE",r.returncode,r.stderr[-400:].decode(errors="replace"),flush=True)
        raise subprocess.CalledProcessError(r.returncode,args)
    return r.stdout


def sql(query):
    return command("docker", "exec", pg, "psql", "-X", "-v", "ON_ERROR_STOP=1",
                   "-U", "postgres", "-Atq", "-c", query).decode().strip()


def rows(query):
    return json.loads(sql("SELECT coalesce(json_agg(row_to_json(t)), '[]'::json) FROM (" + query + ") t"))


def apply(f):
    with f.open("rb") as stream:
        subprocess.run(["docker", "exec", "-i", pg, "psql", "-X", "-v", "ON_ERROR_STOP=1",
                        "-U", "postgres", "-q"], stdin=stream, check=True, timeout=150)


def ident(group, i):
    return f"fa100000-0000-4000-{group:04x}-{i:012x}"


def genesis(repo, strand, revision):
    # Independent DD-01 byte layout: NUL-terminated domain, stable scope,
    # revision UUID, u64 sequence/count, and absent transaction marker.
    domain = b"DOT-REVISION-CHANGES-V2"
    wire = domain + b"\0"
    wire += b"".join(uuid.UUID(x).bytes for x in (repo, strand, revision))
    return hashlib.sha256(wire + bytes(17)).hexdigest()


inventory_namespace = ident(0x8000, 1)
repo_ids = {n: ident(0x8001, n) for n in (1000, 10000)}


def seed(n):
    namespaces = int(sql("SELECT count(*) FROM dot.namespaces"))
    with (root / "seed.sql").open("w") as out:
        def emit(s):
            print(s, file=out)

        emit("BEGIN;")
        emit(f"""INSERT INTO dot.namespaces SELECT
          ('fa100000-0000-4000-8002-'||lpad(to_hex(i),12,'0'))::uuid,
          '{prefix}namespace-'||lpad(i::text,5,'0')||repeat('n',220)
          FROM generate_series({namespaces+1},{n}) i;""")
        repo = repo_ids[n]
        # Use 250-byte names so a response really exceeds SSH window buffers.
        # Filtered inventory has exactly n repos including the catalog target.
        emit(f"""INSERT INTO dot.repositories(repository_id,namespace_id,name)
          SELECT (CASE WHEN i={n} THEN '{repo}' ELSE
            ('fa100000-0000-4000-8003-'||lpad(to_hex(i),12,'0')) END)::uuid,
            '{inventory_namespace}',
            'repo-'||lpad(i::text,5,'0')||repeat('r',239)
          FROM generate_series({1 if n == 1000 else 1001},{n}) i;""")
        emit(f"INSERT INTO dot.repository_grants(repository_id,principal_id,role) VALUES ('{repo}','{principal}',3);")
        for i in range(1, n + 1):
            s, r = ident(0x8004, i), ident(0x8005, i)
            name = f"customer-{i:05d}" + "s" * 230
            emit(f"INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES ('{repo}','{s}','{name}',0);")
            emit(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES ('{repo}','{s}',0,'{r}',0,decode('{genesis(repo,s,r)}','hex'));")
        emit("COMMIT; ANALYZE;")
    apply(root / "seed.sql")


def db_calls():
    # Use actual statements attributed by PostgreSQL to the two exact
    # execution/login role pairs; exclude the superuser oracle's own queries.
    return int(sql("""SELECT coalesce(sum(s.calls),0) FROM pg_stat_statements s
      JOIN pg_roles r ON r.oid=s.userid AND r.rolname IN
      ('dot_bootstrap','dot_runtime','dot_management_login','dot_release_login','dot_host_bootstrap_login')"""))


def db_principal_classified():
    # PostgreSQL accounts these calls independently of compiled SSH counters.
    # Match stable query structure, not literal values normalized by PG.
    return json.loads(sql("""WITH classified AS (
      SELECT calls,CASE
        WHEN query ILIKE '%SELECT principal_id,CASE WHEN octet_length(display_label)%FROM dot.principals%ORDER BY principal_id LIMIT%' THEN 'page'
        WHEN query ILIKE '%pg_catalog.to_regclass%pg_catalog.has_table_privilege%FROM dot.principals%' THEN 'role_reauthorization'
        WHEN query ILIKE '%pg_catalog.has_table_privilege%pg_catalog.pg_attribute%attname%' THEN 'capability_reauthorization'
        WHEN query ILIKE '%pg_catalog.pg_control_system()%' AND query ILIKE '%pg_catalog.pg_auth_members%' THEN 'binding'
        ELSE 'other' END AS category
      FROM pg_stat_statements s JOIN pg_roles r ON r.oid=s.userid AND r.rolname IN
       ('dot_bootstrap','dot_runtime','dot_management_login','dot_release_login','dot_host_bootstrap_login')
     ), totals AS (SELECT category,sum(calls) calls FROM classified GROUP BY category)
     SELECT coalesce(json_object_agg(category,calls),'{}'::json) FROM totals"""))


def cli(*args):
    return command("docker", "exec", "-u", "10001:10001", client, "/opt/dot/bin/dot", *args)


def read_records():
    result = []
    for folder in logs:
        for f in folder.glob("*.json"):
            result.append(json.loads(f.read_bytes()))
            f.unlink()
    return result


def count(r, n):
    return r["counters"].get(n, 0)


def output_jsonl(raw, n):
    records = [json.loads(line) for line in raw.splitlines()]
    assert len(records) == n + 2, (len(records), n)
    a, z = records[0], records[-1]
    assert (a["type"], z["type"]) == ("begin", "complete")
    assert a["item_count"] == z["item_count"] == str(n) and a["data"] == z["data"]
    assert all(r["type"] == "item" and r["status"] == "OK" for r in records[1:-1])
    return [r["data"] for r in records[1:-1]], a["data"]


def metric_trial(label, n, i, args, expected=None, authority_sessions=1, principal_page=False):
    read_records()
    if principal_page:
        old_classes=db_principal_classified()
        before=sum(old_classes.values())
    else:
        before=db_calls()
    raw=cli(*args)
    if principal_page:
        classes=db_principal_classified()
        after=sum(classes.values())
        classes={k:classes.get(k,0)-old_classes.get(k,0) for k in ("page","role_reauthorization","capability_reauthorization","binding","other")}
    else:
        after=db_calls()
    rec = read_records()
    cs = [r for r in rec if r["role"] == "client"]
    ss = [r for r in rec if r["role"] == "authority"]
    hs = [r for r in rec if r["role"] == "key-helper"]
    assert len(cs) == 1 and len(ss) == authority_sessions and all(r["exit"] == 0 for r in rec), (label, rec)
    assert all(r["goos"] == "linux" and r["schema"] == "dot-e4-metrics/2" for r in rec)
    c = cs[0]
    received, sent = (count(c,"transport_" + k + "_bytes") for k in ("read", "write"))
    assert received == sum(count(r,"transport_write_bytes") for r in ss)
    assert sent == sum(count(r,"transport_read_bytes") for r in ss)
    assert min(received, sent, after-before) > 0
    if expected is not None:
        actual, _ = output_jsonl(raw,n)
        assert actual == expected, (label, i, len(actual))
    row = dict(operation=label, rows=n, trial=i, wall_ms=round(c["wall_ns"]/1e6,4),
               ssh_sessions=len(ss), ssh_rx=received, ssh_tx=sent,
               cli_rss_kib=c["max_rss_native"], server_rss_kib=max(r["max_rss_native"] for r in ss),
               db_statements=after-before, helper_count=len(hs),
               helper_rss_kib=max([0] + [r["max_rss_native"] for r in hs]),
               digest_count=sum(count(r,"arm_helper_digest_checks") for r in rec),
               sudo_checks=sum(count(r,"arm_sudo_policy_checks") for r in rec),
               sudo_launches=sum(count(r,"arm_sudo_helper_launches") for r in rec))
    if principal_page:
        assert classes["page"]==1 and classes["role_reauthorization"]>0 and classes["capability_reauthorization"]>0 and classes["binding"]==2 and sum(classes.values())==after-before, classes
        assert sum(count(r,"arm_principal_page_sessions") for r in ss)==1,ss
        assert sum(count(r,"arm_status_sessions") for r in ss)==1,ss
        row.update({"db_"+k:v for k,v in classes.items()})
        row.update(principal_data_ssh_sessions=1,capability_ssh_sessions=1)
    for span in ("arm_management_guard_held","arm_helper_management_guard_held","arm_key_audit_scan","arm_key_audit_reserve"):
        hold=[r["spans"][span] for r in rec if span in r["spans"]]
        row[span+"_calls"]=sum(x["calls"] for x in hold)
        row[span+"_ms"]=round(sum(x["nanoseconds"] for x in hold)/1e6,5)
        if span.endswith("_held"):
            durations=[v for x in hold for v in x.get("samples_ns",[])]
            assert len(durations)==row[span+"_calls"], (label,span,len(durations))
            row[span+"_samples_ns"]=durations
    print("DOT_ARM_D_SAMPLE "+json.dumps(row,sort_keys=True),flush=True)
    samples.append(row)
    return raw


def summarize(last):
    for label,n in sorted({(r["operation"],r["rows"]) for r in samples[last:]}):
        trial=[r for r in samples[last:] if (r["operation"],r["rows"])==(label,n)]
        record=dict(operation=label,rows=n,trials=len(trial))
        for key in ("wall_ms","ssh_rx","ssh_tx","cli_rss_kib","server_rss_kib","helper_rss_kib",
                    "db_statements","digest_count","sudo_checks","sudo_launches",
                    "arm_management_guard_held_ms","arm_helper_management_guard_held_ms",
                    "arm_key_audit_scan_ms","arm_key_audit_reserve_ms"):
            v=sorted(t[key] for t in trial)
            record[key]=dict(p50=statistics.median(v),p95=v[math.ceil(.95*len(v))-1],min=v[0],max=v[-1])
        for key in ("db_page","db_role_reauthorization","db_capability_reauthorization","db_binding","db_other"):
            if key in trial[0]:
                v=sorted(t[key] for t in trial)
                record[key]=dict(p50=statistics.median(v),p95=v[math.ceil(.95*len(v))-1],min=v[0],max=v[-1])
        for span in ("arm_management_guard_held","arm_helper_management_guard_held"):
            v=sorted(s/1e6 for r in trial for s in r[span+"_samples_ns"])
            if v:
                record[span+"_individual_ms"]=dict(n=len(v),p50=statistics.median(v),
                                                       p95=v[math.ceil(.95*len(v))-1],max=v[-1])
        print("DOT_ARM_D_SERIES "+json.dumps(record,sort_keys=True),flush=True)


def inventories():
    sql(f"INSERT INTO dot.namespaces VALUES ('{inventory_namespace}','{ns_label}')")
    for n in (1000,10000):
        seed(n)
        repo=repo_ids[n]
        expected={
         "namespace":rows("SELECT namespace_id,name FROM dot.namespaces ORDER BY namespace_id"),
         "repository":rows(f"""SELECT n.namespace_id,n.name namespace_name,r.repository_id,
          n.name||'/'||r.name name,case coalesce(g.role,0) when 3 then 'admin' when 2 then 'operator' else 'none' end effective_role
          FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id)
          LEFT JOIN dot.repository_grants g ON g.repository_id=r.repository_id AND g.principal_id='{principal}'
          WHERE n.namespace_id='{inventory_namespace}' ORDER BY r.repository_id"""),
         "catalog":rows(f"""SELECT s.repository_id,n.name||'/'||p.name repository_name,s.strand_id,s.name strand_name,r.revision_id,s.head_seq::text sequence,'admin' effective_role
          FROM dot.strands s JOIN dot.revisions r ON (s.repository_id,s.strand_id,s.head_seq)=(r.repository_id,r.strand_id,r.seq)
          JOIN dot.repositories p ON p.repository_id=s.repository_id JOIN dot.namespaces n ON n.namespace_id=p.namespace_id
          WHERE s.repository_id='{repo}' ORDER BY s.strand_id"""),
        }
        assert all(len(v)==n for v in expected.values())
        args={
          "namespace":["admin","namespace","list","--remote","release-admin"],
          "repository":["admin","repository","list","--namespace",ns_label,"--remote","release-admin"],
          "catalog":["repository","catalog","--remote","release","--repository",repo],
        }
        for i in range(1,series+1):
            for label in ("namespace","repository","catalog"):
                metric_trial(label,n,i,[*args[label],"--format","jsonl"],expected[label])
    for label in ("namespace","repository","catalog"):
        small={r["db_statements"] for r in samples if r["operation"]==label and r["rows"]==1000}
        big={r["db_statements"] for r in samples if r["operation"]==label and r["rows"]==10000}
        # Fixed capture and post-frame authorization check; any additional
        # statements at large size must be proportional to frames, not rows.
        assert min(big)>=min(small) and max(big)-min(small)<1000,(label,small,big)
    summarize(0)
    assert sql("SELECT dealloc FROM pg_stat_statements_info")=="0"
    print(f"DOT_ARM_D_INVENTORY complete samples={len(samples)} exact_sql_rows=true sessions_per_call=1 plaintext_ssh_edges_balanced=true pg_statements_counted=true",flush=True)


PAGE_PREFIX="ffffffff-ffff-4fff-8fff-"
TARGET=PAGE_PREFIX+"000000000001"
AUDIT_NAME=root/"audit"/"arm-key-audit.jsonl"


def principals():
    expectation=rows(f"""SELECT principal_id,display_label FROM dot.principals
      WHERE principal_id>'{PAGE_PREFIX}000000000000' ORDER BY principal_id LIMIT 4098""")
    assert not expectation, "principal fixture prefix already present"
    sql(f"""INSERT INTO dot.principals(principal_id,display_label)
      SELECT ('{PAGE_PREFIX}'||lpad(to_hex(i),12,'0'))::uuid,repeat(chr(1),1024)
      FROM generate_series(1,4097) i""")
    expectation=rows(f"""SELECT principal_id,display_label FROM dot.principals
      WHERE principal_id>'{PAGE_PREFIX}000000000000' ORDER BY principal_id LIMIT 4098""")
    assert len(expectation)==4097 and all(x["display_label"]=="\x01"*1024 for x in expectation)
    after=PAGE_PREFIX+"000000000000"
    args=["admin","principal","list","--remote","release-admin"]
    read_records()
    old=db_principal_classified()
    denied=subprocess.run(["docker","exec","-u","10001:10001",client,"/opt/dot/bin/dot",
                           *args,"--limit","4097","--format","json"],capture_output=True,timeout=30)
    assert denied.returncode==2 and json.loads(denied.stdout)["status"]=="INVALID_INPUT"
    assert db_principal_classified()==old
    denied_metrics=read_records()
    assert len(denied_metrics)==1 and denied_metrics[0]["role"]=="client" and denied_metrics[0]["exit"]==2
    assert count(denied_metrics[0],"transport_write_bytes")==0
    total=0
    def verified(raw, form, records, cursor):
        assert len(raw)<32<<20
        if form=="json":
            result=json.loads(raw)
            assert result["status"]=="OK" and result["data"]=={"principals":records,"next_after":cursor}
        else:
            got,meta=output_jsonl(raw,len(records))
            assert got==records and meta=={"next_after":cursor}

    for n in (1000,4096):
        cursor=expectation[n-1]["principal_id"]
        for form in ("json","jsonl"):
            def run(prior):
                return [*args,"--limit",str(n),"--after",prior,"--format",form]
            for i in range(1,series+1):
                raw=metric_trial("principal_"+form,n,i,run(after),authority_sessions=2,principal_page=True)
                if n==4096:
                    assert len(raw)>(24<<20)
                verified(raw,form,expectation[:n],cursor)
                total+=len(raw)
            second=expectation[n:n+n]
            next_cursor=expectation[2*n-1]["principal_id"] if len(expectation)>2*n else ""
            tail=metric_trial("principal_cursor_"+form,len(second),1,run(cursor),authority_sessions=2,principal_page=True)
            verified(tail,form,second,next_cursor)
            total+=len(tail)
    summarize(0)
    print(f"DOT_ARM_D_PRINCIPAL complete samples={4*series} attempts={4*series} failures=0 cursor_checks=4 per_max_page=4096 rows=4097 label_utf8_bytes=1024 exact_json_jsonl_and_cursor=true limit_4097_refused_before_send=true ordered_queries_per_page=1 page_ssh_sessions=1 capability_ssh_sessions=1 combined_output_bytes={total}",flush=True)


def seed_keys(kind):
    authorized=root.parent/"authority"/"authorized_keys"
    baseline=root/"authorized.before"
    if not baseline.exists():
        baseline.write_bytes(authorized.read_bytes())
    raw=baseline.read_bytes()
    # Synthetic, structural public keys only: the target Principal and valid
    # SSH blobs provide regular rows but do not confer any runnable credential.
    line_prefix=f'restrict,command="/opt/dot/bin/dot serve --principal {TARGET}" ssh-ed25519 '.encode()
    prefix_blob=b"\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"
    n={"empty":0,"representative":100,"upper":(CAP-len(raw))//(len(line_prefix)+69),
       "audit":0,"cap99":99,"legacy101":101}[kind]
    target_n=min(n,100) if kind=="upper" else n
    if kind=="upper":
        owner_rows=math.ceil((n-target_n)/100)
        sql(f"""INSERT INTO dot.principals(principal_id,display_label)
          SELECT ('fa110000-0000-4000-8000-'||lpad(to_hex(i),12,'0'))::uuid,'ARM-D global key fixture'
          FROM generate_series(1,{owner_rows}) i ON CONFLICT DO NOTHING""")
    expected=[]
    for i in range(target_n):
        b=prefix_blob+hashlib.sha256(f"arm-d synthetic key {i}".encode()).digest()
        expected.append({"principal_id":TARGET,"fingerprint":"SHA256:"+base64.b64encode(hashlib.sha256(b).digest()).decode().rstrip("="),"algorithm":"ssh-ed25519"})
    with authorized.open("wb") as f:
        f.write(raw)
        for i in range(n):
            blob=prefix_blob+hashlib.sha256(f"arm-d synthetic key {i}".encode()).digest()
            owner=TARGET if i<target_n else f"fa110000-0000-4000-8000-{1+(i-target_n)//100:012x}"
            f.write(line_prefix.replace(TARGET.encode(),owner.encode())+base64.b64encode(blob)+b"\n")
    (root/"expected-keys.json").write_text(json.dumps(expected))
    proof={"attempt_id":"fa100000-0000-4000-9000-000000000001","utc":"2026-12-16T00:00:00Z",
           "actor_principal_id":principal,"target_principal_id":TARGET,"operation":"list","disposition":"ADMITTED"}
    a=json.dumps(proof,separators=(",",":"))+"\n"
    proof["disposition"]="OK"
    pair=(a+json.dumps(proof,separators=(",",":"))+"\n").encode()
    payload=pair*((CAP-65536)//len(pair)) if kind=="audit" else b""
    AUDIT_NAME.write_bytes(payload)
    print(f"DOT_ARM_D_KEY_FIXTURE type={kind} target_key_rows={target_n} total_synthetic_key_rows={n} key_file_bytes={authorized.stat().st_size} starting_audit_bytes={len(payload)}",flush=True)


def key_trials(kind):
    exp=json.loads((root/"expected-keys.json").read_text())
    args=["admin","principal","key","list","--principal",TARGET,"--remote","release-admin","--format","jsonl"]
    for i in range(1,6):
        metric_trial("key_list_"+kind,len(exp),i,args,exp,authority_sessions=2)
        r=samples[-1]
        assert r["helper_count"]==1 and r["digest_count"]>=4 and r["sudo_launches"]==1
    if kind=="empty":
        for i in range(1,6):
            metric_trial("key_status",0,i,["remote","status","--remote","release-admin","--format","json"])
            raw=metric_trial("key_add",1,i,["admin","principal","key","add","--principal",TARGET,
                 "--key-file","/client-fs/arm-d-key.pub","--remote","release-admin","--format","json"],authority_sessions=2)
            result=json.loads(raw)
            assert result["status"]=="OK" and result["authority_outcome"]=="ACCEPTED"
            fp=result["data"][0]["fingerprint"]
            raw=metric_trial("key_revoke",1,i,["admin","principal","key","revoke","--principal",TARGET,
                 "--fingerprint",fp,"--remote","release-admin","--format","json"],authority_sessions=2)
            result=json.loads(raw)
            assert result["status"]=="OK" and result["authority_outcome"]=="ACCEPTED"
    summarize(0)
    print(f"DOT_ARM_D_KEY_SERIES complete type={kind} samples={len(samples)} exact_scope=true",flush=True)


if __name__=="__main__":
    if mode=="inventory":
        inventories()
    elif mode=="principal":
        principals()
    elif mode.startswith("prepare-"):
        seed_keys(mode.removeprefix("prepare-"))
    elif mode.startswith("keys-"):
        key_trials(mode.removeprefix("keys-"))
    else:
        raise SystemExit("unsupported ARM-D mode")
