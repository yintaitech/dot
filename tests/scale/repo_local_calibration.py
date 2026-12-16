#!/usr/bin/env python3
"""Independent 1k/10k Repo-Local clone calibration, real disposable TLS/SSH/PG."""
import hashlib,json,os,sqlite3,subprocess,sys,tempfile,time
from pathlib import Path
from repo_fixture import repo_id,emit_fixture
assert os.getenv('DOT_E3_SSH_FIXTURE')=='1' and os.geteuid()==0
n=int(sys.argv[1]); assert n in (1000,10000)
ROOT=Path('/fixture/local-calibration'); ROOT.mkdir(mode=0o700)
CLIENT=Path('/client-fs/work/collection'); METRICS=Path('/var/lib/dot/e4-metrics')
repo=str(repo_id(n)); assert not CLIENT.exists()
def event(label,data): print(label+' '+json.dumps(data,sort_keys=True),flush=True)
def psql(sql): return subprocess.check_output(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1','-Atc',sql],text=True).strip()
def cli(label,args,remote=True,cwd=None):
    previous=set(METRICS.glob('*.json')); t=time.monotonic()
    p=subprocess.run(['runuser','-u','dotfixture','--','/opt/dot/bin/dot',*args],cwd=cwd,capture_output=True,timeout=900)
    elapsed=time.monotonic()-t
    (ROOT/(label+'.stdout')).write_bytes(p.stdout); (ROOT/(label+'.stderr')).write_bytes(p.stderr)
    records=[json.loads(x.read_text()) for x in sorted(set(METRICS.glob('*.json'))-previous)]
    (ROOT/(label+'.metrics.json')).write_text(json.dumps(records,sort_keys=True))
    clients=[r for r in records if r['role']=='client']; auth=[r for r in records if r['role']=='authority']
    def counter(ms,key): return sum(r['counters'].get(key,0) for r in ms)
    info=dict(n=n,label=label,elapsed_seconds=elapsed,exit=p.returncode,ssh_sessions=len(auth),client_rx=counter(clients,'transport_read_bytes'),client_tx=counter(clients,'transport_write_bytes'),authority_rx=counter(auth,'transport_read_bytes'),authority_tx=counter(auth,'transport_write_bytes'),client_peak_rss_kib=max((m['max_rss_native'] for m in clients),default=0),authority_peak_rss_kib=max((m['max_rss_native'] for m in auth),default=0))
    if clients:
        info.update(client_spans=clients[0]['spans'],client_counters=clients[0]['counters'],client_cpu_seconds=clients[0]['cpu_user_seconds']+clients[0]['cpu_system_seconds'],client_allocated_bytes=clients[0]['allocated_bytes'])
    event('REPO_LOCAL_SAMPLE',info)
    assert p.returncode==0,(label,p.returncode,p.stderr.decode(errors='replace')[:400],p.stdout[:400])
    assert len(clients)==1 and all(m['exit']==0 and m['schema']=='dot-e4-metrics/2' for m in records),(label,'metrics')
    assert bool(auth)==remote and info['client_rx']==info['authority_tx'] and info['client_tx']==info['authority_rx'],(label,'transport endpoints')
    return p.stdout,info

def load(phase):
    t=time.monotonic(); manifest=ROOT/(phase+'.expected.jsonl')
    with tempfile.TemporaryFile(mode='w+',encoding='utf-8') as f:
        emit_fixture(n,phase,f,manifest); f.seek(0)
        subprocess.run(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1'],stdin=f,stdout=subprocess.DEVNULL,check=True,timeout=900)
    rows={r['name']:r for r in map(json.loads,manifest.open())}
    assert len(rows)==n+(n//100 if phase=='mixed' else 0)
    assert int(psql(f"SELECT count(*) FROM dot.strands WHERE repository_id='{repo}'"))==len(rows)
    event('REPO_LOCAL_FIXTURE',dict(n=n,phase=phase,records=len(rows),sha256=hashlib.sha256(manifest.read_bytes()).hexdigest(),elapsed_seconds=time.monotonic()-t))
    return rows

def record(path):
    data=path.read_bytes(); payload=data[40:]; assert int.from_bytes(data[:8],'big')==len(payload) and hashlib.sha256(payload).digest()==data[8:40],path
    return json.loads(payload),data

def check_files(path,files):
    assert path.is_dir() and not path.is_symlink()
    assert {p.name for p in path.iterdir()}==set(files),path
    for name,(digest,size) in files.items():
        f=path/name; assert f.is_file() and not f.is_symlink() and f.stat().st_size==size and hashlib.sha256(f.read_bytes()).hexdigest()==digest,(path,name)

def verify(expected,initial=True):
    t=time.monotonic(); dot=CLIENT/'.dot'; c=sqlite3.connect(f'file:{dot}/registry.sqlite?mode=ro',uri=True)
    assert c.execute('pragma integrity_check').fetchone()==('ok',)
    assert c.execute('pragma user_version').fetchone()==(4,)
    assert {r[0] for r in c.execute("select name from sqlite_schema where type='table'")}=={'repo_meta','workspace','add_intent','checkout_intent'}
    instance,rid,seal_sha=c.execute('select instance_id,repository_id,init_seal_digest from repo_meta').fetchone()
    assert rid==repo
    assert c.execute('select count(*) from add_intent').fetchone()==(0,) and c.execute('select count(*) from checkout_intent').fetchone()==(0,)
    ready,_=record(dot/'ready'); seal,raw=record(dot/'publish-seal')
    # The Ready/SQLite seal binds the complete encoded record, not just its JSON payload.
    assert ready==dict(instance_id=instance,seal_digest=seal_sha),(ready,instance,seal_sha)
    assert hashlib.sha256(raw).hexdigest()==seal_sha,('encoded seal digest',seal_sha)
    assert seal['instance_id']==instance and seal['initial_count']==n,(seal,instance,n)
    actual=c.execute('select workspace_id,name,strand_id,phase,root_anchor from workspace').fetchall(); c.close()
    assert len(actual)==len(expected) and {row[1] for row in actual}==set(expected)
    assert {p.name for p in CLIENT.iterdir()}==set(expected)|{'.dot'}
    assert {p.name for p in (dot/'workspaces').iterdir()}=={r[0] for r in actual}
    files=0
    for wid,name,sid,phase,anchor in actual:
        wanted=expected[name]; assert phase=='REGISTERED' and sid==wanted['strand'],name
        live=CLIENT/name; stat=live.stat(); a=json.loads(anchor); assert int(a['inode'])==stat.st_ino and int(a['device'])==stat.st_dev,name
        slot=dot/'workspaces'/wid; state,_=record(slot/'state'); base=state['base']
        assert state['workspace_uuid']==wid and state['repository']==repo and state['strand']==sid and state['root_path']==name and state['phase']=='READY' and state['root']==a and state['pending'] is None,name
        assert base['revision']==wanted['revision'] and int(base['sequence'])==wanted['sequence'] and int(base['count'])==len(wanted['files']),name
        if initial: assert state['known_head']==dict(revision_id=wanted['revision'],sequence=str(wanted['sequence'])),name
        gen=slot/'generations'/base['generation']['id']; raw=(gen/'manifest').read_bytes(); assert hashlib.sha256(raw).hexdigest()==base['generation']['sha256']
        check_files(live,wanted['files']); check_files(gen/'files',wanted['files']); files+=len(wanted['files'])
    event('REPO_LOCAL_ORACLE',dict(n=n,initial=initial,exact_members=len(actual),exact_files_each_copy=files,verification_seconds=time.monotonic()-t))

def footprint():
    db=CLIENT/'.dot/registry.sqlite'; seen=set(); size=0
    for root,dirs,files in os.walk(CLIENT):
        for entry in [root,*[os.path.join(root,x) for x in files]]:
            st=os.lstat(entry); key=(st.st_dev,st.st_ino)
            if key not in seen: seen.add(key);size+=st.st_blocks*512
    event('REPO_LOCAL_STORAGE',dict(n=n,owned_allocated_bytes=size,owned_inodes=len(seen),db_bytes=db.stat().st_size,wal_bytes=(db.parent/'registry.sqlite-wal').stat().st_size if (db.parent/'registry.sqlite-wal').exists() else 0))

base=load('seed')
out,info=cli('clone',['clone',f'dotfixture@127.0.0.1:fixture/scale02-{n}.dot',str(CLIENT),'--format','json'])
result=json.loads(out); data=result['data']; assert result['status']=='OK' and data['local_state']=='READY' and data['repository_id']==repo and data['member_count']==n and info['ssh_sessions']==data['batch_sessions']+2
assert info['client_counters']['local_clone_member_rows']==n
verify(base); footprint()
out,_=cli('registry_verify',['admin','registry','verify'],False,CLIENT); assert out.strip()==b'OK'
# Post-clone independent operations, not a whole-repo refresh. Use same
# unchanged and 1%-advanced + 1%-new fixture as prior calibration.
cli('unchanged_update',['update','customer-000001','--format','json'],True,CLIENT)
changed=load('mixed'); existing='customer-000001'; newcomer=f'customer-{n+1:06d}'
cli('changed_update',['update',existing,'--format','json'],True,CLIENT)
cli('new_checkout',['checkout',newcomer,'--format','json'],True,CLIENT)
expected={**base,existing:changed[existing],newcomer:changed[newcomer]}; verify(expected,False)
# New directory managed independently, commit and verify exact authority bytes.
new=CLIENT/'calibration-add'; subprocess.run(['runuser','-u','dotfixture','--','mkdir',str(new)],check=True)
subprocess.run(['runuser','-u','dotfixture','--','sh','-c','printf "calibration synthetic\\n" > "$1/facts.md"','sh',str(new)],check=True)
cli('add',['add',new.name,'--format','json'],True,CLIENT)
commit,_=cli('commit',['commit',new.name,'-m','calibration synthetic','--format','json'],True,CLIENT)
assert b'ACCEPTED' in commit
assert psql(f"SELECT count(*) FROM dot.strands s JOIN dot.contents c USING(repository_id,strand_id) WHERE s.repository_id='{repo}' AND s.name='calibration-add' AND s.head_seq=1 AND c.bytes=convert_to(E'calibration synthetic\\n','UTF8')")=='1'
assert not list(CLIENT.parent.glob('.dot-init-*'))
event('REPO_LOCAL_CALIBRATION_COMPLETE',dict(n=n,clone_verified=n,post_clone_verified=len(expected),add_commit_verified=1))
