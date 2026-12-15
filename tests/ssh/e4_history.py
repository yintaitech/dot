#!/usr/bin/env python3
"""Actual complete max-metadata transaction discovery oracle, isolated only."""
import base64
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
from uuid import UUID
sys.path.insert(0,str(Path(__file__).parents[1]/'oracle'))
from e4_history_boundary import emit_history, ident, MESSAGE, CONTEXT, SEED
from golden import metadata

assert os.getenv('DOT_E3_SSH_FIXTURE')=='1' and os.geteuid()==0
assert sys.argv[1:] in (['smoke'],['full'])
SMOKE=sys.argv[1]=='smoke'
N=20 if SMOKE else 100000
ROOT=Path('/fixture/e4-history-'+sys.argv[1]);ROOT.mkdir(mode=0o700)
OWNER=UUID('00000000-0000-4000-8000-000000000003')
REPO=UUID(subprocess.check_output(['psql','-X','-U','postgres','-Atc',"SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'"],text=True).strip())
seed=SEED+'-'+sys.argv[1]
start=time.monotonic()
with tempfile.TemporaryFile(mode='w+',encoding='utf-8') as f:
    strand=emit_history(N,REPO,OWNER,f,seed);f.seek(0)
    subprocess.run(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1'],stdin=f,stdout=subprocess.DEVNULL,check=True,timeout=900)
print(f'E4_HISTORY_SETUP revisions={N} context_bytes={N*32768} elapsed={time.monotonic()-start:.6f}',flush=True)
SCOPE=['--remote','fixture','--repository',str(REPO),'--strand',str(strand)]

def call(label,command,*args,fmt='jsonl',expected=0,scope=True):
    out=ROOT/(label+'.stdout');err=ROOT/(label+'.stderr')
    argv=['runuser','-u','dotfixture','--','/opt/dot/bin/dot','--format',fmt,command,*(SCOPE if scope else []),*args]
    t=time.monotonic()
    try:
        with out.open('wb') as o,err.open('wb') as e: p=subprocess.run(argv,stdout=o,stderr=e,timeout=910)
    except subprocess.TimeoutExpired:
        print(f'E4_HISTORY_CASE {label} TIMEOUT elapsed={time.monotonic()-t:.6f}',flush=True);raise
    print(f'E4_HISTORY_CASE {label} exit={p.returncode} stdout_bytes={out.stat().st_size} elapsed={time.monotonic()-t:.6f}',flush=True)
    assert p.returncode in ((expected,) if isinstance(expected,int) else expected),(label,p.returncode)
    return out,p.returncode


def validate(path,upper,count):
    envelope=0; largest=0
    with path.open('rb') as f:
        first=f.readline();envelope+=len(first);begin=json.loads(first)
        assert begin['type']=='begin' and begin['schema']=='dot-cli/1' and begin['command']=='log'
        assert begin['scope']==dict(repository_id=str(REPO),strand_id=str(strand))
        assert begin['revision_id']==str(ident(seed,'revision',upper)) and int(begin['sequence'])==upper and int(begin['item_count'])==count
        for seq in range(upper,upper-count,-1):
            line=f.readline();largest=max(largest,len(line));row=json.loads(line)
            assert len(line)<=1024 and set(row)=={'type','data'} and row['type']=='item'
            expected=dict(revision_id=str(ident(seed,'revision',seq)),sequence=str(seq),transaction_id=str(ident(seed,'transaction',seq)),base_revision_id=str(ident(seed,'revision',seq-1)),base_sequence=str(seq-1),owner_principal_id=str(OWNER),request_id=str(ident(seed,'request',seq)))
            assert row['data']==expected,(seq,row['data'])
        line=f.readline();envelope+=len(line);last=json.loads(line)
        assert last['type']=='complete' and last['status']=='OK'
        assert all(last[k]==begin[k] for k in ('schema','command','scope','authority_binding','revision_id','sequence','item_count'))
        assert not f.read(1) and envelope<=65536
    print(f'E4_HISTORY_ORACLE upper={upper} count={count} largest_item={largest} envelope_bytes={envelope}',flush=True)

# Actual complete prefix and content Verify before testing compact stream.
verified,_=call('verify','verify',fmt='json');assert json.loads(verified.read_bytes())['status']=='OK'
full,_=call('full','log');validate(full,N,N)
limited,_=call('limit_full','log','--limit',str(N));validate(limited,N,N)
# One maximum-scope historical pin, and fixed disjoint ranges. The smaller
# smoke uses the same invariants with correspondingly smaller windows.
upper=10 if SMOKE else 5000;count=3 if SMOKE else 100
for i,pin in enumerate((upper,upper-count)):
    result,_=call(f'fixed_{i}','log','--revision',str(ident(seed,'revision',pin)),'--limit',str(count));validate(result,pin,count)
genesis,_=call('genesis','log','--revision',str(ident(seed,'revision',0)));validate(genesis,0,0)
for seq in (1,N//2,N):
    result,_=call(f'exact_meta_{seq}','show','--transaction',str(ident(seed,'transaction',seq)),fmt='json')
    r=json.loads(result.read_bytes())['data']['revision']
    assert r['message']==MESSAGE and r['context']==CONTEXT and r['transaction_id']==str(ident(seed,'transaction',seq)) and base64.b64decode(r['raw_metadata'])==metadata(MESSAGE,CONTEXT)
    print(f'E4_HISTORY_METADATA seq={seq} message_bytes=4096 context_bytes=32768 exact=1',flush=True)
# Aggregate JSON must not return a partial success: either complete under cap
# or explicit LIMIT_EXCEEDED with no protected data.
if not SMOKE:
    result,rc=call('aggregate_json','log',fmt='json',expected=(0,8));r=json.loads(result.read_bytes())
    if rc==8:assert r['status']=='LIMIT_EXCEEDED' and 'data' not in r
    else:assert r['status']=='OK' and len(r['data'])==N and result.stat().st_size<=32*1024*1024
    result,_=call('limit_1','log','--limit','1');validate(result,N,1)
for i,args in enumerate((['--limit','0'],['--limit','-1'],['--limit','abc'],['--limit'],['--limit','1','--limit','2'],['--limit','100001'],['--limit','18446744073709551616'])):
    result,rc=call(f'limit_negative_{i}','log',*args,expected=2 if i<5 else 8);r=json.loads(result.read_bytes());assert 'data' not in r and r['status']==('INVALID_INPUT' if i<5 else 'LIMIT_EXCEEDED')
print(f'E4_HISTORY_{sys.argv[1].upper()} complete revisions={N}',flush=True)
