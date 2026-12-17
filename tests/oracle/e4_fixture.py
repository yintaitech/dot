"""Deterministic, independent DD-05 E4 history loader (disposable PG only).

No Dot packages; direct fixture insertion is setup, never accepted-CLI evidence.
Genesis, full descriptor binding, transitions and stored commitments are encoded
from the frozen golden specification. COPY retains all actual SQL constraints.
"""
import argparse
import csv
import hashlib
import json
from pathlib import Path
import shutil
import sys
import tempfile
from uuid import UUID, uuid5

from golden import h, tag, u64, field, metadata, meta_binding, inp

TABLES = {
    'strands': 'repository_id,strand_id,name,head_seq',
    'revisions': 'repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest',
    'request_results': 'repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by',
    'assets': 'repository_id,strand_id,asset_id,path,created_seq',
    'contents': 'repository_id,strand_id,digest,byte_length,bytes',
    'asset_versions': 'repository_id,strand_id,asset_id,seq,version_id,kind,digest',
}
NS = UUID('6ba7b814-9dad-11d1-80b4-00c04fd430c8')


def ident(name, kind, index):
    # Deterministic synthetic UUIDs must have the real CLI's v4/variant bits.
    return UUID(bytes=uuid5(NS, f'dot-e4/{name}/{kind}/{index}').bytes, version=4)


def content(slot, generation):
    # Deterministic mixed 1/4/16 KiB incompressible data from a bounded pool;
    # reuse is intentional and quantified. Adjacent generations differ.
    size = (1024, 4096, 16384)[slot % 3]
    key = f'dot-e4-content/{slot % 96}/{generation % 31}'.encode()
    return hashlib.shake_256(key).digest(size)


def bval(raw):
    return '\\x' + raw.hex() if raw is not None else None


def generate(n, cardinality, repo, owner, name, emit, fixed=False, message=None):
    if fixed:
        if not (1 <= n <= 100000 and 1 <= cardinality <= 1000 and n*cardinality <= 1000000):
            raise ValueError("fixed history fixture outside registered envelope")
    elif not (1 <= n <= 100000 and 5 <= cardinality <= 10000 and n >= (cardinality+999)//1000):
        raise ValueError('fixture outside registered envelope')
    strand = ident(name, 'strand', 0)
    scope = repo.bytes + strand.bytes
    pfx = (str(repo), str(strand))
    own = owner.bytes
    revtag = tag('DOT-REVISION-CHANGES-V2') + scope
    base = ident(name, 'revision', 0)
    live, encoded, seen = {}, {}, {}
    slots, generations = {}, {}
    transition_count, logical_bytes, metadata_bytes = 0, 0, 0
    distribution = {str(k): 0 for k in ((1,) if fixed else (1024, 4096, 16384))}
    checkpoints = []
    emit('strands', (*pfx, name, 0))
    emit('revisions', (*pfx, 0, str(base), None, None, None, None, None, 0,
                       bval(h(revtag + base.bytes + u64(0) + u64(0) + b'\0'))))
    seeded = 0
    for seq in range(1, n+1):
        before = h(tag('DOT-BASE-MANIFEST-V1') + scope + base.bytes + u64(seq-1) + u64(len(live)) + b''.join(encoded[p] for p in sorted(encoded)))
        if seeded < cardinality:
            changes = [(slot, f'group-{slot//100:03}/asset-{slot:05}-a.bin', 1) for slot in range(seeded, min(seeded+1000, cardinality))]
            seeded += len(changes)
        elif fixed:
            changes = [(i, slots[i], 2) for i in range(cardinality)]
        else:
            # Three modifications and one delete/add pair keep live count fixed.
            slot = 3 + (seq % (cardinality-3))
            old = slots[slot]
            path = old[:-5] + ('b.bin' if old.endswith('a.bin') else 'a.bin')
            changes = [(i, slots[i], 2) for i in range(3)] + [(slot, old, 3), (slot, path, 1)]
        rev, tx, req = (ident(name, k, seq) for k in ('revision','transaction','request'))
        records, commitments, pending = [], [], []
        for idx, (slot,path,op) in enumerate(changes):
            prior = live.get(path)
            assert (prior is None) == (op == 1)
            aid = prior[0] if prior else ident(name,'asset',seq*1000+idx)
            vid = ident(name,'version',seq*1000+idx)
            key = field(path.encode())
            old = (prior[0].bytes + prior[1].bytes + prior[2] + u64(prior[3])) if prior else b''
            pr = b'\1' + prior[1].bytes if prior else b'\0'
            digest, size = None, 0
            if op != 3:
                generations[slot] = generations.get(slot,-1)+1
                data = (b"a" if generations[slot]%2 == 0 else b"b") if fixed else content(slot,generations[slot]); digest,size=h(data),len(data)
                assert prior is None or digest != prior[2]
                if digest not in seen:
                    seen[digest] = size
                    emit('contents', (*pfx,bval(digest),size,bval(data)))
                distribution[str(size)] += 1; logical_bytes += size
            new = digest + u64(size) if digest is not None else b''
            records.append((path.encode(),key+bytes([op])+old+new))
            commitments.append((aid.bytes,aid.bytes+vid.bytes+bytes([op])+key+pr+(b'\1'+new if digest is not None else b'\0')))
            if op == 1:
                emit('assets', (*pfx,str(aid),path,seq))
            emit('asset_versions', (*pfx,str(aid),seq,str(vid),2 if op==3 else 1,bval(digest)))
            pending.append((slot,path,op,aid,vid,digest,size))
        a = tag('DOT-ASSET-INPUT-V1')+scope+own+req.bytes+base.bytes+u64(seq-1)+before+b'\0\0'+u64(len(records))+b''.join(x[1] for x in sorted(records))
        m=metadata(message(seq) if message else f'E4 fixture {seq}',None); metadata_bytes+=len(m)
        binding=inp(h(a),m)
        commitment=h(revtag+rev.bytes+u64(seq)+u64(len(records))+b'\1'+tx.bytes+own+req.bytes+u64(seq-1)+binding+meta_binding(m)+b''.join(x[1] for x in sorted(commitments)))
        emit('revisions', (*pfx,seq,str(rev),seq-1,str(tx),str(owner),str(req),bval(m),len(records),bval(commitment)))
        emit('request_results', (*pfx,str(owner),str(req),1,'ACCEPTED',bval(binding),seq-1,seq,str(owner)))
        for slot,path,op,aid,vid,digest,size in pending:
            if op==3:
                del live[path]; del encoded[path]; del slots[slot]
            else:
                slots[slot]=path; live[path]=(aid,vid,digest,size)
                encoded[path]=field(path.encode())+aid.bytes+vid.bytes+digest+u64(size)
        base=rev; transition_count+=len(records)
        if fixed and seq in {1, max(1,n//2), n}:
            checkpoints.append(dict(sequence=seq, revision=str(rev), request=str(req), input_digest=binding.hex(), transaction=str(tx)))
    assert len(live)==cardinality and transition_count<=1000000
    manifest={p:{'asset':str(a),'version':str(v),'sha256':d.hex(),'size':size} for p,(a,v,d,size) in sorted(live.items())}
    summary = dict(seed=name,repository=str(repo),strand=str(strand),revision=str(base),revisions=n,live_assets=len(live),live_bytes=sum(x[3] for x in live.values()),transitions=transition_count,content_versions_by_size=distribution,logical_version_bytes=logical_bytes,unique_bytes=sum(seen.values()),unique_contents=len(seen),metadata_bytes=metadata_bytes,entries=len(live)+len({p.split('/')[0] for p in live}),manifest=manifest)
    if fixed:
        summary["checkpoints"] = checkpoints
    return summary


def sql_fixture(n,cardinality,repo,owner,name,output,summary_path,fixed=False,message=None):
    # The generator has no DB access. Temporary bounded spools place every
    # table in foreign-key order inside one transaction, no constraint override.
    with tempfile.TemporaryDirectory(prefix='e4-fixture-') as d:
        files={t:open(Path(d)/t,'w+',encoding='utf-8',newline='') for t in TABLES}
        try:
            writers={t:csv.writer(f,lineterminator='\n') for t,f in files.items()}
            summary=generate(n,cardinality,repo,owner,name,lambda t,r:writers[t].writerow(r),fixed=fixed,message=message)
            output.write('SET ROLE dot_runtime; BEGIN;\n')
            for t,columns in TABLES.items():
                output.write(f'COPY dot.{t} ({columns}) FROM STDIN WITH (FORMAT csv);\n'); files[t].seek(0); shutil.copyfileobj(files[t],output); output.write('\\.\n')
            output.write(f"UPDATE dot.strands SET head_seq={n} WHERE repository_id='{repo}' AND strand_id='{summary['strand']}';\nCOMMIT; RESET ROLE;\n")
            if summary_path is not None:
                summary_path.write_text(json.dumps(summary,sort_keys=True),encoding='utf-8')
            return summary
        finally:
            for f in files.values(): f.close()


if __name__=='__main__':
    p=argparse.ArgumentParser(); p.add_argument('--revisions',type=int,required=True); p.add_argument('--assets',type=int,required=True); p.add_argument('--repository',type=UUID,required=True); p.add_argument('--owner',type=UUID,required=True); p.add_argument('--seed',required=True); p.add_argument('--summary',type=Path,required=True); p.add_argument('--fixed',action='store_true'); a=p.parse_args()
    sql_fixture(a.revisions,a.assets,a.repository,a.owner,a.seed,sys.stdout,a.summary,fixed=a.fixed)
