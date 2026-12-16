"""Generate an independent exact-byte SQL fixture after the frozen R1.

Only for the isolated CI database. IDs, contents, paths and labels are fixed
synthetic inputs; not a production writer or Dot implementation.
"""
from golden import h, tag, u64, field, uid, metadata, meta_binding, inp
from uuid import UUID


def u(n):
    return "'" + str(UUID(bytes=uid(n))) + "'"


def blob(b):
    return "decode('" + b.hex() + "','hex')"


scope = uid(1) + uid(2)
prefix = u(1) + "," + u(2)
live = {"facts.md": (8, 9, b"hello\n")}
base_id = 6
print("SET ROLE dot_runtime; BEGIN;")
for seq, rev, tx, req, aid, vid, path, op, data in [
    (2, 20, 21, 22, 8, 23, "facts.md", 2, b"bye\n"),
    (3, 30, 31, 32, 8, 33, "facts.md", 3, None),
    (4, 40, 41, 42, 43, 44, "facts.md", 1, b"hello\n"),
    (5, 50, 51, 52, 53, 54, "empty.md", 1, b""),
]:
    base_manifest = tag("DOT-BASE-MANIFEST-V1") + scope + uid(base_id) + u64(seq-1) + u64(len(live))
    for p, (a, v, b) in sorted(live.items()):
        base_manifest += field(p.encode()) + uid(a) + uid(v) + h(b) + u64(len(b))
    old = live.get(path)
    record = field(path.encode()) + bytes([op])
    prior = b"\0"
    if old:
        a, v, b = old
        record += uid(a) + uid(v) + h(b) + u64(len(b))
        prior = b"\1" + uid(v)
    new = b"\0"
    if data is not None:
        record += h(data) + u64(len(data))
        new = b"\1" + h(data) + u64(len(data))
    a = tag("DOT-ASSET-INPUT-V1") + scope + uid(3) + uid(req) + uid(base_id) + u64(seq-1) + h(base_manifest) + b"\0\0" + u64(1) + record
    m = metadata(f"fixture R{seq}", None)
    input_digest = inp(h(a), m)
    commitment = h(tag("DOT-REVISION-CHANGES-V2") + scope + uid(rev) + u64(seq) + u64(1) + b"\1" + uid(tx) + uid(3) + uid(req) + u64(seq-1) + input_digest + meta_binding(m) + uid(aid) + uid(vid) + bytes([op]) + field(path.encode()) + prior + new)
    print(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest) VALUES ({prefix},{seq},{u(rev)},{seq-1},{u(tx)},{u(3)},{u(req)},{blob(m)},1,{blob(commitment)});")
    print(f"INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by) VALUES ({prefix},{u(3)},{u(req)},1,'ACCEPTED',{blob(input_digest)},{seq-1},{seq},{u(3)});")
    if op == 1:
        print(f"INSERT INTO dot.assets VALUES ({prefix},{u(aid)},'{path}',{seq});")
    if data is not None:
        print(f"INSERT INTO dot.contents VALUES ({prefix},{blob(h(data))},{len(data)},{blob(data)}) ON CONFLICT DO NOTHING;")
    print(f"INSERT INTO dot.asset_versions VALUES ({prefix},{u(aid)},{seq},{u(vid)},{2 if data is None else 1},{'NULL' if data is None else blob(h(data))});")
    if data is None:
        del live[path]
    else:
        live[path] = aid, vid, data
    base_id = rev
print(f"UPDATE dot.strands SET head_seq=5 WHERE repository_id={u(1)} AND strand_id={u(2)}; COMMIT; RESET ROLE;")

# Multiple records in one revision, independently ordered by path for the
# input digest and by raw Asset UUID for the storage commitment.
print("SET ROLE dot_runtime; BEGIN;")
for seq, rev, tx, req, changes in [
    (6, 60, 61, 62, [
        (65, 66, "keep.json", 1, b'{"keep":true}\n'),
        (63, 64, "binary.dat", 1, b"\x00\xff\x01"),
    ]),
    (7, 70, 71, 72, [
        (43, 73, "facts.md", 2, b"updated\n"),
        (53, 74, "empty.md", 3, None),
        (75, 76, "new.md", 1, b"hello\n"),
    ]),
]:
    base_manifest = tag("DOT-BASE-MANIFEST-V1") + scope + uid(base_id) + u64(seq-1) + u64(len(live))
    for p, (a, v, b) in sorted(live.items()):
        base_manifest += field(p.encode()) + uid(a) + uid(v) + h(b) + u64(len(b))
    descriptors, commitments = [], []
    for aid, vid, path, op, data in changes:
        old = live.get(path)
        record = field(path.encode()) + bytes([op])
        prior = b"\0"
        if old is not None:
            a, v, b = old
            record += uid(a) + uid(v) + h(b) + u64(len(b))
            prior = b"\1" + uid(v)
        new = b"\0"
        if data is not None:
            record += h(data) + u64(len(data))
            new = b"\1" + h(data) + u64(len(data))
        descriptors.append((path.encode(), record))
        commitments.append((uid(aid), uid(aid) + uid(vid) + bytes([op]) + field(path.encode()) + prior + new))
    a = tag("DOT-ASSET-INPUT-V1") + scope + uid(3) + uid(req) + uid(base_id) + u64(seq-1) + h(base_manifest) + b"\0\0" + u64(len(changes)) + b"".join(v for _,v in sorted(descriptors))
    m = metadata(f"  fixture R{seq}  ", "" if seq == 7 else None)
    input_digest = inp(h(a), m)
    commitment = h(tag("DOT-REVISION-CHANGES-V2") + scope + uid(rev) + u64(seq) + u64(len(changes)) + b"\1" + uid(tx) + uid(3) + uid(req) + u64(seq-1) + input_digest + meta_binding(m) + b"".join(v for _,v in sorted(commitments)))
    print(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest) VALUES ({prefix},{seq},{u(rev)},{seq-1},{u(tx)},{u(3)},{u(req)},{blob(m)},{len(changes)},{blob(commitment)});")
    print(f"INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by) VALUES ({prefix},{u(3)},{u(req)},1,'ACCEPTED',{blob(input_digest)},{seq-1},{seq},{u(3)});")
    for aid, vid, path, op, data in changes:
        if op == 1:
            print(f"INSERT INTO dot.assets VALUES ({prefix},{u(aid)},'{path}',{seq});")
        if data is not None:
            print(f"INSERT INTO dot.contents VALUES ({prefix},{blob(h(data))},{len(data)},{blob(data)}) ON CONFLICT DO NOTHING;")
        print(f"INSERT INTO dot.asset_versions VALUES ({prefix},{u(aid)},{seq},{u(vid)},{2 if data is None else 1},{'NULL' if data is None else blob(h(data))});")
        if data is None:
            del live[path]
        else:
            live[path] = aid, vid, data
    base_id = rev
print(f"UPDATE dot.strands SET head_seq=7 WHERE repository_id={u(1)} AND strand_id={u(2)}; COMMIT; RESET ROLE;")

# Real sibling Strand and a separate Repository. They deliberately contain
# the same logical path and bytes but independent IDs and content rows.
print("SET ROLE dot_bootstrap; BEGIN;")
print(f"INSERT INTO dot.repositories(repository_id,name,namespace_id) VALUES ({u(80)},'second repo','00000000-0000-4000-8000-0000000000f1');")
print(f"INSERT INTO dot.repository_grants VALUES ({u(80)},{u(3)},3); COMMIT; RESET ROLE;")
for repo, strand, genesis, rev, tx, req, aid, vid in [(1,81,82,83,84,85,86,87),(80,88,89,90,91,92,93,94)]:
    pfx = u(repo) + "," + u(strand)
    sc = uid(repo) + uid(strand)
    g = h(tag("DOT-REVISION-CHANGES-V2") + sc + uid(genesis) + u64(0) + u64(0) + b"\0")
    b = b"hello\n"
    base = h(tag("DOT-BASE-MANIFEST-V1") + sc + uid(genesis) + u64(0) + u64(0))
    a = tag("DOT-ASSET-INPUT-V1") + sc + uid(3) + uid(req) + uid(genesis) + u64(0) + base + b"\0\0" + u64(1) + field(b"facts.md") + b"\1" + h(b) + u64(len(b))
    m = metadata("sibling fixture", None)
    input_digest = inp(h(a),m)
    commitment = h(tag("DOT-REVISION-CHANGES-V2") + sc + uid(rev) + u64(1) + u64(1) + b"\1" + uid(tx) + uid(3) + uid(req) + u64(0) + input_digest + meta_binding(m) + uid(aid) + uid(vid) + b"\1" + field(b"facts.md") + b"\0\1" + h(b) + u64(len(b)))
    print("SET ROLE dot_runtime; BEGIN;")
    print(f"INSERT INTO dot.strands(repository_id,strand_id,name,head_seq) VALUES ({pfx},'isolated fixture',0);")
    print(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,change_count,change_digest) VALUES ({pfx},0,{u(genesis)},0,{blob(g)});")
    print(f"INSERT INTO dot.revisions(repository_id,strand_id,seq,revision_id,base_seq,transaction_id,owner_principal_id,request_id,metadata,change_count,change_digest) VALUES ({pfx},1,{u(rev)},0,{u(tx)},{u(3)},{u(req)},{blob(m)},1,{blob(commitment)});")
    print(f"INSERT INTO dot.request_results(repository_id,strand_id,owner_principal_id,request_id,outcome,reason,input_digest,base_seq,accepted_seq,decided_by) VALUES ({pfx},{u(3)},{u(req)},1,'ACCEPTED',{blob(input_digest)},0,1,{u(3)});")
    print(f"INSERT INTO dot.assets VALUES ({pfx},{u(aid)},'facts.md',1);")
    print(f"INSERT INTO dot.contents VALUES ({pfx},{blob(h(b))},{len(b)},{blob(b)});")
    print(f"INSERT INTO dot.asset_versions VALUES ({pfx},{u(aid)},1,{u(vid)},1,{blob(h(b))});")
    print(f"UPDATE dot.strands SET head_seq=1 WHERE repository_id={u(repo)} AND strand_id={u(strand)}; COMMIT; RESET ROLE;")

# Independent E4 fixture smoke piggybacks the existing isolated PG gate.
# Compare the generated manifest against the frozen test-only oracle.
from e4_fixture import sql_fixture
import json
import sys
from pathlib import Path
e4_summary = sql_fixture(20, 12, UUID(bytes=uid(1)), UUID(bytes=uid(3)), "e4-foundation-smoke", sys.stdout, None)
assert e4_summary == json.loads((Path(__file__).parents[2] / "internal/store/testdata/e4_fixture_smoke.json").read_text())
