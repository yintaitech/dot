#!/usr/bin/env python3
"""Independent synthetic whole-repo fixture and exact expected manifest. No Dot code."""
import csv, hashlib, json, shutil, sys, tempfile
from pathlib import Path
from uuid import UUID
sys.path.insert(0,str(Path(__file__).parents[1]/'oracle'))
from e4_fixture import ident, bval, TABLES
from golden import h, tag, u64, field, metadata, meta_binding, inp

OWNER=UUID('00000000-0000-4000-8000-000000000003')
def repo_id(n): return ident(f'scale02-{n}','repo',0)
def workload(n, phase, emit):
    repo=repo_id(n)
    for i in range(1,n+(n//100 if phase=='mixed' else 0)+1):
        key=f'scale02-{n}-customer-{i}'
        sid=ident(key,'strand',0); now=i>n
        seed=phase=='seed' or now
        advance=phase=='mixed' and i<=n//100
        name=f'customer-{i:06d}'
        p=(str(repo),str(sid)); scope=repo.bytes+sid.bytes
        base=ident(key,'revision',0)
        if seed:
            emit('strands',(*p,name,0))
            emit('revisions',(*p,0,str(base),None,None,None,None,None,0,bval(h(tag('DOT-REVISION-CHANGES-V2')+scope+base.bytes+u64(0)+u64(0)+b'\0'))))
        # 99% single 128 B original file; every 100th customer 4 files/3 revisions.
        width=4 if i%100==0 else 1
        initial=3 if width==4 else 1
        live={}; seen=set()
        for seq in range(1,initial+int(advance)+1):
            changed=range(width) if seq==1 else range(1)
            rev,tx,req=(ident(key,k,seq) for k in ('revision','transaction','request'))
            before=h(tag('DOT-BASE-MANIFEST-V1')+scope+base.bytes+u64(seq-1)+u64(len(live))+b''.join(field(path.encode())+a.bytes+v.bytes+d+u64(size) for path,(a,v,d,size) in sorted(live.items())))
            records=[]; commitments=[]
            write=seed or seq>initial
            for slot in changed:
                path=f'facts-{slot}.bin'; old=live.get(path); op=1 if old is None else 2
                aid=ident(key,'asset',slot); vid=ident(key,'version',seq*10+slot)
                data=hashlib.shake_256(f'{key}/{slot}/{seq}'.encode()).digest(128 if width==1 else 1024*(slot+1))
                digest=h(data);size=len(data)
                prior=b'\0' if old is None else b'\1'+old[1].bytes
                prior_entry=b'' if old is None else old[0].bytes+old[1].bytes+old[2]+u64(old[3])
                k=field(path.encode());new=digest+u64(size)
                records.append((path,k+bytes([op])+prior_entry+new))
                commitments.append((aid.bytes,aid.bytes+vid.bytes+bytes([op])+k+prior+b'\1'+new))
                if write:
                    if op==1: emit('assets',(*p,str(aid),path,seq))
                    if digest not in seen:emit('contents',(*p,bval(digest),size,bval(data)))
                    emit('asset_versions',(*p,str(aid),seq,str(vid),1,bval(digest)))
                seen.add(digest); live[path]=(aid,vid,digest,size)
            desc=tag('DOT-ASSET-INPUT-V1')+scope+OWNER.bytes+req.bytes+base.bytes+u64(seq-1)+before+b'\0\0'+u64(len(records))+b''.join(r for _,r in sorted(records))
            m=metadata(f'{name} window {seq}',None); binding=inp(h(desc),m)
            commitment=h(tag('DOT-REVISION-CHANGES-V2')+scope+rev.bytes+u64(seq)+u64(len(records))+b'\1'+tx.bytes+OWNER.bytes+req.bytes+u64(seq-1)+binding+meta_binding(m)+b''.join(r for _,r in sorted(commitments)))
            if write:
                emit('revisions',(*p,seq,str(rev),seq-1,str(tx),str(OWNER),str(req),bval(m),len(records),bval(commitment)))
                emit('request_results',(*p,str(OWNER),str(req),1,'ACCEPTED',bval(binding),seq-1,seq,str(OWNER)))
            base=rev
        if seed or advance:emit('heads',(*p,initial+int(advance)))
        yield dict(index=i,strand=str(sid),name=name,revision=str(base),sequence=initial+int(advance),files={path:[d.hex(),size] for path,(_,_,d,size) in live.items()})

def emit_fixture(n,phase,out,manifest):
    assert n in (1000,10000,120000) and phase in ('seed','mixed')
    repo=repo_id(n)
    with tempfile.TemporaryDirectory(prefix='dot-scale-') as d:
        tables={**TABLES,'heads':'repository_id,strand_id,seq'}
        files={t:open(Path(d)/t,'w+',newline='',encoding='utf-8') for t in tables}
        try:
            writers={t:csv.writer(f,lineterminator='\n') for t,f in files.items()}
            with manifest.open('w') as m:
                for row in workload(n,phase,lambda t,r:writers[t].writerow(r)):
                    m.write(json.dumps(row,sort_keys=True)+'\n')
            if phase=='seed':
                out.write(f"SET ROLE dot_bootstrap; BEGIN; INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES ('{repo}','scale02-{n}','00000000-0000-4000-8000-0000000000f1'); INSERT INTO dot.repository_grants VALUES ('{repo}','{OWNER}',3); COMMIT; RESET ROLE;\n")
            out.write('SET ROLE dot_runtime; BEGIN;\n')
            for t,cols in TABLES.items():
                out.write(f'COPY dot.{t} ({cols}) FROM STDIN WITH (FORMAT csv);\n');files[t].seek(0);shutil.copyfileobj(files[t],out);out.write('\\.\n')
            out.write('CREATE TEMP TABLE scale_heads(repository_id uuid,strand_id uuid,seq bigint) ON COMMIT DROP; COPY scale_heads FROM STDIN WITH (FORMAT csv);\n')
            files['heads'].seek(0);shutil.copyfileobj(files['heads'],out);out.write('\\.\nUPDATE dot.strands s SET head_seq=h.seq FROM scale_heads h WHERE (s.repository_id,s.strand_id)=(h.repository_id,h.strand_id); COMMIT; RESET ROLE;\n')
        finally:
            for f in files.values():f.close()
