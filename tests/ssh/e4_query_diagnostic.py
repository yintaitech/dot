#!/usr/bin/env python3
"""Isolated reproduction of transition query planning with original-scale DB.

No production tuning, no altered query/DDL. Force modes and ANALYZE are
controlled diagnostics only, not substituted into the baseline benchmark.
"""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import threading
import time
from uuid import UUID
sys.path.insert(0,str(Path(__file__).parents[1]/'oracle'))
from e4_fixture import sql_fixture
assert os.getenv('DOT_E3_SSH_FIXTURE')=='1' and os.geteuid()==0
ROOT=Path('/fixture/e4-diagnostic');ROOT.mkdir(mode=0o700)
OWNER=UUID('00000000-0000-4000-8000-000000000003')
PSQL=['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1']

def query(q):return subprocess.check_output([*PSQL,'-Atc',q],text=True).strip()
REPO=UUID(query("SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'"))
# Read exact implementation SQL; fail if source shape changes unexpectedly.
source=(Path(__file__).parents[2]/'internal/store/read.go').read_text()
match=re.search(r'func transitions\([^\n]+\n.*?tx\.Query\(ctx, `([^`]+)`',source,re.S)
assert match and 'LEFT JOIN dot.assets' in match[1] and 'LEFT JOIN dot.contents' in match[1]
sql=match[1]
(ROOT/'transition-query.sql').write_text(sql)

def load():
    targets=[]
    start=time.monotonic()
    for scale,count in ((100,12),(1000,12),(10000,5)):
        for rep in range(count):
            seed=f'e4-diagnostic-{scale}-{rep}'
            with tempfile.TemporaryFile(mode='w+',encoding='utf-8') as f:
                s=sql_fixture(scale,200,REPO,OWNER,seed,f,ROOT/(seed+'.json'));f.seek(0)
                subprocess.run(PSQL,stdin=f,stdout=subprocess.DEVNULL,check=True,timeout=900)
            if scale==10000:targets.append(s['strand'])
    print('E4_DIAGNOSTIC_FIXTURE '+json.dumps(dict(scopes=29,target=targets[-1],elapsed_seconds=time.monotonic()-start,asset_versions=int(query('SELECT count(*) FROM dot.asset_versions')))),flush=True)
    return targets[-1]


def observe(stop):
    with (ROOT/'wait-events.jsonl').open('w') as f:
        while not stop.is_set():
            try:
                raw=query("SELECT coalesce(json_agg(json_build_object('state',state,'wait_type',wait_event_type,'wait_event',wait_event,'query_age_ms',extract(epoch FROM clock_timestamp()-query_start)*1000)),'[]'::json) FROM pg_stat_activity WHERE application_name='dot-e4-plan-diagnostic'")
                f.write(json.dumps(dict(time=time.time(),sessions=json.loads(raw)))+'\n');f.flush()
            except subprocess.CalledProcessError:break
            stop.wait(0.25)


def plans(strand,mode,phase):
    # Same parameter types and 32-Revision batches as the actual query.
    script=f"SET ROLE dot_runtime; SET application_name='dot-e4-plan-diagnostic'; BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL statement_timeout='300s'; SET LOCAL lock_timeout='30s'; SET LOCAL plan_cache_mode='{mode}'; PREPARE transition_read(uuid,uuid,bigint,bigint) AS {sql};\n"
    for lo in [*range(0,320,32),*range(4800,5120,32),*range(9600,9920,32),9984]:
        hi=min(lo+31,10000);script+=f"SELECT 'BATCH {lo} {hi}';\nEXPLAIN (ANALYZE,BUFFERS,SETTINGS,FORMAT JSON) EXECUTE transition_read('{REPO}','{strand}',{lo},{hi});\n"
    script+="SELECT name,generic_plans,custom_plans FROM pg_prepared_statements WHERE name='transition_read'; COMMIT; RESET ROLE;\n"
    name=f'{phase}-{mode}';(ROOT/(name+'.sql')).write_text(script)
    start=time.monotonic()
    with (ROOT/(name+'.plan')).open('w') as out:
        subprocess.run([*PSQL,'-At'],input=script,text=True,stdout=out,check=True,timeout=600)
    print(f'E4_DIAGNOSTIC_PLAN phase={phase} mode={mode} elapsed={time.monotonic()-start:.6f}',flush=True)

strand=load();(ROOT/'stats-before.json').write_text(query("SELECT json_agg(row_to_json(s)) FROM (SELECT relname,n_live_tup,n_dead_tup,last_analyze,last_autoanalyze,seq_scan,idx_scan FROM pg_stat_user_tables WHERE schemaname='dot') s"))
stop=threading.Event();t=threading.Thread(target=observe,args=(stop,),daemon=True);t.start()
try:
    for mode in ('auto','force_generic_plan','force_custom_plan'):plans(strand,mode,'as-loaded')
    # Independent isolated experiment only. Never changes previous samples.
    query('ANALYZE dot.assets; ANALYZE dot.asset_versions; ANALYZE dot.contents;')
    (ROOT/'stats-after.json').write_text(query("SELECT json_agg(row_to_json(s)) FROM (SELECT relname,n_live_tup,n_dead_tup,last_analyze,last_autoanalyze,seq_scan,idx_scan FROM pg_stat_user_tables WHERE schemaname='dot') s"))
    for mode in ('auto','force_generic_plan','force_custom_plan'):plans(strand,mode,'after-analyze')
finally:
    stop.set();t.join(timeout=5)
print('E4_DIAGNOSTIC complete plans=6',flush=True)
