"""DD-05 §3.2 maximum-history/max-metadata fixture, independent encoder.

A single repeated *exact* maximal metadata blob is re-expanded by SQL for
all 100,000 accepted headers; this is setup, not a compression claim or a
substitute for the actual complete public log read. No disabled constraints.
"""
import csv
from uuid import UUID
from golden import h, tag, u64, field, metadata, meta_binding
from e4_fixture import ident, bval

SEED='e4-max-metadata-history'
PREFIX='\"\\\n雪'
MESSAGE=PREFIX+'m'*(4096-len(PREFIX.encode()))
CONTEXT=PREFIX+'c'*(32768-len(PREFIX.encode()))


def emit_history(n, repo, owner, out, seed=SEED, strand_name='e4-max-metadata-history'):
    assert 1<=n<=100000
    assert strand_name in ('e4-max-metadata-history', 'e6-combined-history')
    strand=ident(seed,'strand',0);scope=repo.bytes+strand.bytes;own=owner.bytes
    base=ident(seed,'revision',0);aid=ident(seed,'asset',1);path=field(b'facts.bin')
    revtag=tag('DOT-REVISION-CHANGES-V2')+scope
    m=metadata(MESSAGE,CONTEXT); mb=meta_binding(m); md=h(tag('DOT-METADATA-BINDING-V1')+mb)
    prefix=f"'{repo}','{strand}'"
    hexsql=lambda v: "decode('"+v.hex()+"','hex')"
    out.write(f"SET ROLE dot_runtime; BEGIN;\nINSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES ({prefix},'{strand_name}',0);\n")
    out.write(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES ({prefix},0,'{base}',0,{hexsql(h(revtag+base.bytes+u64(0)+u64(0)+bytes(1)))});\n")
    # All FK checks remain enabled; self-reference within bulk INSERT is
    # checked at statement end and accepted-result association at commit.
    out.write('CREATE TEMP TABLE e4_headers(seq bigint, revision_id uuid, base_seq bigint, transaction_id uuid, request_id uuid, version_id uuid, content_digest bytea, change_digest bytea, input_digest bytea) ON COMMIT DROP;\nCOPY e4_headers FROM STDIN WITH (FORMAT csv);\n')
    writer=csv.writer(out,lineterminator='\n');old=None
    for seq in range(1,n+1):
        rev,tx,req,vid=(ident(seed,k,seq) for k in ('revision','transaction','request','version'))
        digest=h(b'a' if seq%2 else b'b');op=1 if old is None else 2
        previous=b'' if old is None else aid.bytes+old[0].bytes+old[1]+u64(1)
        manifest=h(tag('DOT-BASE-MANIFEST-V1')+scope+base.bytes+u64(seq-1)+u64(bool(old))+(path+previous if old else b''))
        descriptor=tag('DOT-ASSET-INPUT-V1')+scope+own+req.bytes+base.bytes+u64(seq-1)+manifest+b'\0\0'+u64(1)+path+bytes([op])+previous+digest+u64(1)
        inp=h(tag('DOT-INPUT-BINDING-V2')+h(descriptor)+md)
        prior=b'\0' if old is None else b'\1'+old[0].bytes
        commitment=h(revtag+rev.bytes+u64(seq)+u64(1)+b'\1'+tx.bytes+own+req.bytes+u64(seq-1)+inp+mb+aid.bytes+vid.bytes+bytes([op])+path+prior+b'\1'+digest+u64(1))
        writer.writerow((seq,rev,seq-1,tx,req,vid,bval(digest),bval(commitment),bval(inp)))
        base=rev;old=(vid,digest)
    out.write('\\.\n')
    out.write(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest) SELECT {prefix},seq,revision_id,base_seq,transaction_id,'{owner}',request_id,{hexsql(m)},1,change_digest FROM e4_headers ORDER BY seq;\n")
    out.write(f"INSERT INTO dot.assets VALUES ({prefix},'{aid}','facts.bin',1);\n")
    for blob in (b'a',b'b') if n>1 else (b'a',):out.write(f"INSERT INTO dot.contents VALUES ({prefix},{hexsql(h(blob))},1,{hexsql(blob)});\n")
    out.write(f"INSERT INTO dot.asset_versions SELECT {prefix},'{aid}',seq,version_id,1,content_digest FROM e4_headers ORDER BY seq;\nINSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by) SELECT {prefix},'{owner}',request_id,1,'ACCEPTED',input_digest,base_seq,seq,'{owner}' FROM e4_headers ORDER BY seq;\nUPDATE dot.strands SET head_seq={n} WHERE repository_id='{repo}' AND strand_id='{strand}';\nCOMMIT; RESET ROLE;\n")
    return strand
