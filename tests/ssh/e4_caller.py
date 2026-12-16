#!/usr/bin/env python3
"""Disposable E4 actual CLI trials. Synthetic loader is setup, never a trial."""
import hashlib
import json
import os
from pathlib import Path
import pwd
import resource
import statistics
import subprocess
import sys
import tempfile
import time
from uuid import UUID

sys.path.insert(0, str(Path(__file__).parents[1] / 'oracle'))
from e4_fixture import sql_fixture

assert os.getenv('DOT_E3_SSH_FIXTURE') == '1' and os.geteuid() == 0
assert len(sys.argv)==2 and sys.argv[1] in ('smoke','wire','base','base-tail','cardinality')
MODE=sys.argv[1]
UID=pwd.getpwnam('dotfixture')
USER=UID.pw_name
WORK=Path('/client-fs/work')
METRICS=Path('/var/lib/dot/e4-metrics')
EVIDENCE=Path('/fixture/e4-'+MODE); EVIDENCE.mkdir(mode=0o700)
OWNER=UUID('00000000-0000-4000-8000-000000000003')


def query(sql):
    return subprocess.check_output(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1','-Atc',sql],text=True).strip()


REPO=UUID(query("SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'"))
serial=0
samples=[]


def cli(label, args, root=None, measured=False, trial=None, raw=False):
    global serial
    serial+=1
    argv=['runuser','-u',USER,'--','/opt/dot/bin/dot',*args,*(['--output','-'] if raw else ['--format','json'])]
    previous=set(METRICS.glob('*.json')) if METRICS.exists() else set()
    begin=time.monotonic(); usage0=resource.getrusage(resource.RUSAGE_CHILDREN)
    result=None; failure=None
    try:
        result=subprocess.run(argv,cwd=root,capture_output=True,timeout=910)
    except subprocess.TimeoutExpired as e:
        failure='TIMEOUT'; stdout=e.stdout or b''; stderr=e.stderr or b''
    else:
        stdout,stderr=result.stdout,result.stderr
        if result.returncode: failure=f'EXIT_{result.returncode}'
    elapsed=time.monotonic()-begin; usage1=resource.getrusage(resource.RUSAGE_CHILDREN)
    metrics=[]
    for p in sorted(set(METRICS.glob('*.json'))-previous) if METRICS.exists() else []:
        metrics.append(json.loads(p.read_text()))
    record=dict(label=label,trial=trial,measured=measured,elapsed_seconds=elapsed,exit=result.returncode if result else None,failure=failure,stdout_bytes=len(stdout),stderr_bytes=len(stderr),client_child_cpu_seconds=usage1.ru_utime+usage1.ru_stime-usage0.ru_utime-usage0.ru_stime,metrics=metrics)
    stem=EVIDENCE/f'{serial:04}-{label}'
    stem.with_suffix('.stdout').write_bytes(stdout); stem.with_suffix('.stderr').write_bytes(stderr); stem.with_suffix('.json').write_text(json.dumps(record,sort_keys=True))
    if measured:
        samples.append(record); print('E4_SAMPLE '+json.dumps(record,sort_keys=True),flush=True)
    if failure:
        # Synthetic fixture only; print bounded JSON status, not raw asset bytes.
        try: print('E4_FAILURE_STATUS '+json.dumps({k:v for k,v in json.loads(stdout).items() if k in ('status','local_state','authority_outcome','reason')}),flush=True)
        except (ValueError,AttributeError): pass
        raise RuntimeError(f'{label} {failure}; recorded {stem.name}')
    if MODE!='smoke':
        # Tagged fixture is required for full measurements; don't quietly pass
        # with the uninstrumented executable or missing authority output.
        assert any(m['role']=='client' for m in metrics), (label,'no client metrics')
        assert any(m['role']=='authority' for m in metrics), (label,'no authority metrics')
        # Successful real SSH exchanges must agree at opposite plaintext
        # pipe endpoints. Exclude internal replay buffers by construction.
        assert all(m['schema']=='dot-e4-metrics/2' and m['exit']==0 for m in metrics), (label,metrics)
        def totals(role):
            return tuple(sum(m['counters'].get(k,0) for m in metrics if m['role']==role)
                         for k in ('transport_read_bytes','transport_write_bytes'))
        client,authority=totals('client'),totals('authority')
        assert client==(authority[1],authority[0]) and min(client)>0,(label,client,authority)
        if MODE=='wire' and measured:
            print('E4_WIRE_BALANCED '+json.dumps(dict(label=label,client_read=client[0],client_write=client[1],authority_read=authority[0],authority_write=authority[1])),flush=True)

    return stdout if raw else json.loads(stdout)


def fixture(n,assets,trial,suffix):
    seed=f'e4-{MODE}-{n}-{assets}-{trial}-{suffix}'
    start=time.monotonic()
    with tempfile.TemporaryFile(mode='w+',encoding='utf-8') as f:
        summary=sql_fixture(n,assets,REPO,OWNER,seed,f,EVIDENCE/(seed+'.json'))
        f.seek(0); subprocess.run(['psql','-X','-U','postgres','-v','ON_ERROR_STOP=1'],stdin=f,stdout=subprocess.DEVNULL,check=True,timeout=900)
    elapsed=time.monotonic()-start
    sc=summary['strand']
    # Physical numbers are whole DB relations (including fixture overhead),
    # not per-Strand size. Per-Strand logical rows and content are independent.
    sizes=query("SELECT json_object_agg(relname,json_build_object('heap',pg_relation_size(oid),'indexes',pg_indexes_size(oid),'total',pg_total_relation_size(oid))) FROM pg_class WHERE relnamespace='dot'::regnamespace AND relkind='r'")
    observed=query(f"SELECT head_seq, (SELECT count(*) FROM dot.asset_versions WHERE repository_id='{REPO}' AND strand_id='{sc}'), (SELECT coalesce(sum(byte_length),0) FROM dot.contents WHERE repository_id='{REPO}' AND strand_id='{sc}') FROM dot.strands WHERE repository_id='{REPO}' AND strand_id='{sc}'")
    assert tuple(map(int,observed.split('|')))==(n,summary['transitions'],summary['unique_bytes'])
    compact={k:v for k,v in summary.items() if k!='manifest'}
    compact.update(setup_seconds=elapsed,whole_db_relation_bytes=json.loads(sizes))
    print('E4_FIXTURE '+json.dumps(compact,sort_keys=True),flush=True)
    scope=['--remote','fixture','--repository',str(REPO),'--strand',sc]
    # Full verifier validates historical bytes and structure. Before timing,
    # exact pinned manifest and independent checkout byte tree are required.
    verified=cli('verify',['verify',*scope]); assert verified['status']=='OK',verified
    initial=cli('initial_manifest',['show',*scope,'--revision',summary['revision']])
    expected=summary['manifest']; actual=decode_manifest(initial)
    assert actual==expected,'initial manifest mismatch'
    return summary,scope


def decode_manifest(out):
    assert out['status']=='OK'
    return {v['path']:dict(asset=v['asset_id'],version=v['version_id'],sha256=v['content']['digest'],size=int(v['content']['length'])) for v in out['data']['manifest']}


def check_tree(root,manifest):
    actual={str(p.relative_to(root)):hashlib.sha256(p.read_bytes()).hexdigest() for p in root.rglob('*') if p.is_file()}
    assert actual=={k:v['sha256'] for k,v in manifest.items()}, 'materialized bytes differ'


def checkout(s,scope,root,label,measured,trial):
    # Regular smoke now initializes one Repository, then operates on its
    # exact named Strand. Historical E4 timings are not comparable to this.
    member=query(f"SELECT name FROM dot.strands WHERE repository_id='{REPO}' AND strand_id='{s['strand']}'")
    assert member
    out=cli(label,['clone','dotfixture@127.0.0.1:fixture/operator-bootstrap-fixture.dot',str(root)],measured=measured,trial=trial)
    assert out['status']=='OK' and out['data']['local_state']=='READY'
    root=root/member
    status=cli('checkout_pin',['status'],root=root)
    assert status['status']=='OK' and status['data']['base_revision_id']==s['revision']
    check_tree(root,s['manifest'])
    return root


def pin(s,scope,trial):
    path=sorted(s['manifest'])[0]; expected=s['manifest'][path]
    raw=cli('pinned_version',['show',*scope,'--revision',s['revision'],'--path',path],measured=True,trial=trial,raw=True)
    assert len(raw)==expected['size'] and hashlib.sha256(raw).hexdigest()==expected['sha256']


def edit(root,manifest,count,trial):
    new=dict(manifest)
    for path in sorted(manifest)[:count]:
        original=manifest[path]; data=hashlib.shake_256(f'e4-trial/{trial}/{path}'.encode()).digest(original['size'])
        assert hashlib.sha256(data).hexdigest()!=original['sha256']
        target=root/path;target.write_bytes(data);os.chown(target,UID.pw_uid,UID.pw_gid)
        new[path]=dict(original,sha256=hashlib.sha256(data).hexdigest())
    return new


def commit(s,scope,root,count,trial):
    expected=edit(root,s['manifest'],count,trial)
    out=cli('commit_'+str(count),['commit','-m',f'E4 measured {count} change(s)'],root=root,measured=True,trial=trial)
    assert out['authority_outcome']=='ACCEPTED' and out['local_state']=='READY'
    assert int(out['accepted']['sequence'])==s['revisions']+1
    sc=s['strand']; observed=query(f"SELECT head_seq,(SELECT change_count FROM dot.revisions WHERE repository_id='{REPO}' AND strand_id='{sc}' AND seq={s['revisions']+1}) FROM dot.strands WHERE repository_id='{REPO}' AND strand_id='{sc}'")
    assert tuple(map(int,observed.split('|')))==(s['revisions']+1,count)
    check_tree(root,expected)
    # Independently verify new accepted snapshot (not just local bytes).
    after=decode_manifest(cli('post_show',['show',*scope,'--revision',out['accepted']['revision_id']]))
    assert set(after)==set(expected)
    changed=set(sorted(expected)[:count])
    for path,want in expected.items():
        got=after[path]; assert got['asset']==want['asset'] and got['sha256']==want['sha256'] and got['size']==want['size']
        assert (got['version']!=want['version'])==(path in changed)
    cli('post_verify',['verify',*scope])
    return expected


def base_trials(n,assets,reps=None):
    for rep in (reps if reps is not None else range(1 if MODE in ('smoke','wire') else 6)):
        trial=f'{n}/{assets}/{MODE if MODE in ("smoke","wire") else "warmup" if rep==0 else rep}'
        s,scope=fixture(n,assets,rep,'one'); root=WORK/f'e4-{MODE}-{n}-{assets}-{rep}-one'; other=WORK/f'e4-{MODE}-{n}-{assets}-{rep}-update'
        root=checkout(s,scope,root,'checkout',True,trial); other=checkout(s,scope,other,'checkout_setup',False,trial)
        pin(s,scope,trial); expected=commit(s,scope,root,1,trial)
        update=cli('update_one',['update'],root=other,measured=True,trial=trial)
        assert update['status']=='OK' and update['local_state']=='READY' and int(update['data']['sequence'])==n+1
        check_tree(other,expected)
        s,scope=fixture(n,assets,rep,'five'); root=WORK/f'e4-{MODE}-{n}-{assets}-{rep}-five'
        root=checkout(s,scope,root,'checkout_setup',False,trial);commit(s,scope,root,5,trial)


def main():
    print('E4_ENV '+json.dumps(dict(mode=MODE,uname=os.uname()._asdict() if hasattr(os.uname(),'_asdict') else list(os.uname()),cpu=os.cpu_count(),pg=query('SHOW server_version'),fsync=query('SHOW fsync'),synchronous_commit=query('SHOW synchronous_commit'),python=sys.version,cache='normal warm environment; no cache flushing')),flush=True)
    if MODE in ('smoke','wire'):base_trials(20,12)
    elif MODE=='base':
        for n in (100,1000,10000):base_trials(n,200)
    elif MODE=='base-tail':
        # Resume only unmeasured reps after the original setup RETRYABLE.
        # Separate new-container warmup; original evidence stays unchanged.
        base_trials(10000,200,[0,2,3,4,5])
    else:
        for n in (1000,10000):
            s,scope=fixture(n,10000,0,'cardinality')
            for rep in range(6):pin(s,scope,f'{n}/10000/{"warmup" if rep==0 else rep}')
    for label in sorted({s['label'] for s in samples}):
        for profile in sorted({s['trial'].rsplit('/',1)[0] for s in samples}):
            vals=[s['elapsed_seconds'] for s in samples if s['label']==label and s['trial'].startswith(profile+'/') and not s['trial'].endswith('/warmup')]
            if vals:print('E4_AGGREGATE '+json.dumps(dict(label=label,profile=profile,n=len(vals),median_seconds=statistics.median(vals),min_seconds=min(vals),max_seconds=max(vals))),flush=True)
    print(f'E4_{MODE.upper()} complete samples={len(samples)}',flush=True)

if __name__=='__main__': main()
