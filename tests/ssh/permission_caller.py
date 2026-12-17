"""Independent CLI/SSH permission cases in the disposable PostgreSQL fixture.

No direct writes to history or result rows. SQL observes authority outcomes;
the only direct provisioning is a synthetic SSH principal and credential.
"""
import json
import os
import pwd
import subprocess
import uuid
from pathlib import Path

assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1"
assert os.geteuid() == 0 and Path("/.dockerenv").exists()
USER = pwd.getpwnam("dotfixture")
A = "00000000-0000-4000-8000-0000000000e1"
B = "00000000-0000-4000-8000-0000000000e2"
ADMIN = "00000000-0000-4000-8000-000000000003"
HIST_REPO = "00000000-0000-4000-8000-000000000001"
HIST_STRAND = "00000000-0000-4000-8000-000000000002"
WORK = Path("/client-fs/work")
A_PROFILE = "catalog-reader"
B_PROFILE = "permission-writer-b"


def sql(query):
    return subprocess.check_output(["psql", "-X", "-U", "postgres", "-v",
                                    "ON_ERROR_STOP=1", "-Atc", query], text=True).strip()


def call(profile, *args, cwd=None, raw=False, fail=False, code=None):
    argv = ["runuser", "-u", USER.pw_name, "--", "/opt/dot/bin/dot", *args]
    if profile:
        argv += ["--remote", profile]
    if not raw:
        argv += ["--format", "json"]
    p = subprocess.run(argv, cwd=cwd, capture_output=True, timeout=120)
    assert (p.returncode != 0 if fail else p.returncode == (0 if code is None else code)), (
        argv, p.returncode, p.stdout, p.stderr)
    return p.stdout if raw else json.loads(p.stdout)


def grant(repo, principal, role):
    call("fixture", "admin", "grant", "--repository", repo,
         "--principal", principal, "--role", role)


def revoke_repo(repo, principal):
    call("fixture", "admin", "revoke", "--repository", repo, "--principal", principal)


def scope(repo, strand):
    return ["--repository", repo, "--strand", strand]


def recover(profile, op, repo, strand, owner, key, *, code=None, fail=False):
    return call(profile, op, *scope(repo, strand), "--authority", binding,
                "--owner", owner, "--request", key, code=code, fail=fail)


def no_terminal(out):
    assert out.get("authority_outcome") not in ("ACCEPTED", "NOT_ACCEPTED"), out
    assert out.get("accepted") is None and out.get("terminal") is None, out


def rows(repo, strand):
    return sql("SELECT count(*) FROM dot.request_results "
               f"WHERE repository_id='{repo}' AND strand_id='{strand}'")


def head(repo, strand):
    return sql(f"SELECT head_seq FROM dot.strands WHERE repository_id='{repo}' AND strand_id='{strand}'")


def clone_repo(profile, repo, instance, fail=False):
    label = sql(f"SELECT n.name||'/'||r.name FROM dot.repositories r JOIN dot.namespaces n USING(namespace_id) WHERE r.repository_id='{repo}'")
    assert label
    config = Path("/etc/dot/client.json")
    before = config.read_bytes()
    selected = json.loads(before)
    selected["default_profile"] = profile
    config.write_text(json.dumps(selected,separators=(",",":")))
    try:
        return call(None, "clone", f"dotfixture@127.0.0.1:{label}.dot", str(instance), fail=fail)
    finally:
        config.write_bytes(before)


def create_strand(profile, repo, name):
    instance = WORK / f"create-{name}"
    clone_repo(profile,repo,instance)
    root = instance/name
    root.mkdir(mode=0o700)
    os.chown(root,USER.pw_uid,USER.pw_gid)
    call(None,"add",name,cwd=instance)
    return root


def checkout(profile, repo, strand, name, revision=None):
    label = sql(f"SELECT name FROM dot.strands WHERE repository_id='{repo}' AND strand_id='{strand}'")
    assert label
    instance = WORK / name
    clone_repo(profile,repo,instance)
    root = instance / label
    if revision:
        call(None,"checkout",label,"--revision",revision,cwd=instance)
    return root


def put(root, value):
    path = root / "permission.txt"
    path.write_bytes(value)
    os.chown(path, USER.pw_uid, USER.pw_gid)


def commit(root, message):
    out = call(None, "commit", "-m", message, cwd=root)
    assert out["authority_outcome"] == "ACCEPTED" and out["local_state"] == "READY", out
    return out


def marker(case):
    print("PERMISSION_" + case + " complete", flush=True)


# Existing separate key for A comes from the catalog fixture. Provision B.
sql(f"INSERT INTO dot.principals VALUES ('{B}','permission writer B')")
keypath = Path("/client-fs/permission-writer-b")
subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(keypath)], check=True)
os.chown(keypath, USER.pw_uid, USER.pw_gid)
os.chmod(keypath, 0o600)
with open("/etc/dot/authorized_keys", "a", encoding="utf-8") as out:
    out.write(f'restrict,command="/opt/dot/bin/dot serve --principal {B}" ' +
              Path(str(keypath) + ".pub").read_text().strip() + "\n")
profile = json.loads(Path("/etc/dot/profiles/catalog-reader.json").read_text())
profile.update(identity_file=str(keypath), principal_id=B)
p = Path("/etc/dot/profiles/permission-writer-b.json")
p.write_text(json.dumps(profile, separators=(",", ":")))
os.chown(p, 0, USER.pw_gid)
os.chmod(p, 0o640)

repo = sql("SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
assert repo
create_strand("fixture",repo,"permission-matrix")
strand = sql(f"SELECT strand_id FROM dot.strands WHERE repository_id='{repo}' AND name='permission-matrix'")
assert strand
grant(HIST_REPO, A, "operator")
grant(repo, A, "operator")
grant(repo, B, "operator")
binding = json.loads(Path("/fixture/freeze.json").read_text())["data"]["authority_binding"]

# P01: Operator key, old bytes from a subsequently deleted identity, exact head.
r2 = "00000000-0000-4000-8000-000000000014"
old = checkout(A_PROFILE, HIST_REPO, HIST_STRAND, "permission-p01-r2", r2)
current = checkout(A_PROFILE, HIST_REPO, HIST_STRAND, "permission-p01-head")
assert (old / "facts.md").read_bytes() == b"bye\n"
assert (current / "facts.md").read_bytes() == b"updated\n"
assert call(A_PROFILE, "show", *scope(HIST_REPO, HIST_STRAND), "--revision", r2,
            "--path", "facts.md", "--output", "-", raw=True) == b"bye\n"
assert call(None, "show", "--revision", r2, "--path", "facts.md",
            "--output", "-", raw=True, cwd=old) == b"bye\n"
head_id = call(None, "status", cwd=current)["data"]["base_revision_id"]
inferred = call(None, "diff", "--workspace", str(current), "--from", r2, "--to", head_id)
explicit = call(A_PROFILE, "diff", *scope(HIST_REPO, HIST_STRAND), "--from", r2, "--to", head_id)
assert inferred == explicit and inferred["status"] == "OK"
marker("P01")

# P02: Revoked Operator cannot acquire a durable commit or detached recovery outcome.
readroot = checkout(A_PROFILE, repo, strand, "permission-read")
revoke_repo(repo, A)
put(readroot, b"denied read\n")
before = rows(repo, strand)
no_terminal(call(None, "commit", "-m", "read denied", cwd=readroot, fail=True))
readkey = str(uuid.uuid4())
for op in ("result", "resolve"):
    no_terminal(recover(A_PROFILE, op, repo, strand, A, readkey, fail=True))
assert rows(repo, strand) == before == "0" and head(repo, strand) == "0"
for op in ("result", "resolve"):
    denied = call(None, op, "--pending", cwd=readroot, code=3)
    assert denied["status"] == "DENIED_OR_UNAVAILABLE" and denied["local_state"] == "PENDING", denied
    assert denied["authority_outcome"] == "UNKNOWN", denied
    no_terminal(denied)
marker("P02")

# P03: Operator can commit and recover only own request. Result does not write.
grant(repo, A, "operator")
root = checkout(A_PROFILE, repo, strand, "permission-writer-a")
put(root, b"one\n")
one = commit(root, "permission R1")
put(root, b"two\n")
two = commit(root, "permission R2")
akey = two["request"]["request_id"]
assert two["request"]["principal_id"] == A and two["accepted"]["sequence"] == "2"
before = rows(repo, strand)
assert recover(A_PROFILE, "result", repo, strand, A, akey)["accepted"] == two["accepted"]
assert rows(repo, strand) == before
shared = str(uuid.uuid4())
assert recover(A_PROFILE, "result", repo, strand, A, shared, code=5)["authority_outcome"] == "UNKNOWN"
assert rows(repo, strand) == before
barrier = recover(A_PROFILE, "resolve", repo, strand, A, shared)
assert barrier["authority_outcome"] == "NOT_ACCEPTED" and barrier["reason"] == "RESOLVED"
assert barrier["terminal"]["input_digest"] is None
assert int(rows(repo, strand)) == int(before) + 1
# A valid missing pin leaves the selected workspace unchanged.
missing = call(None, "checkout", "--revision", str(uuid.uuid4()), cwd=root, code=3)
assert missing["status"] == "DENIED_OR_UNAVAILABLE", missing
assert (root / "permission.txt").read_bytes() == b"two\n"
assert recover(A_PROFILE, "result", repo, strand, A, akey)["accepted"] == two["accepted"]
marker("P03")

# P04/P08: same UUID with distinct owners; B cannot inspect or resolve A.
before = rows(repo, strand)
for op in ("result", "resolve"):
    for k in (akey, shared):
        denied = recover(B_PROFILE, op, repo, strand, A, k, code=3)
        assert denied["status"] == "DENIED_OR_UNAVAILABLE", denied
        no_terminal(denied)
assert rows(repo, strand) == before
assert recover(B_PROFILE, "result", repo, strand, B, shared, code=5)["authority_outcome"] == "UNKNOWN"
assert rows(repo, strand) == before
marker("P04")
assert recover(B_PROFILE, "resolve", repo, strand, B, shared)["reason"] == "RESOLVED"
assert sql(f"SELECT count(*) FROM dot.request_results WHERE repository_id='{repo}' "
           f"AND strand_id='{strand}' AND request_id='{shared}' AND outcome=2 "
           "AND reason='RESOLVED' AND input_digest IS NULL") == "2"
assert int(rows(repo, strand)) == int(before) + 1
marker("P08")
# Two independently authenticated writers may use the same Request ID in
# the same scope, but each sees only their own exact terminal. The database
# oracle checks all receipt fields (not merely a row count).
def exact_receipts():
    return json.loads(sql(
        "SELECT jsonb_agg(to_jsonb(r) ORDER BY owner_principal_id,request_id) "
        "FROM dot.request_results r "
        f"WHERE repository_id='{repo}' AND strand_id='{strand}'"
    ))

same_key_before = exact_receipts()
bound = [r for r in same_key_before if r["request_id"] == shared]
assert {r["owner_principal_id"] for r in bound} == {A, B} and len(bound) == 2
assert all(r["reason"] == "RESOLVED" and r["input_digest"] is None for r in bound)
def denied_contract(out):
    assert out["status"] == "DENIED_OR_UNAVAILABLE" and out["authority_outcome"] == "UNKNOWN", out
    assert out["serving_authority_binding"] is None and out["local_state"] is None, out
    no_terminal(out)
    return out["status"], out["reason"], out["authority_outcome"], out["serving_authority_binding"]

for name, actor, foreign in ((A_PROFILE, A, B), (B_PROFILE, B, A)):
    own = recover(name, "result", repo, strand, actor, shared)
    assert own["request"]["principal_id"] == actor and own["terminal"] == barrier["terminal"]
    for op in ("result", "resolve"):
        known = recover(name, op, repo, strand, foreign, shared, code=3)
        absent = recover(name, op, repo, strand, foreign, str(uuid.uuid4()), code=3)
        assert denied_contract(known) == denied_contract(absent), (known, absent)
assert exact_receipts() == same_key_before
print("E6_T07_T08_AUTHENTICATED_OWNERS complete same_id_distinct_owners=true known_absent_denials_match=true exact_rows=true", flush=True)


put(root, b"three\n")
three = commit(root, "permission R3")
assert three["accepted"]["sequence"] == "3"
revoke_repo(repo, A)
before = rows(repo, strand)
# P09: effective repository revocation before accepting request or recovery.
put(root, b"denied after downgrade\n")
no_terminal(call(None, "commit", "-m", "downgraded", cwd=root, fail=True))
for op, key in (("result", akey), ("resolve", str(uuid.uuid4()))):
    no_terminal(recover(A_PROFILE, op, repo, strand, A, key, fail=True))
denied = call(A_PROFILE, "show", *scope(repo, strand), "--revision",
              two["accepted"]["revision_id"], "--path", "permission.txt", fail=True)
assert denied.get("data") is None, denied
assert rows(repo, strand) == before and head(repo, strand) == "3"
marker("P09")

# P05: Repository Admin can recover exact R2 after R3 and Operator revocation.
grant(repo, B, "admin")
for op in ("result", "resolve"):
    assert recover(B_PROFILE, op, repo, strand, A, akey)["accepted"] == two["accepted"]
assert rows(repo, strand) == before and head(repo, strand) == "3"
marker("P05")

# P10: Repository Admin covers every sibling but not another Repository.
# Exact original results still bind the Strand; no cross-Strand substitution.
sibling = sql(f"SELECT strand_id FROM dot.strands WHERE repository_id='{repo}' AND name='sibling'")
assert sibling
assert recover(B_PROFILE, "result", repo, sibling, A, akey, code=5)["authority_outcome"] == "UNKNOWN"
assert call(B_PROFILE, "verify", *scope(repo, sibling))["status"] == "OK"
for op in ("result", "resolve"):
    no_terminal(recover(B_PROFILE, op, HIST_REPO, HIST_STRAND, A, akey, fail=True))
denied = call(B_PROFILE, "show", *scope(HIST_REPO, HIST_STRAND), "--asset",
              "00000000-0000-4000-8000-000000000008", fail=True)
assert denied.get("data") is None and denied.get("item_count") is None, denied
denied = call(B_PROFILE, "admin", "list", "--repository", HIST_REPO, fail=True)
assert denied.get("data") is None, denied
clone_repo(B_PROFILE,HIST_REPO,WORK/"permission-forbidden",fail=True)
assert not (WORK/"permission-forbidden").exists()
assert sql(f"SELECT count(*) FROM dot.strands WHERE repository_id='{HIST_REPO}' AND name='permission-forbidden'") == "0"
assert rows(repo, strand) == before and head(repo, strand) == "3"
marker("P10")


# P06/P07: a real OpenSSH session pauses after its verified manifest and
# before the needed-content request. No sleeps, socket timing or mock grants.
import hashlib
import select
import struct
import time
from contextlib import contextmanager

create_strand("fixture",repo,"permission-concurrent")
concurrent = sql(f"SELECT strand_id FROM dot.strands WHERE repository_id='{repo}' AND name='permission-concurrent'")
assert concurrent
grant(repo, A, "operator")
grant(repo, B, "operator")
writer = checkout(B_PROFILE, repo, concurrent, "permission-concurrent-writer")
put(writer, b"pinned R1\n")
first = commit(writer, "concurrent R1")["accepted"]
assert first["sequence"] == "1"

def sha(data):
    return hashlib.sha256(data).hexdigest()


def frame(kind, data):
    if isinstance(data, dict):
        data = json.dumps(data, separators=(",", ":")).encode()
    assert 0 < len(data) <= 65536
    return struct.pack(">IB", len(data), kind) + data


def read_exact(proc, count, allow_eof=False):
    result = bytearray()
    deadline = time.monotonic() + 30
    while len(result) < count:
        remaining = deadline - time.monotonic()
        assert remaining > 0 and select.select([proc.stdout], [], [], remaining)[0], "SSH output timeout"
        part = os.read(proc.stdout.fileno(), count - len(result))
        if not part:
            assert not result and allow_eof, ("truncated frame", count, result)
            return None
        result.extend(part)
    return bytes(result)


def read_frame(proc, allow_eof=False):
    header = read_exact(proc, 5, allow_eof)
    if header is None:
        return None
    length, kind = struct.unpack(">IB", header)
    assert 0 < length <= 65536 and 1 <= kind <= 6
    return kind, read_exact(proc, length)


def send(proc, data):
    proc.stdin.write(data)
    proc.stdin.flush()


def read_stream(proc, kind):
    typ, raw = read_frame(proc)
    begin = json.loads(raw)
    assert typ == 3 and begin["operation"] == "stream_begin" and begin["kind"] == kind, begin
    length = int(begin["length"])
    assert 0 <= length <= 16 * 1024 * 1024
    data = bytearray()
    while len(data) < length:
        typ, payload = read_frame(proc)
        assert typ == 4 and len(data) + len(payload) <= length
        data.extend(payload)
    typ, raw = read_frame(proc)
    assert typ == 3 and json.loads(raw) == {"operation": "stream_end"}
    assert sha(data) == begin["sha256"]
    return bytes(data)


def needed(digests):
    raw = b"".join(bytes.fromhex(d) for d in digests)
    return (frame(3, {"operation": "stream_begin", "kind": "snapshot_needed",
                      "length": str(len(raw)), "sha256": sha(raw)})
            + (frame(4, raw) if raw else b"")
            + frame(3, {"operation": "stream_end"}))


def parse_one_manifest(raw, revision, sequence, expected_bytes):
    tag = b"DOT-BASE-MANIFEST-V1\0"
    assert raw.startswith(tag)
    pos = len(tag)
    assert raw[pos:pos+16] == uuid.UUID(repo).bytes
    assert raw[pos+16:pos+32] == uuid.UUID(concurrent).bytes
    assert raw[pos+32:pos+48] == uuid.UUID(revision).bytes
    assert struct.unpack_from(">QQ", raw, pos+48) == (sequence, 1)
    pos += 64
    (length,) = struct.unpack_from(">Q", raw, pos)
    pos += 8
    assert raw[pos:pos+length] == b"permission.txt"
    pos += length
    asset, version = raw[pos:pos+16], raw[pos+16:pos+32]
    assert asset != bytes(16) and version != bytes(16)
    digest = raw[pos+32:pos+64].hex()
    assert digest == sha(expected_bytes)
    assert struct.unpack_from(">Q", raw, pos+64) == (len(expected_bytes),)
    assert len(raw) == pos+72
    return digest


@contextmanager
def wire_session(identity_file=None):
    p = json.loads(Path("/etc/dot/profiles/catalog-reader.json").read_text())
    known = Path("/fixture/permission-known")
    known.write_text("dot-permission-fixture ssh-ed25519 " + p["host_key"] + "\n")
    known.chmod(0o644)
    proc = subprocess.Popen(
        ["/usr/bin/ssh", "-F", "/dev/null", "-T", "-oBatchMode=yes",
         "-oStrictHostKeyChecking=yes", "-oHostKeyAlgorithms=ssh-ed25519",
         "-oHostKeyAlias=dot-permission-fixture", "-oUserKnownHostsFile=" + str(known),
         "-oGlobalKnownHostsFile=/dev/null", "-oIdentitiesOnly=yes", "-oIdentityAgent=none",
         "-oControlMaster=no", "-oControlPath=none", "-oConnectTimeout=10",
         "-i", identity_file or p["identity_file"], "-p", p["port"], p["user"] + "@" + p["host"],
         "/opt/dot/bin/dot serve"],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, bufsize=0)
    try:
        send(proc, frame(1, {"protocol_min": 1, "protocol_max": 1}))
        typ, raw = read_frame(proc)
        assert typ == 2 and json.loads(raw) == {
            "protocol": 1, "principal_id": A, "authority_id": p["authority_id"],
            "activation_id": p["activation_id"]}
        yield proc, p
    finally:
        if proc.poll() is None:
            proc.kill()
        proc.wait(timeout=10)
        proc.stdin.close()
        proc.stdout.close()


@contextmanager
def pinned_session():
    with wire_session() as (proc, p):
        send(proc, frame(3, {"operation": "incremental_snapshot",
                            "authority_id": p["authority_id"], "activation_id": p["activation_id"],
                            "repository_id": repo, "strand_id": concurrent,
                            "base_manifest_digest": "0"*64}))
        yield proc, read_stream(proc, "snapshot_manifest")


with pinned_session() as (proc, manifest):
    digest = parse_one_manifest(manifest, first["revision_id"], 1, b"pinned R1\n")
    # R2 must durably complete while A's authenticated R1 stream is waiting.
    put(writer, b"new R2\n")
    second = commit(writer, "concurrent R2")["accepted"]
    assert second["sequence"] == "2" and head(repo, concurrent) == "2"
    send(proc, needed([digest]))
    proc.stdin.close()
    assert read_stream(proc, "asset_bytes") == b"pinned R1\n"
    typ, raw = read_frame(proc)
    assert typ == 5 and json.loads(raw) == {
        "operation": "incremental_snapshot", "status": "OK", "repository_id": repo,
        "strand_id": concurrent, "revision_id": first["revision_id"], "sequence": "1",
        "count": "1", "manifest_digest": sha(manifest), "streams": "1",
        "length": str(len(b"pinned R1\n"))}
    assert read_frame(proc, allow_eof=True) is None and proc.wait(timeout=10) == 0
assert call(A_PROFILE, "show", *scope(repo, concurrent), "--revision",
            second["revision_id"], "--path", "permission.txt", "--output", "-", raw=True) == b"new R2\n"
marker("P06")

# Effective revoke after the entire manifest, before the first asset frame,
# and separately before END when the client requests no missing content.
for want_content in (True, False):
    with pinned_session() as (proc, manifest):
        digest = parse_one_manifest(manifest, second["revision_id"], 2, b"new R2\n")
        revoke_repo(repo, A)
        assert sql(f"SELECT count(*) FROM dot.repository_grants WHERE repository_id='{repo}' "
                   f"AND principal_id='{A}'") == "0"
        send(proc, needed([digest] if want_content else []))
        proc.stdin.close()
        assert read_frame(proc, allow_eof=True) is None, "post-revoke frame disclosed"
        assert proc.wait(timeout=10) != 0
        print("P07_SNAPSHOT_BOUNDARY admitted_manifest_bytes=" + str(len(manifest))
              + " post_revoke_payload_bytes=0 end=absent request_content=" + str(want_content), flush=True)
    grant(repo, A, "operator")
    assert call(A_PROFILE, "show", *scope(repo, concurrent), "--revision",
                second["revision_id"], "--path", "permission.txt", "--output", "-", raw=True) == b"new R2\n"
print("PERMISSION_P07_SNAPSHOT complete", flush=True)

# F-WIRE: malformed missing-set, duplicate digest, truncated stream and
# trailing request must fail the real SSH session without any asset or END.
for label in ("unknown", "duplicate", "truncated", "trailing"):
    with pinned_session() as (proc, manifest):
        digest = parse_one_manifest(manifest, second["revision_id"], 2, b"new R2\n")
        bad = {"unknown": needed(["f"*64]), "duplicate": needed([digest, digest]),
               "truncated": needed([digest])[:-1], "trailing": needed([digest]) + b"x"}[label]
        send(proc, bad)
        proc.stdin.close()
        assert read_frame(proc, allow_eof=True) is None, label
        assert proc.wait(timeout=10) != 0, label
        print("WIRE_SNAPSHOT_NEED_REJECTED " + label, flush=True)
assert rows(repo, concurrent) == "2" and head(repo, concurrent) == "2"


# F-WIRE read request rejection: independent real SSH client, with a
# successful control for each exact selector. Invalid framing/schema must
# disclose no protected frame, even when the principal and scope are valid.
# This is request-side evidence, not mid-stream revocation or power-loss proof.
profile_data = json.loads(Path("/etc/dot/profiles/catalog-reader.json").read_text())
common = {
    "authority_id": profile_data["authority_id"],
    "activation_id": profile_data["activation_id"],
    "repository_id": repo,
    "strand_id": concurrent,
}
requests = {
    "log": dict(common, operation="log", revision_id=second["revision_id"], limit="2"),
    "show": dict(common, operation="show", mode="revision",
                 first=second["revision_id"], second="", path="permission.txt", raw=True),
    "diff": dict(common, operation="diff", mode="revision",
                 first=first["revision_id"], second=second["revision_id"], path="", raw=False),
}

for op, query in requests.items():
    with wire_session() as (proc, _):
        send(proc, frame(3, query))
        proc.stdin.close()
        if op == "log":
            data = read_stream(proc, "log_items")
            items = [json.loads(line) for line in data.splitlines()]
            assert len(items) == 3, items  # pin record + two log entries
            assert items[0] == {"revision_id": second["revision_id"], "sequence": "2"}, items
            assert [item["revision_id"] for item in items[1:]] == [
                second["revision_id"], first["revision_id"]], items
            assert [item["sequence"] for item in items[1:]] == ["2", "1"], items
        else:
            data = read_stream(proc, "history_detail")
            detail = json.loads(data)
            assert detail["query"] == query and detail["pinned_revision_id"] == second["revision_id"], detail
            if op == "show":
                assert read_stream(proc, "detail_content") == b"new R2\n"
            else:
                assert len(detail["changes"]) == 1 and detail["changes"][0]["path"] == "permission.txt", detail
        typ, raw = read_frame(proc)
        end = json.loads(raw)
        assert typ == 5 and end["status"] == "OK" and end["sha256"] == sha(data), end
        assert read_frame(proc, allow_eof=True) is None and proc.wait(timeout=10) == 0
    encoded = json.dumps(query, separators=(",", ":")).encode()
    bad_cases = {
        "unknown-field": frame(3, dict(query, principal_id=A)),
        "duplicate-field": frame(3, encoded[:-1] + b',"operation":"' + op.encode() + b'"}'),
        "missing-field": frame(3, {k: v for k, v in query.items() if k != "strand_id"}),
        "wrong-authority": frame(3, dict(query, authority_id="99999999-9999-4999-8999-999999999999")),
        "wrong-activation": frame(3, dict(query, activation_id="99999999-9999-4999-8999-999999999999")),
        "truncated": frame(3, query)[:-1],
        "trailing": frame(3, query) + b"x",
        "oversized": struct.pack(">IB", 65537, 3),
    }
    for label, payload in bad_cases.items():
        with wire_session() as (proc, _):
            send(proc, payload)
            proc.stdin.close()
            assert read_frame(proc, allow_eof=True) is None, (op, label, "protected response")
            assert proc.wait(timeout=10) != 0, (op, label)
        print("WIRE_READ_REQUEST_REJECTED operation=" + op + " case=" + label
              + " protected_payload_bytes=0", flush=True)
assert rows(repo, concurrent) == "2" and head(repo, concurrent) == "2"
print("WIRE_READ_REQUEST_MATRIX complete cases=24 positive_controls=3", flush=True)


# P07: the separate CI-only forced-command adapter runs the actual store
# ServeSession, with its real PG admissions, over real OpenSSH/TLS. It
# pauses inside the output writer *after* a complete admitted frame has
# been sent and before the next admission. It is not the production serve
# entrypoint; no production failpoint or network timing assumption.
keys = Path("/etc/dot/authorized_keys")
original_keys = keys.read_bytes()
gate_key = Path("/fixture/read-gate-key")
subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(gate_key)], check=True)
gate_pub = Path(str(gate_key) + ".pub").read_text().strip()
subprocess.run(["install", "-m", "0755", "/fixture/faultproxy",
                "/opt/dot/bin/faultproxy"], check=True)


def all_frames(proc):
    result = []
    while True:
        item = read_frame(proc, allow_eof=True)
        if item is None:
            return result
        result.append(item)


def request_frames(proc, query):
    send(proc, frame(3, query))
    proc.stdin.close()


def at_gate(directory):
    deadline = time.monotonic() + 10
    while not (directory / "ready").is_file():
        assert time.monotonic() < deadline, "read gate not reached"
        time.sleep(0.01)


def read_gate_case(op, query, expected, cut, revoke):
    token = str(uuid.uuid4())
    directory = Path("/client-fs/read-gate-" + token)
    directory.mkdir(mode=0o700)
    os.chown(directory, USER.pw_uid, USER.pw_gid)
    forced = f'restrict,command="/opt/dot/bin/faultproxy read-gate {A} {token} {cut}" {gate_pub}\n'
    keys.write_bytes(original_keys + forced.encode())
    try:
        with wire_session(str(gate_key)) as (proc, _):
            request_frames(proc, query)
            prefix = [read_frame(proc) for _ in range(cut)]
            assert prefix == expected[:cut] and all(kind != 5 for kind, _ in prefix)
            at_gate(directory)
            if revoke:
                revoke_repo(repo, A)
                assert sql(f"SELECT count(*) FROM dot.repository_grants WHERE repository_id='{repo}' "
                           f"AND principal_id='{A}'") == "0"
            (directory / "release").touch(exist_ok=False)
            remaining = all_frames(proc)
            rc = proc.wait(timeout=10)
            if revoke:
                assert remaining == [] and rc == 5, (op, cut, remaining, rc)
                print("P07_SSH_READ_BOUNDARY operation=" + op + " admitted_frames=" + str(cut)
                      + " admitted_wire_bytes=" + str(sum(len(payload) + 5 for _, payload in prefix))
                      + " post_revoke_wire_bytes=0 end=absent", flush=True)
            else:
                assert prefix + remaining == expected and rc == 0, (op, cut, rc)
                print("P07_SSH_READ_CONTROL operation=" + op + " exact_complete=1", flush=True)
    finally:
        keys.write_bytes(original_keys)
        if revoke:
            grant(repo, A, "operator")
        for name in ("ready", "release"):
            (directory / name).unlink(missing_ok=True)
        directory.rmdir()


boundary_count = 0
for op, query in requests.items():
    with wire_session() as (proc, _):
        request_frames(proc, query)
        expected = all_frames(proc)
        assert len(expected) > 1 and expected[-1][0] == 5
        assert json.loads(expected[-1][1])["status"] == "OK" and proc.wait(timeout=10) == 0
    # Every complete protected frame before END; the unchanged-grant
    # positive control proves the gated endpoint can return the full result.
    read_gate_case(op, query, expected, len(expected) - 1, False)
    for cut in range(1, len(expected)):
        read_gate_case(op, query, expected, cut, True)
        boundary_count += 1
    with wire_session() as (proc, _):
        request_frames(proc, query)
        assert all_frames(proc) == expected and proc.wait(timeout=10) == 0
assert boundary_count == 12, boundary_count
assert rows(repo, concurrent) == "2" and head(repo, concurrent) == "2"
assert keys.read_bytes() == original_keys
print("P07_SSH_READ_MATRIX complete boundaries=12 positive_controls=3", flush=True)
