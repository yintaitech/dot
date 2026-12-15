#!/usr/bin/env python3
"""Actual disposable SSH CLI repo clone/update + independent all-member oracle."""
import hashlib,json,os,pwd,resource,signal,sqlite3,subprocess,sys,tempfile,time
from pathlib import Path
from repo_fixture import repo_id,emit_fixture
assert os.getenv('DOT_E3_SSH_FIXTURE')=='1' and os.geteuid()==0
n=int(sys.argv[1]);assert n in (1000,10000,120000)
PLAN=json.loads(Path('/scale-plan.json').read_text()) if n==120000 else None
if PLAN:assert os.getenv('DOT_SCALE_FORMAL')=='1' and PLAN['members']==n
ROOT=Path('/fixture/scale-repo');ROOT.mkdir(mode=0o700)
WORK=Path('/client-fs/work');CLIENT=WORK/'collection'
METRICS=Path('/var/lib/dot/e4-metrics')
uid=pwd.getpwnam('dotfixture')
repo=str(repo_id(n))
def psql(sql):
    return subprocess.check_output(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1','-Atc',sql],text=True).strip()
def cli(label,args,remote=None):
    prev=set(METRICS.glob('*.json'));out=ROOT/(label+'.stdout');err=ROOT/(label+'.stderr')
    t=time.monotonic()
    with out.open('wb') as o,err.open('wb') as e:
        p=subprocess.run(['runuser','-u','dotfixture','--','/opt/dot/bin/dot',*args],stdout=o,stderr=e,timeout=3600 if n<120000 else 43200)
    dt=time.monotonic()-t
    metrics=[json.loads(x.read_text()) for x in sorted(set(METRICS.glob('*.json'))-prev)]
    (ROOT/(label+'.metrics.json')).write_text(json.dumps(metrics,sort_keys=True))
    clients=[m for m in metrics if m['role']=='client']; auth=[m for m in metrics if m['role']=='authority']
    def total(ms,k):return sum(m['counters'].get(k,0) for m in ms)
    info=dict(label=label,elapsed_seconds=dt,exit=p.returncode,ssh_sessions=len(auth),client_rx=total(clients,'transport_read_bytes'),client_tx=total(clients,'transport_write_bytes'),authority_rx=total(auth,'transport_read_bytes'),authority_tx=total(auth,'transport_write_bytes'),client_peak_rss_kib=max((m['max_rss_native'] for m in clients),default=0),authority_peak_rss_kib=max((m['max_rss_native'] for m in auth),default=0),stdout_bytes=out.stat().st_size)
    (ROOT/(label+'.summary.json')).write_text(json.dumps(info,sort_keys=True))
    print('SCALE_REPO_SAMPLE '+json.dumps(info,sort_keys=True),flush=True)
    assert p.returncode==0,(label,p.returncode,err.read_text()[:400])
    if PLAN:
        assert dt<=PLAN['phase_max_seconds'][label] and info['client_peak_rss_kib']<=PLAN['max_client_rss_kib'] and info['authority_peak_rss_kib']<=PLAN['max_authority_rss_kib'],('formal threshold',info)
    assert len(clients)==1 and all(m['exit']==0 and m['schema']=='dot-e4-metrics/2' for m in metrics),(label,'metrics')
    if remote is not None:assert (len(auth)>0)==remote,(label,auth[:1])
    assert info['client_rx']==info['authority_tx'] and info['client_tx']==info['authority_rx'],(label,'transport endpoints differ')
    return out,info

def load(phase):
    t=time.monotonic();manifest=ROOT/(phase+'.expected.jsonl')
    with tempfile.TemporaryFile(mode='w+',encoding='utf-8') as f:
        emit_fixture(n,phase,f,manifest);f.seek(0)
        subprocess.run(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1'],stdin=f,stdout=subprocess.DEVNULL,check=True,timeout=1800)
    rows={r['strand']:r for r in map(json.loads,manifest.open())}
    assert len(rows)==n+(n//100 if phase=='mixed' else 0)
    assert int(psql(f"SELECT count(*) FROM dot.strands WHERE repository_id='{repo}'"))==len(rows)
    plan=psql(f"EXPLAIN (ANALYZE,BUFFERS,FORMAT JSON) SELECT s.strand_id,CASE WHEN octet_length(s.name)<=4096 THEN s.name ELSE NULL END,s.head_seq,r.revision_id FROM dot.strands s LEFT JOIN dot.revisions r ON (r.repository_id,r.strand_id,r.seq)=(s.repository_id,s.strand_id,s.head_seq) WHERE s.repository_id='{repo}' ORDER BY s.strand_id LIMIT 200001")
    (ROOT/(phase+'.explain.json')).write_text(plan)
    print(f'SCALE_REPO_FIXTURE phase={phase} n={len(rows)} sha256={hashlib.sha256(manifest.read_bytes()).hexdigest()} elapsed={time.monotonic()-t:.3f}',flush=True)
    return rows

def validate(label,output,expected,updated,skipped,batches,info):
    t=time.monotonic()
    with output.open() as f:
        for i,sid in enumerate(sorted(expected)):
            item=json.loads(f.readline());want=expected[sid]
            assert item['type']=='member' and item['index']==i
            d=item['data']; assert d['strand_id']==sid and d['name']==want['name'] and d['path']==sid and d['target_revision_id']==want['revision'] and d['local_revision_id']==want['revision'] and d['state']=='READY',(label,i)
        last=json.loads(f.readline());assert last['type']=='complete' and last['status']=='OK' and last['local_state']=='READY' and not f.read(1)
    d=last['data']; assert d['repository_id']==repo and d['member_count']==len(expected) and d['updated']==updated and d['skipped']==skipped and not d['refresh_required']
    if batches is not None:
        assert (d['batch_sessions']>0)==batches
        assert info['ssh_sessions']==d['batch_sessions']+1,(label,info,d)
    # Independent expected paths and actual bytes. No skipped sample.
    assert {p.name for p in CLIENT.iterdir()}==set(expected)
    for sid,row in expected.items():
        root=CLIENT/sid;assert root.is_dir() and not root.is_symlink()
        assert {p.name for p in root.iterdir()}==set(row['files'])
        for path,(digest,size) in row['files'].items():
            f=root/path;assert f.is_file() and not f.is_symlink() and f.stat().st_size==size and hashlib.sha256(f.read_bytes()).hexdigest()==digest,(sid,path)
    print(f'SCALE_REPO_ORACLE phase={label} exact_members={len(expected)} batch_sessions={d["batch_sessions"]} elapsed={time.monotonic()-t:.3f}',flush=True)

def fs_sample(label):
    st=os.statvfs('/client-fs');db=Path('/client-fs/registry/registry.sqlite')
    seen=set(); own_bytes=0
    for root,dirs,files in os.walk('/client-fs'):
        for f in [root,*[os.path.join(root,x) for x in files]]:
            item=os.lstat(f);key=(item.st_dev,item.st_ino)
            if key not in seen:seen.add(key);own_bytes+=item.st_blocks*512
    if PLAN:assert own_bytes<=PLAN['max_owned_bytes'] and len(seen)<=PLAN['max_owned_inode_count'],('owned footprint exceeds plan',label,own_bytes,len(seen))
    print('SCALE_REPO_STORAGE '+json.dumps(dict(label=label,available_bytes=st.f_bavail*st.f_frsize,free_inodes=st.f_ffree,own_allocated_bytes=own_bytes,own_inodes=len(seen),db_bytes=db.stat().st_size,wal_bytes=(db.parent/'registry.sqlite-wal').stat().st_size if (db.parent/'registry.sqlite-wal').exists() else 0),sort_keys=True),flush=True)

base=load('seed')
fs_sample('before')
out,info=cli('initial',['clone','--remote','fixture','--repository',repo,'--workspace',str(CLIENT),'--format','jsonl'],True)
validate('initial',out,base,n,0,True,info)
fs_sample('initial')
out,_=cli('initial_registry_verify',['admin','registry','verify'],False)
assert out.read_text().strip()=='OK'
out,info=cli('status',['status','--workspace',str(CLIENT),'--format','jsonl'],False)
validate('status',out,base,0,0,None,info)
out,info=cli('unchanged',['update','--workspace',str(CLIENT),'--format','jsonl'],True)
validate('unchanged',out,base,0,n,False,info)
changed=load('mixed')
out,info=cli('mixed',['update','--workspace',str(CLIENT),'--format','jsonl'],True)
validate('mixed',out,changed,2*(n//100),n-n//100,True,info)
fs_sample('mixed')
out,info=cli('final_status',['status','--workspace',str(CLIENT),'--format','jsonl'],False)
validate('final_status',out,changed,0,0,None,info)
out,info=cli('registry_verify',['admin','registry','verify'],False)
assert out.read_text().strip()=='OK'
assert not list(Path('/client-fs/stage').iterdir())
if n==120000:
    assert os.getenv('DOT_SCALE_FORMAL')=='1'
    # With >100k actual roots, interrupt an otherwise unchanged collection
    # update only after the valid plan has been published and readiness is
    # deliberately cleared. We never kill a production process or claim a
    # partially executed update completed.
    dbpath='/client-fs/registry/registry.sqlite'
    def state():
        with sqlite3.connect(f'file:{dbpath}?mode=ro',uri=True,timeout=2) as c:
            row=c.execute('SELECT body FROM collection WHERE path=?',(str(CLIENT),)).fetchone()
            return json.loads(row[0])['ready'] if row else None
    assert state() is True
    with (ROOT/'resume-cut.stdout').open('wb') as out,(ROOT/'resume-cut.stderr').open('wb') as err:
        p=subprocess.Popen(['runuser','-u','dotfixture','--','/opt/dot/bin/dot','update','--workspace',str(CLIENT),'--format','jsonl'],stdout=out,stderr=err,start_new_session=True)
        deadline=time.monotonic()+600
        killed=False
        while time.monotonic()<deadline and p.poll() is None:
            if state() is False:
                os.killpg(p.pid,signal.SIGKILL);p.wait(timeout=30);killed=True;break
            time.sleep(0.03)
        if not killed:
            if p.poll() is None:os.killpg(p.pid,signal.SIGKILL);p.wait(timeout=30)
            raise RuntimeError('controlled resume cut not demonstrated')
    print('SCALE_REPO_RESUME_CUT verified plan published and READY false',flush=True)
    out,info=cli('exact_resume',['update','--workspace',str(CLIENT),'--format','jsonl'],True)
    validate('exact_resume',out,changed,0,len(changed),False,info)
    extra=CLIENT/'00000000-0000-4000-8fff-000000000001'
    assert not extra.exists();extra.mkdir()
    try:
        result=subprocess.run(['runuser','-u','dotfixture','--','/opt/dot/bin/dot','status','--workspace',str(CLIENT),'--format','summary'],capture_output=True,timeout=60)
        (ROOT/'extra-child.json').write_bytes(result.stdout)
        assert result.returncode!=0 and json.loads(result.stdout)['local_state']!='READY'
    finally:extra.rmdir()
    out,info=cli('recovered_status',['status','--workspace',str(CLIENT),'--format','jsonl'],False)
    validate('recovered_status',out,changed,0,0,None,info)
    assert not list(Path('/client-fs/stage').iterdir())

print(f'SCALE_REPO complete n={n} final={len(changed)}',flush=True)
