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
