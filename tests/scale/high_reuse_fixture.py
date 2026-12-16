"""Three independent maximum logical snapshots, each with intra-scope reuse."""
import csv,hashlib,sys,tempfile,shutil
from pathlib import Path
from uuid import UUID
sys.path.insert(0,str(Path(__file__).parents[1]/'oracle'))
from e4_fixture import ident,bval,TABLES
from golden import h,tag,u64,field,metadata,meta_binding,inp
repo=UUID('00000000-0000-4000-8aad-000000000001')
owner=UUID('00000000-0000-4000-8000-000000000003')
out=sys.stdout
with tempfile.TemporaryDirectory() as d:
    files={t:open(Path(d)/t,'w+',newline='',encoding='utf-8') for t in TABLES}
    try:
        w={t:csv.writer(f,lineterminator='\n') for t,f in files.items()}
        out.write(f"SET ROLE dot_bootstrap; BEGIN; INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES ('{repo}','scale-high-reuse','00000000-0000-4000-8000-0000000000f1'); INSERT INTO dot.repository_grants VALUES ('{repo}','{owner}',3); COMMIT; RESET ROLE;\n")
        for i in range(1,4):
            sid=UUID(f'00000000-0000-4000-8aae-{i:012x}')
            seed=f'scale-high-reuse-{i}';p=(str(repo),str(sid));scope=repo.bytes+sid.bytes
            genesis=ident(seed,'revision',0);rev=UUID(f'00000000-0000-4000-8aaf-{i:012x}');tx,req=(ident(seed,k,1) for k in ('transaction','request'))
            data=hashlib.shake_256(seed.encode()).digest(16*1024*1024);digest=h(data);size=len(data)
            w['strands'].writerow((*p,seed,0));w['revisions'].writerow((*p,0,str(genesis),None,None,None,None,None,0,bval(h(tag('DOT-REVISION-CHANGES-V2')+scope+genesis.bytes+u64(0)+u64(0)+b'\0'))))
            w['contents'].writerow((*p,bval(digest),size,bval(data)))
            records=[];commitments=[]
            for slot in range(16):
                path=f'asset-{slot:02}.bin';a=ident(seed,'asset',slot);v=ident(seed,'version',slot);k=field(path.encode());new=digest+u64(size)
                records.append((path,k+b'\1'+new));commitments.append((a.bytes,a.bytes+v.bytes+b'\1'+k+b'\0\1'+new))
                w['assets'].writerow((*p,str(a),path,1));w['asset_versions'].writerow((*p,str(a),1,str(v),1,bval(digest)))
            before=h(tag('DOT-BASE-MANIFEST-V1')+scope+genesis.bytes+u64(0)+u64(0))
            desc=tag('DOT-ASSET-INPUT-V1')+scope+owner.bytes+req.bytes+genesis.bytes+u64(0)+before+b'\0\0'+u64(16)+b''.join(x[1] for x in sorted(records))
            m=metadata(seed,None);binding=inp(h(desc),m)
            change=h(tag('DOT-REVISION-CHANGES-V2')+scope+rev.bytes+u64(1)+u64(16)+b'\1'+tx.bytes+owner.bytes+req.bytes+u64(0)+binding+meta_binding(m)+b''.join(x[1] for x in sorted(commitments)))
            w['revisions'].writerow((*p,1,str(rev),0,str(tx),str(owner),str(req),bval(m),16,bval(change)))
            w['request_results'].writerow((*p,str(owner),str(req),1,'ACCEPTED',bval(binding),0,1,str(owner)))
        out.write('SET ROLE dot_runtime; BEGIN;\n')
        for t,cols in TABLES.items():
            out.write(f'COPY dot.{t} ({cols}) FROM STDIN WITH (FORMAT csv);\n');files[t].seek(0);shutil.copyfileobj(files[t],out);out.write('\\.\n')
        out.write(f"UPDATE dot.strands SET head_seq=1 WHERE repository_id='{repo}'; COMMIT; RESET ROLE;\n")
    finally:
        for f in files.values():f.close()
