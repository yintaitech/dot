"""Real CLI/SSH/ext4 L01, L02 and L11 boundary probes, disposable only.

Run in the ordinary SSH fixture after repo_local_fixture.sh. The observer
uses SQL only to read authoritative state; every accepted write uses Dot.
"""
import base64
import errno
import hashlib
import json
import os
from pathlib import Path
import pwd
import struct
import subprocess
import uuid


assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1"
assert os.geteuid() == 0 and Path("/.dockerenv").exists()
user = pwd.getpwnam("dotfixture")
root = Path("/client-fs/work/e5-file-path-metadata")
name = "e5-file-path-metadata"
strand = root / name


def cli(*args, cwd=root, code=0, raw=False):
    argv = ["runuser", "-u", user.pw_name, "--", "/opt/dot/bin/dot", *args]
    if not raw:
        argv += ["--format", "json"]
    result = subprocess.run(argv, cwd=cwd, capture_output=True, timeout=180)
    assert result.returncode == code, (args[0], code, result.returncode, result.stdout[:512], result.stderr[:512])
    if raw:
        return result.stdout
    out = json.loads(result.stdout)
    assert out["schema"] == "dot-cli/1", out
    return out


def sql(query):
    return json.loads(subprocess.check_output(
        ["psql", "-X", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-Atc", query],
        timeout=60,
    ))


def put(path, data):
    p = strand / path
    p.parent.mkdir(parents=True, exist_ok=True)
    for parent in p.parents:
        if parent == strand:
            break
        os.chown(parent, user.pw_uid, user.pw_gid)
    p.write_bytes(data)
    os.chown(p, user.pw_uid, user.pw_gid)
    return p


def assert_bytes(a, b):
    assert len(a) == len(b) and hashlib.sha256(a).digest() == hashlib.sha256(b).digest()


def raw(pin, path):
    return cli("show", name, "--revision", pin, "--path", path, "--output", "-", raw=True)


def metadata_record(message, context):
    def field(b):
        return struct.pack(">Q", len(b)) + b
    return (b"DOT-COMMIT-METADATA-V1\x00" + field(message.encode()) +
            (b"\x00" if context is None else b"\x01" + field(context.encode())))


def main():
    c = cli("clone", "dotfixture@127.0.0.1:alternate/local-repo-fixture.dot", str(root), cwd=root.parent)
    assert c["status"] == "OK", c
    strand.mkdir(mode=0o700)
    os.chown(strand, user.pw_uid, user.pw_gid)
    r = cli("add", name)
    assert r["status"] == "OK", r
    repo = str(uuid.UUID(r["scope"]["repository_id"]))
    sid = str(uuid.UUID(r["scope"]["strand_id"]))
    pin = r["data"]["revision_id"]
    seq = 0

    def rows(table):
        field = "proposed_strand_id" if table == "strand_creation_receipt" else "strand_id"
        return sql(
            f"SELECT coalesce(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t)::text),'[]') "
            f"FROM dot.{table} t WHERE repository_id='{repo}' AND {field}='{sid}'"
        )

    def state():
        # Keep real history/receipt rows exact without logging or repeatedly
        # transferring the binary payload from the 16 MiB exact test.
        snapshot = [rows(t) for t in ("strands", "revisions", "assets", "asset_versions",
                                      "request_results", "strand_creation_receipt")]
        snapshot += [sql(
            "SELECT coalesce(jsonb_agg(jsonb_build_array(encode(digest,'hex'),byte_length,"
            "encode(sha256(bytes),'hex')) ORDER BY digest),'[]') "
            f"FROM dot.contents WHERE repository_id='{repo}' AND strand_id='{sid}'"
        )]
        return snapshot

    def accept(*args):
        nonlocal pin, seq
        out = cli("commit", name, "-m", *args)
        accepted = out["accepted"]
        assert out["authority_outcome"] == "ACCEPTED" and out["local_state"] == "READY", out
        assert accepted["base_revision_id"] == pin and int(accepted["sequence"]) == seq + 1, out
        pin = str(uuid.UUID(accepted["revision_id"]))
        seq += 1
        row, = [row for row in rows("revisions") if row["seq"] == seq]
        assert row["revision_id"] == pin and row["base_seq"] == seq - 1, row
        assert row["request_id"] == out["request"]["request_id"], row
        return pin, row

    def reject(options, code, status):
        before = state()
        out = cli("commit", name, *options, code=code)
        assert out["status"] == status and not out.get("request") and not out["authority_outcome"], out
        assert state() == before

    # L01 real local file, real accepting Authority, real exact pinned read.
    binary = bytes(range(256)) * (16 * 1024 * 1024 // 256)
    put("limit.bin", binary)
    put("empty.bin", b"")
    file_pin, _ = accept("ordinary file boundary")
    assert_bytes(raw(file_pin, "limit.bin"), binary)
    assert raw(file_pin, "empty.bin") == b""
    larger = binary + b"X"
    p = put("limit.bin", larger)
    reject(["-m", "one byte over ordinary file limit"], 8, "LIMIT_EXCEEDED")
    assert_bytes(p.read_bytes(), larger)
    assert_bytes(raw(file_pin, "limit.bin"), binary)
    # Remove the exact-capacity file from the subsequent local scan fixtures.
    # Its old pin remains readable and the frozen historical row stays intact.
    p.unlink()
    accept("delete checked file after pin verification")
    print("E5D_L01_FILE complete exact=16777216 plus_one=16777217 empty=true binary=true scope=real_cli_roundtrip")

    # L02 independently vary full UTF-8 length, component bytes and depth.
    component = "é" * 127 + "a"
    # Four separators and five components independently below 255.
    path_max = "/".join(("w" * 205, "x" * 204, "y" * 204, "z" * 204, "é" * 101 + "a"))
    depth_max = "/".join(["depth"] + ["d"] * 30 + ["leaf"])
    assert len(component.encode()) == 255
    assert len(path_max.encode()) == 1024 and max(map(len, path_max.encode().split(b"/"))) < 255
    assert len(depth_max.split("/")) == 32 and len(depth_max.encode()) < 1024
    exact_paths = {component: b"255 byte UTF-8 component", path_max: b"1024 byte UTF-8 path",
                   depth_max: b"32 components", "Case": b"case A", "case": b"case B",
                   "é": b"NFC bytes", "e\u0301": b"NFD bytes"}
    for path, data in exact_paths.items():
        put(path, data)
    path_pin, _ = accept("canonical path bounds and byte-exact aliases")
    for path, data in exact_paths.items():
        assert raw(path_pin, path) == data, path
    for invalid in (path_max + "X", depth_max.replace("/leaf", "/d/leaf")):
        p = put(invalid, b"preserve rejected path")
        reject(["-m", "too long path or too many components"], 7, "LOCAL_RECOVERY_REQUIRED")
        assert p.read_bytes() == b"preserve rejected path"
        parent = p.parent
        p.unlink()
        while parent != strand and not any(parent.iterdir()):
            parent.rmdir()
            parent = parent.parent
    # Linux ext4 itself cannot store a 256-byte ordinary name. Exercise
    # the independent logical selector guard too, with no filesystem alias.
    over_component = component + "b"
    assert len(over_component.encode()) == 256
    try:
        put(over_component, b"impossible ordinary name")
    except OSError as e:
        assert e.errno == errno.ENAMETOOLONG, e
    else:
        raise AssertionError("ext4 accepted a 256-byte path component")
    before = state()
    bad = cli("show", name, "--revision", path_pin, "--path", over_component, code=2)
    assert bad["status"] == "INVALID_INPUT" and state() == before, bad
    rule = put(".dotignore/child", b"unsafe rule directory remains untouched")
    reject(["-m", "root rule cannot be a directory"], 7, "LOCAL_RECOVERY_REQUIRED")
    assert rule.read_bytes() == b"unsafe rule directory remains untouched"
    rule.unlink()
    rule.parent.rmdir()
    print("E5D_L02_PATH complete bytes=1024/1025 component=255/256 depth=32/33 byte_distinct=true rule_directory=denied component_oversize=ext4_and_logical_selector")

    # L11 use actual UTF-8 argv (not change descriptors or repeated SQL).
    # The SQL observer compares the independent canonical metadata encoding.
    message = "é" * 2048
    context = "界" * 10922 + "ab"
    assert len(message.encode()) == 4096 and len(context.encode()) == 32768

    def check_metadata(revision, row, msg, ctx):
        expected = metadata_record(msg, ctx)
        d = cli("show", name, "--revision", revision)["data"]["revision"]
        assert (d["message"], d["context"]) == (msg, ctx)
        assert base64.b64decode(d["raw_metadata"]) == expected
        assert row["metadata"] == "\\x" + expected.hex()

    p = put("metadata", b"prepare exact metadata")
    for bad in (["-m", message + "X", "--context", "x"],
                ["-m", "x", "--context", context + "X"],
                ["-m", b"\xff"], ["-m", "x", "--context", b"\xff"],
                ["-m", ""], []):
        reject(bad, 2, "INVALID_INPUT")
        assert p.read_bytes() == b"prepare exact metadata"
    revision, row = accept(message, "--context", context)
    check_metadata(revision, row, message, context)

    put("metadata", b"context absent")
    revision, row = accept("same message")
    check_metadata(revision, row, "same message", None)
    absent_revision = revision
    put("metadata", b"context present and empty")
    revision, row = accept("same message", "--context", "")
    check_metadata(revision, row, "same message", "")
    assert cli("show", name, "--revision", absent_revision)["data"]["revision"]["context"] is None
    assert metadata_record("same message", None) != metadata_record("same message", "")
    print("E5D_L11_METADATA complete message=4096/4097 context=32768/32769 utf8=true malformed_utf8=denied absent_empty=distinct nul=not_representable_in_argv")
    print("E5D_FILE_PATH_METADATA complete")


if __name__ == "__main__":
    main()
