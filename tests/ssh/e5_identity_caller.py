"""E5.3C M01–M03: real Dot CLI/SSH and independent read-only PG oracle.

Run after repo_local_fixture.sh in the disposable ext4/PG17 fixture.
The two existing repositories are bootstrap fixtures; only the public CLI
may add new Strands or accept history in this test.
"""
import hashlib
import json
import os
import pwd
from pathlib import Path
import subprocess
import uuid


assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1"
assert os.geteuid() == 0 and Path("/.dockerenv").exists()
CLIENT = pwd.getpwnam("dotfixture")
WORK = Path("/client-fs/work")
NAME = "E5-identity-customer"
ORIGINAL, MODIFIED, SIBLING = b"same content\n", b"modified once\n", b"separate repo\n"


def cli(*args, cwd=WORK, code=0, mode="json"):
    argv = ["runuser", "-u", CLIENT.pw_name, "--", "/opt/dot/bin/dot", *map(str, args)]
    if mode == "json":
        argv += ["--format", "json"]
    p = subprocess.run(argv, cwd=cwd, capture_output=True, timeout=120)
    assert p.returncode == code, (argv, p.returncode, p.stdout, p.stderr)
    if mode == "json":
        d = json.loads(p.stdout)
        assert d["schema"] == "dot-cli/1", d
        return d
    return p


def query(sql):
    return json.loads(subprocess.check_output([
        "psql", "-X", "-U", "postgres", "-d", "postgres", "-v",
        "ON_ERROR_STOP=1", "-Atc", sql,
    ], text=True, timeout=30))


def canonical_id(value):
    assert str(uuid.UUID(value)) == value, value
    return value


def scope_tuple(binding):
    return canonical_id(binding["repository_id"]), canonical_id(binding["strand_id"])


def selector(scope):
    return "repository_id='%s' AND strand_id='%s'" % tuple(map(canonical_id, scope))


def rows(scope, table):
    assert table in {"strands", "revisions", "assets", "asset_versions", "contents",
                     "request_results", "strand_creation_receipt"}
    where = selector(scope)
    if table == "strand_creation_receipt":
        where = where.replace(" AND strand_id=", " AND proposed_strand_id=")
    return query(
        f"SELECT coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text), '[]') "
        f"FROM dot.{table} t WHERE {where}"
    )


def history_rows(scope):
    return {t: rows(scope, t) for t in (
        "strands", "revisions", "assets", "asset_versions", "contents",
        "request_results", "strand_creation_receipt",
    )}


def bind(scope, root, revision, seq):
    out = cli("status", NAME, cwd=root)
    assert out["status"] == "OK" and out["local_state"] == "READY", out
    assert scope_tuple(out["scope"]) == scope, out
    assert (out["data"]["base_revision_id"], int(out["data"]["base_sequence"])) == (revision, seq), out
    assert (root / NAME).is_dir(), root
    return out


def head(scope, pin, sequence):
    observed = query(
        "SELECT to_jsonb(h) FROM "
        "(SELECT s.name,s.head_seq,r.revision_id FROM dot.strands s "
        "JOIN dot.revisions r USING(repository_id,strand_id) "
        f"WHERE repository_id='{scope[0]}' AND strand_id='{scope[1]}' AND r.seq=s.head_seq) h"
    )
    assert observed == {"name": NAME, "head_seq": sequence, "revision_id": pin}, observed


def clone(namespace, label):
    target = WORK / f"e5-identity-{label}"
    out = cli("clone", f"dotfixture@127.0.0.1:{namespace}/local-repo-fixture.dot", target)
    assert out["status"] == "OK" and out["data"]["local_state"] == "READY", out
    db_id = query(
        "SELECT to_jsonb(r.repository_id) FROM dot.repositories r "
        "JOIN dot.namespaces n USING(namespace_id) "
        f"WHERE n.name='{namespace}' AND r.name='local-repo-fixture'"
    )
    assert out["data"]["repository_id"] == canonical_id(db_id), out
    return target, db_id, canonical_id(out["data"]["instance_id"])


def add(root, repo):
    directory = root / NAME
    directory.mkdir(mode=0o700)
    os.chown(directory, CLIENT.pw_uid, CLIENT.pw_gid)
    out = cli("add", NAME, cwd=root)
    assert out["status"] == "OK" and out["local_state"] == "READY", out
    scope = scope_tuple(out["scope"])
    assert scope[0] == repo and out["data"]["sequence"] == "0", out
    pin = canonical_id(out["data"]["revision_id"])
    head(scope, pin, 0)
    bind(scope, root, pin, 0)
    receipt, = rows(scope, "strand_creation_receipt")
    assert receipt["outcome"] == "CREATED" and receipt["name"] == NAME, receipt
    assert receipt["genesis_revision_id"] == pin and receipt["proposed_strand_id"] == scope[1], receipt
    return scope, pin


def put(root, name, data):
    p = root / NAME / name
    p.write_bytes(data)
    os.chown(p, CLIENT.pw_uid, CLIENT.pw_gid)


def commit(root, scope, base, seq, message):
    out = cli("commit", NAME, "-m", message, cwd=root)
    assert out["authority_outcome"] == "ACCEPTED" and out["local_state"] == "READY", out
    assert scope_tuple(out["request"]) == scope, out
    receipt = out["accepted"]
    assert receipt["base_revision_id"] == base and int(receipt["sequence"]) == seq, out
    pin = canonical_id(receipt["revision_id"])
    head(scope, pin, seq)
    bind(scope, root, pin, seq)
    revisions = [r for r in rows(scope, "revisions") if r["seq"] == seq]
    assert len(revisions) == 1, revisions
    assert revisions[0]["revision_id"] == pin and revisions[0]["base_seq"] == seq - 1, revisions
    assert revisions[0]["request_id"] == out["request"]["request_id"], revisions
    assert revisions[0]["transaction_id"] == receipt["transaction_id"], revisions
    return pin


def manifest(root, scope, pin, seq):
    out = cli("show", NAME, "--revision", pin, cwd=root)
    assert out["status"] == "OK" and scope_tuple(out["scope"]) == scope, out
    assert out["revision_id"] == pin and int(out["sequence"]) == seq, out
    actual = out["data"]["manifest"]
    projected = query(
        "SELECT coalesce(jsonb_agg(jsonb_build_object("
        "'path',a.path,'asset_id',a.asset_id,'version_id',v.version_id,"
        "'content',jsonb_build_object('digest',encode(v.digest,'hex'),"
        "'length',c.byte_length::text)) ORDER BY a.path COLLATE \"C\"), '[]') "
        "FROM dot.assets a JOIN LATERAL (SELECT kind,version_id,digest "
        "FROM dot.asset_versions av "
        "WHERE (av.repository_id,av.strand_id,av.asset_id)=(a.repository_id,a.strand_id,a.asset_id) "
        f"AND av.seq<={seq} ORDER BY av.seq DESC LIMIT 1) v ON v.kind=1 "
        "JOIN dot.contents c ON (c.repository_id,c.strand_id,c.digest)=(a.repository_id,a.strand_id,v.digest) "
        f"WHERE a.repository_id='{scope[0]}' AND a.strand_id='{scope[1]}'"
    )
    assert actual == projected, (actual, projected)
    assert len({x["path"] for x in actual}) == len(actual), actual
    return {x["path"]: x for x in actual}


def content(row, data):
    digest = hashlib.sha256(data).hexdigest()
    assert row["content"] == {"digest": digest, "length": str(len(data))}, row
    for key in ("asset_id", "version_id"):
        assert uuid.UUID(canonical_id(row[key])).version == 4, row
        assert row[key].replace("-", "") != digest, row


def raw(root, *selection):
    return cli("show", NAME, *selection, "--output", "-", cwd=root, mode="raw").stdout


def main():
    a, repo_a, instance_a = clone("fixture", "a")
    b, repo_b, instance_b = clone("alternate", "b")
    assert repo_a != repo_b and instance_a != instance_b
    sa, g_a = add(a, repo_a)
    sb, g_b = add(b, repo_b)
    assert sa[1] != sb[1] and g_a != g_b
    b_genesis = history_rows(sb)

    # Identical bytes are intentionally shared by two paths; independent
    # Asset IDs and Version IDs must not be deduplicated with content.
    put(a, "A.md", ORIGINAL)
    put(a, "B.md", ORIGINAL)
    r1 = commit(a, sa, g_a, 1, "identity original and equal-content sibling")
    assert history_rows(sb) == b_genesis
    bind(sb, b, g_b, 0)
    put(b, "A.md", SIBLING)
    b1 = commit(b, sb, g_b, 1, "independent Strand of same name")
    sibling = history_rows(sb)
    assert raw(b, "--revision", b1, "--path", "A.md") == SIBLING
    assert r1 != b1
    # Name-to-scope must also resolve independently when another local
    # instance clones and then checks out the two same-named remote members.
    for namespace, repo, scope, pin, expected in (
        ("fixture", repo_a, sa, r1, ORIGINAL), ("alternate", repo_b, sb, b1, SIBLING)
    ):
        reader, found_repo, _ = clone(namespace, f"read-{namespace}")
        assert found_repo == repo
        assert (reader / NAME / "A.md").read_bytes() == expected, reader
        bind(scope, reader, pin, 1)
        exact = cli("checkout", NAME, "--revision", pin, cwd=reader)
        assert scope_tuple(exact["scope"]) == scope and exact["data"]["revision_id"] == pin, exact

    m1 = manifest(a, sa, r1, 1)
    assert set(m1) == {"A.md", "B.md"}
    for v in m1.values():
        content(v, ORIGINAL)
    a1, b_original = m1["A.md"], m1["B.md"]
    assert a1["asset_id"] != b_original["asset_id"]
    assert a1["version_id"] != b_original["version_id"]
    assert len(rows(sa, "contents")) == 1

    put(a, "A.md", MODIFIED)
    r2 = commit(a, sa, r1, 2, "identity modify A")
    m2 = manifest(a, sa, r2, 2)
    put(a, "A.md", ORIGINAL)
    r3 = commit(a, sa, r2, 3, "identity revert A to original bytes")
    m3 = manifest(a, sa, r3, 3)
    a2, a3 = m2["A.md"], m3["A.md"]
    content(a2, MODIFIED)
    content(a3, ORIGINAL)
    assert a1["asset_id"] == a2["asset_id"] == a3["asset_id"]
    assert len({a1["version_id"], a2["version_id"], a3["version_id"], b_original["version_id"]}) == 4
    assert m2["B.md"] == m3["B.md"] == b_original
    assert len(rows(sa, "contents")) == 2
    assert raw(a, "--asset-version", a1["version_id"]) == ORIGINAL
    assert raw(a, "--asset-version", a2["version_id"]) == MODIFIED
    assert raw(a, "--asset-version", a3["version_id"]) == ORIGINAL

    # A dedicated rename command is unsupported; an ordinary filesystem
    # move has its actual documented effect: one tombstone plus a new asset.
    pre_rename = history_rows(sa)
    unsupported = cli("rename", NAME, "A.md", "Moved.md", cwd=a, code=2, mode="raw")
    assert b"UNSUPPORTED" in unsupported.stderr and unsupported.stdout == b"", unsupported
    assert history_rows(sa) == pre_rename
    assert (a / NAME / "A.md").read_bytes() == ORIGINAL and not (a / NAME / "Moved.md").exists()
    (a / NAME / "A.md").rename(a / NAME / "Moved.md")
    r4 = commit(a, sa, r3, 4, "filesystem move is deletion and addition")
    m4 = manifest(a, sa, r4, 4)
    assert set(m4) == {"B.md", "Moved.md"} and m4["B.md"] == b_original
    moved = m4["Moved.md"]
    content(moved, ORIGINAL)
    assert moved["asset_id"] not in {a1["asset_id"], b_original["asset_id"]}
    transitions = [v for v in rows(sa, "asset_versions") if v["seq"] == 4]
    assert {(v["asset_id"], v["kind"]) for v in transitions} == {
        (a1["asset_id"], 2), (moved["asset_id"], 1)
    }, transitions
    tombstone, = [v for v in transitions if v["kind"] == 2]
    assert tombstone["digest"] is None
    assert next(r for r in rows(sa, "revisions") if r["seq"] == 4)["change_count"] == 2

    put(a, "A.md", ORIGINAL)
    r5 = commit(a, sa, r4, 5, "same path rebuild has fresh identity")
    m5 = manifest(a, sa, r5, 5)
    rebuilt = m5["A.md"]
    content(rebuilt, ORIGINAL)
    assert rebuilt["asset_id"] not in {a1["asset_id"], b_original["asset_id"], moved["asset_id"]}
    assert m5["Moved.md"] == moved and m5["B.md"] == b_original
    assert len(rows(sa, "assets")) == 4 and len(rows(sa, "contents")) == 2
    assert len(rows(sa, "asset_versions")) == 7
    assert raw(a, "--revision", r1, "--path", "A.md") == ORIGINAL
    assert raw(a, "--revision", r2, "--path", "A.md") == MODIFIED
    assert raw(a, "--asset-version", a1["version_id"]) == ORIGINAL
    assert raw(a, "--asset-version", a2["version_id"]) == MODIFIED
    assert manifest(a, sa, r1, 1) == m1 and manifest(a, sa, r2, 2) == m2
    assert history_rows(sb) == sibling
    bind(sb, b, b1, 1)
    assert raw(b, "--revision", b1, "--path", "A.md") == SIBLING
    print("E5C_IDENTITY_FIXTURE complete M01=pass M02=pass M03=pass")


if __name__ == "__main__":
    main()
