"""Independent DD-01/DD-02 fixture encoder; no imports from Dot."""
from hashlib import sha256
from pathlib import Path
from struct import pack
from uuid import UUID
import json

def h(b): return sha256(b).digest()
def tag(s): return s.encode("ascii") + b"\0"
def u64(n): return pack(">Q", n)
def field(b): return u64(len(b)) + b
def uid(n): return UUID(f"00000000-0000-4000-8000-{n:012x}").bytes

def metadata(message, context):
    if message is None:
        return None
    return tag("DOT-COMMIT-METADATA-V1") + field(message.encode()) + (
        b"\0" if context is None else b"\1" + field(context.encode()))

def meta_binding(m):
    return b"\0" if m is None else b"\1" + u64(len(m)) + h(m)

def md(m): return h(tag("DOT-METADATA-BINDING-V1") + meta_binding(m))
def inp(a, m): return h(tag("DOT-INPUT-BINDING-V2") + a + md(m))

def vectors():
    scope = uid(1) + uid(2)
    content = h(b"hello\n")
    base = h(tag("DOT-BASE-MANIFEST-V1") + scope + uid(5) + u64(0) + u64(0))
    prefix = tag("DOT-ASSET-INPUT-V1") + scope + uid(3) + uid(4) + uid(5) + u64(0) + base + b"\0\0"
    a = prefix + u64(1) + field(b"facts.md") + b"\1" + content + u64(6)
    asset = h(a)
    revtag = tag("DOT-REVISION-CHANGES-V2") + scope
    genesis = h(revtag + uid(5) + u64(0) + u64(0) + b"\0")
    m = metadata("修改", None)
    revision = h(revtag + uid(6) + u64(1) + u64(1) + b"\1" + uid(7) + uid(3) + uid(4) + u64(0) + inp(asset,m) + meta_binding(m) + uid(8) + uid(9) + b"\1" + field(b"facts.md") + b"\0\1" + content + u64(6))
    result = dict(content=content, base=base, asset=asset, genesis=genesis, revision=revision)
    for i,(msg,ctx) in enumerate([(None,None),("修改",None),("修改",""),(" 修改 ",'{"evidence":"E1"}'),("修改",'{"evidence":"E1"}')]):
        m_i = metadata(msg,ctx)
        result[f"meta{i}"] = md(m_i)
        result[f"input{i}"] = inp(asset,m_i)
        result[f"descriptor{i}"] = h(tag("DOT-INPUT-DESCRIPTOR-V2") + field(a) + meta_binding(m_i))
    zero = h(prefix + u64(0))
    result.update(zero_asset=zero, zero_absent=inp(zero,None), zero_message=inp(zero,m))
    return {name: digest.hex() for name,digest in result.items()}

if __name__ == "__main__":
    rows = json.loads((Path(__file__).parents[1]/"fixtures/golden.json").read_text())
    assert len(rows) == 23 and len({r["name"] for r in rows}) == 23
    expected = {r["name"]: r["expected"] for r in rows}
    assert vectors() == expected, "canonical fixture mismatch"
    print("23/23 independent Python golden vectors match")
