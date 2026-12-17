"""E5.3C A06/I04: actual CLI, restricted SSH and independent read-only SQL.

Run immediately after repo_local_fixture.sh in its disposable container.
Its real Add receipt/loss runs are reused, not repeated. No production code,
provider deployment, PostgreSQL restart case, or real customer data.
"""
import hashlib
import json
import os
from pathlib import Path
import pwd
import sqlite3
import struct
import subprocess
import time
from contextlib import contextmanager


assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1" and os.geteuid() == 0
assert Path("/.dockerenv").is_file()
FIXTURE = Path("/fixture")
WORK = Path("/client-fs/work")
ROOT = WORK / "e5c-cli"
STRAND = "e5c-cli-history"
DOT = "/opt/dot/bin/dot"
ACTOR = pwd.getpwnam("dotfixture")
PROFILE = Path("/etc/dot/profiles/fixture.json")
TABLES = (
    "asset_versions", "assets", "contents", "namespaces", "principals",
    "repositories", "repository_grants", "request_results", "revisions",
    "strand_creation_receipt", "strands",
)


def sql(query):
    return subprocess.check_output(
        ["psql", "-X", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1", "-Atc", query],
        text=True, timeout=30,
    ).strip()


def authority_rows():
    # All current Dot tables, stable row sets rather than counts alone.
    tables = sql("SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename COLLATE \"C\"")
    assert tuple(tables.splitlines()) == TABLES, tables
    return {
        table: sql(f"SELECT to_jsonb(t)::text FROM dot.{table} t ORDER BY to_jsonb(t)::text COLLATE \"C\"")
        for table in TABLES
    }


def cli(*args, code=0, cwd=WORK, sink=subprocess.PIPE, timeout=60):
    p = subprocess.run(
        ["runuser", "-u", ACTOR.pw_name, "--", DOT, *args],
        cwd=cwd, stdout=sink, stderr=subprocess.PIPE, timeout=timeout,
    )
    assert p.returncode == code, (args, p.returncode, p.stdout, p.stderr)
    return p


def machine(p, command, status):
    assert not p.stderr, (command, p.stderr)
    assert p.stdout.endswith(b"\n") and p.stdout.count(b"\n") == 1, p.stdout
    d = json.loads(p.stdout)
    assert (d["schema"], d["command"], d["status"]) == ("dot-cli/1", command, status), d
    return d


def add_evidence(name, status, reason=None, local=None):
    d = json.loads((FIXTURE / f"{name}.json").read_text())
    assert (d["schema"], d["command"], d["status"], d.get("reason"), d.get("local_state")) == (
        "dot-cli/1", "add", status, reason, local,
    ), d
    assert d.get("authority_outcome") is None and d.get("accepted") is None, d
    if local is None:
        assert d.get("scope") is None and d.get("data") is None, d
    return d


created = add_evidence("local-add", "OK", local="READY")
repo = created["scope"]["repository_id"]
add_evidence("local-conflict", "CONFLICT", "NAME_CONFLICT")
add_evidence("add-lost", "UNKNOWN", "UNKNOWN")
replayed = add_evidence("add-replayed", "OK", local="READY")
receipt = json.loads(Path("/client-fs/fault-evidence/lost-add-end").read_text())
key = receipt["query"]
assert key["repository_id"] == repo and receipt["outcome"] == "CREATED"
assert replayed["scope"] == {"repository_id": repo, "strand_id": key["strand_id"]}
assert replayed["data"]["revision_id"] == receipt["genesis_revision_id"]
assert replayed["data"]["sequence"] == "0"
assert sql(f"""SELECT outcome||'|'||proposed_strand_id||'|'||genesis_revision_id
    FROM dot.strand_creation_receipt WHERE repository_id='{repo}' AND request_id='{key["request_id"]}'""") == (
    f'CREATED|{key["strand_id"]}|{receipt["genesis_revision_id"]}'
)
print("E5C_CLI_ADD_TERMINALS created_ready=true rejected_conflict=true lost_unknown=true original_genesis_replayed=true")

binary_version = cli("--version").stdout.decode().removesuffix("\n")
assert binary_version.startswith("dot ") and len(binary_version) > 4
clone = machine(cli("clone", "dotfixture@127.0.0.1:fixture/local-repo-fixture.dot", str(ROOT), "--format", "json"), "clone", "OK")
assert clone["data"]["repository_id"] == repo and clone["data"]["local_state"] == "READY", clone
managed = ROOT / STRAND
managed.mkdir(mode=0o700)
os.chown(managed, ACTOR.pw_uid, ACTOR.pw_gid)
new = machine(cli("add", STRAND, "--format", "jsonl", cwd=ROOT), "add", "OK")
assert new["type"] == "complete" and new["local_state"] == "READY", new
sid = new["scope"]["strand_id"]
assert new["scope"]["repository_id"] == repo and new["data"]["sequence"] == "0", new
genesis = new["data"]["revision_id"]
binding = new["data"]["authority_binding"]
owner = new["data"]["principal_id"]
already = machine(cli("add", STRAND, "--format", "jsonl", cwd=ROOT), "add", "ALREADY_MANAGED")
assert already["type"] == "complete" and already["scope"] == new["scope"] and already["data"] == new["data"]

# Authorized empty is correctly completed, not a denial or truncated result.
empty = machine(cli("log", "--format", "json", cwd=managed), "log", "OK")
assert (empty["item_count"], empty["data"], empty["revision_id"], empty["sequence"]) == ("0", [], genesis, "0")
pre = authority_rows()
for limit, code, status in (("0", 2, "INVALID_INPUT"), ("100001", 8, "LIMIT_EXCEEDED")):
    for args in (("log", "--limit", limit, "--format", "jsonl"),
                 ("--format", "jsonl", "log", "--limit", limit)):
        d = machine(cli(*args, cwd=managed, code=code), "log", status)
        assert d["type"] == "error" and d.get("data") is None, d
assert authority_rows() == pre

# A real Commit can succeed on the authority even when the response sink
# fails. Treat exit 7 as unusable output, not evidence of rejection. Recover
# the original exact key (observed independently) and never retry Commit.
content = managed / "facts.md"
payload = b"immutable accepted E5C fixture bytes\n"
content.write_bytes(payload)
os.chown(content, ACTOR.pw_uid, ACTOR.pw_gid)
with open("/dev/full", "wb", buffering=0) as full:
    cli("commit", "-m", "one immutable receipt", "--format", "json", cwd=managed, code=7, sink=full)
accepted_sql = sql(f"""SELECT x.request_id||'|'||r.revision_id||'|'||r.transaction_id||'|'||encode(x.input_digest,'hex')
    FROM dot.request_results x JOIN dot.revisions r
      ON r.repository_id=x.repository_id AND r.strand_id=x.strand_id AND r.seq=x.accepted_seq
    WHERE x.repository_id='{repo}' AND x.strand_id='{sid}' AND x.owner_principal_id='{owner}' AND x.outcome=1""")
request, revision, transaction, digest = accepted_sql.split("|")
result_args = (
    "result", "--remote", "fixture", "--authority", binding, "--repository", repo,
    "--strand", sid, "--owner", owner, "--request", request, "--format", "json",
)
accepted = machine(cli(*result_args), "result", "ACCEPTED")
assert accepted["authority_outcome"] == "ACCEPTED" and accepted["local_state"] is None
assert accepted["request"] == {
    "repository_id": repo, "strand_id": sid, "principal_id": owner, "request_id": request,
}
assert accepted["accepted"] == {
    "transaction_id": transaction, "revision_id": revision, "base_revision_id": genesis,
    "sequence": "1", "base_sequence": "0", "input_digest": digest,
}
before_read = authority_rows()
raw_history = ("show", "--remote", "fixture", "--repository", repo, "--strand", sid,
               "--revision", revision, "--path", "facts.md", "--output", "-")
raw = cli(*raw_history)
assert raw.stdout == payload and not raw.stderr
lines = [json.loads(l) for l in cli("log", "--format", "jsonl", cwd=managed).stdout.splitlines()]
assert [x["type"] for x in lines] == ["begin", "item", "complete"], lines
assert lines[1]["data"]["revision_id"] == revision and lines[2]["item_count"] == "1", lines
with open("/dev/full", "wb", buffering=0) as full:
    cli("log", "--format", "jsonl", cwd=managed, code=7, sink=full)
    cli(*raw_history, code=7, sink=full)
assert machine(cli(*result_args), "result", "ACCEPTED") == accepted
assert authority_rows() == before_read
# These detached result writers have a different failure classification
# from local publication. Verify their real sink errors on the same key.
resolve_args = ("resolve", *result_args[1:])
with open("/dev/full", "wb", buffering=0) as full:
    cli(*result_args, code=5, sink=full)
    cli(*resolve_args, code=5, sink=full)
assert machine(cli(*result_args), "result", "ACCEPTED") == accepted
assert authority_rows() == before_read
print("E5C_CLI_DETACHED_SINK result_exit5=true resolve_exit5=true exact_original_receipt=true exact_rows=true")
print("E5C_CLI_OUTPUT_CONTRACT empty_complete=true log_complete=true raw_exact=true sink_failure=true original_commit_recovered=true")

# Unsupported governance through both ordinary and catalog command routers:
# no publication, no scope metadata on invalid responses, no original DB
# row change. Use an authenticated repo administrator's configured client;
# existing PG runtime-role tests separately prove no SQL DML privilege.
for operation in ("purge", "archive", "rename"):
    direct = cli(operation, "facts.md", "--format", "json", cwd=managed, code=2)
    assert direct.stdout == b"" and direct.stderr == b"UNSUPPORTED: operation not enabled\n", direct
    structured = machine(
        cli("strand", operation, "--remote", "fixture", "--repository", repo, "--strand", sid,
            "--format", "jsonl", cwd=managed, code=2),
        f"strand {operation}", "INVALID_INPUT",
    )
    assert structured["type"] == "error" and structured.get("scope") is None and structured.get("data") is None
assert content.read_bytes() == payload
assert cli(*raw_history).stdout == payload
assert machine(cli(*result_args), "result", "ACCEPTED") == accepted
assert authority_rows() == before_read
print("E5C_CLI_GOVERNANCE unsupported_purge_archive_rename=true no_row_change=true old_bytes_receipt_retained=true")

# Real restricted SSH session with a separately generated version/framing
# oracle; no protected operation is admitted after an incompatible HELLO.
profile = json.loads(PROFILE.read_text())
known = FIXTURE / "e5c-cli-known"
known.write_text("dot-e5-cli-fixture ssh-ed25519 " + profile["host_key"] + "\n")
ssh = [
    "/usr/bin/ssh", "-F", "/dev/null", "-T", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
    "-oHostKeyAlgorithms=ssh-ed25519", "-oHostKeyAlias=dot-e5-cli-fixture",
    "-oUserKnownHostsFile=" + str(known), "-oGlobalKnownHostsFile=/dev/null",
    "-oIdentitiesOnly=yes", "-oIdentityAgent=none", "-oControlMaster=no", "-oControlPath=none",
    "-oConnectTimeout=10", "-i", "/fixture/client", "-p", profile["port"],
    profile["user"] + "@" + profile["host"], "/opt/dot/bin/dot serve",
]


def frame(typ, raw):
    return struct.pack(">IB", len(raw), typ) + raw


def frames(raw):
    while raw:
        n, typ = struct.unpack(">IB", raw[:5])
        assert 0 < n <= 65536 and len(raw) >= n + 5
        yield typ, raw[5:n + 5]
        raw = raw[n + 5:]


query = {k: "" for k in ("strand_id", "name", "principal_id", "role")}
query.update(operation="repository_admit_v1", repository_id=repo,
             authority_id=profile["authority_id"], activation_id=profile["activation_id"])
operation = frame(3, json.dumps(query).encode())
valid = frame(1, b'{"protocol_min":1,"protocol_max":1}')
# The restricted fixture deliberately uses /nonexistent as the SSH user's
# home; sshd may emit precisely this setup diagnostic on stderr. Strip only
# that single known line, never Dot diagnostics or any other text.
fixture_home_warning = b"Could not chdir to home directory /nonexistent: No such file or directory\n"

def ssh_diagnostic(stderr):
    return stderr.removeprefix(fixture_home_warning)

p = subprocess.run(ssh, input=valid + operation, capture_output=True, timeout=30)
assert p.returncode == 0 and ssh_diagnostic(p.stderr) == b"", (p.returncode, p.stderr)
response = list(frames(p.stdout))
assert [kind for kind, _ in response] == [2, 3, 4, 3, 5], response
ack, begin, data, close, end = (raw for _, raw in response)
assert json.loads(ack) == {"protocol": 1, "principal_id": owner,
                           "authority_id": profile["authority_id"], "activation_id": profile["activation_id"]}, ack
spec = {"kind": "catalog_result", "length": str(len(data)), "sha256": hashlib.sha256(data).hexdigest()}
assert json.loads(begin) == dict(spec, operation="stream_begin") and json.loads(close) == {"operation": "stream_end"}, (begin, close)
assert json.loads(data)["query"] == query
assert json.loads(end) == {
    "query": query, "status": "OK", "item_count": "0", "length": spec["length"], "sha256": spec["sha256"],
}, end
for bad in (
    frame(1, b'{"protocol_min":2,"protocol_max":2}') + operation,
    frame(1, b'{"protocol_min":1,"protocol_max":2}') + operation,
    frame(1, b'{"protocol_min":"1","protocol_max":1}') + operation,
    struct.pack(">IB", 65537, 1),
    struct.pack(">IB", 3, 255) + b"bad",
    valid[:-1],
):
    p = subprocess.run(ssh, input=bad, capture_output=True, timeout=30)
    assert p.returncode == 5 and p.stdout == b"" and ssh_diagnostic(p.stderr) == b"INCOMPLETE\n", (
        p.returncode, p.stdout, p.stderr,
    )
assert authority_rows() == before_read
print("E5C_CLI_WIRE_COMPAT version_reported=true v1_admitted=true incompatible_or_invalid_hello=6 no_protected_output=true")
# E6.2 A06: exercise the actual client against an incompatible peer,
# not only the existing server-side invalid-HELLO cases above.
keys = Path("/etc/dot/authorized_keys")
original_keys, original_profile = keys.read_bytes(), PROFILE.read_bytes()
peer_key = FIXTURE / "e6-incompatible-key"
client_key = Path("/client-fs/e6-incompatible-key")
marker = Path("/client-fs/fault-evidence/incompatible-hello")
assert not marker.exists()
subprocess.run(["install", "-m", "0755", "/fixture/faultproxy", "/opt/dot/bin/faultproxy"], check=True)
subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(peer_key)], check=True)
subprocess.run(["install", "-m", "0600", "-o", str(ACTOR.pw_uid), "-g", str(ACTOR.pw_gid),
                str(peer_key), str(client_key)], check=True)
assert original_profile.count(b'/client-fs/client"') == 1
try:
    public_key = peer_key.with_suffix(".pub").read_bytes().strip()
    keys.write_bytes(original_keys + f'restrict,command="/opt/dot/bin/faultproxy incompatible-hello {owner}" '.encode() + public_key + b"\n")
    PROFILE.write_bytes(original_profile.replace(b'/client-fs/client"', str(client_key).encode() + b'"'))
    incompatible = machine(cli("log", "--format", "jsonl", cwd=managed, code=3),
                           "log", "DENIED_OR_UNAVAILABLE")
    assert incompatible["type"] == "error" and incompatible.get("data") is None
    assert json.loads(marker.read_bytes()) == dict(json.loads(ack), protocol=2)
    assert authority_rows() == before_read
finally:
    PROFILE.write_bytes(original_profile)
    keys.write_bytes(original_keys)
    client_key.unlink()
assert cli(*raw_history).stdout == payload
assert machine(cli(*result_args), "result", "ACCEPTED") == accepted
assert authority_rows() == before_read
print("E6_A06_INCOMPATIBLE_PEER actual_client=true protocol=2 exit=3 no_protected_output=true exact_rows=true")
# Reuse the actual unaccepted-before-send Pending left by the preceding
# Repository-local fault case. Never manufacture a server disposition.
original = json.loads((FIXTURE / "restore-before-control-commit.json").read_bytes())
key = original["request"]
assert original["authority_outcome"] == "UNKNOWN" and original["local_state"] == "PENDING"
pending_root = WORK / "local"
pending_live = pending_root / "concurrent-add"
pending_file = pending_live / "pending.md"
live_bytes = pending_file.read_bytes()


def registry(root, query, *params):
    with sqlite3.connect(f"file:{root}/.dot/registry.sqlite?mode=ro", uri=True) as db:
        return db.execute(query, params).fetchall()


[(workspace_id,)] = registry(pending_root, "SELECT workspace_id FROM workspace WHERE name=?", pending_live.name)
slot = pending_root / ".dot" / "workspaces" / workspace_id
manifest = slot / "pending" / key["request_id"] / "manifest"
state = slot / "state"
good, state_before = manifest.read_bytes(), state.read_bytes()
bad = bytes([good[0] ^ 1]) + good[1:]
require_same_rows = authority_rows()
try:
    manifest.write_bytes(bad)
    for op in ("result", "resolve"):
        envelope = machine(cli(op, "--pending", "--format", "json", cwd=pending_live, code=6),
                           op, "INTEGRITY_ERROR")
        assert envelope["authority_outcome"] is None and envelope["local_state"] == "PENDING", envelope
        assert envelope.get("request") is None and envelope.get("terminal") is None and envelope.get("accepted") is None
    assert manifest.read_bytes() == bad and state.read_bytes() == state_before and pending_file.read_bytes() == live_bytes
    assert authority_rows() == require_same_rows
finally:
    manifest.write_bytes(good)
print("E6_A06_CORRUPT_PENDING exit=6 no_terminal=true state_retained=true exact_rows=true")

detached = (
    "resolve", "--remote", "fixture", "--authority", original["authority_binding"],
    "--repository", key["repository_id"], "--strand", key["strand_id"],
    "--owner", key["principal_id"], "--request", key["request_id"], "--format", "json",
)
terminal = machine(cli(*detached), "resolve", "NOT_ACCEPTED")
assert terminal["authority_outcome"] == "NOT_ACCEPTED" and terminal["request"] == key and terminal["reason"] == "RESOLVED"
assert terminal["terminal"]["input_digest"] is None
rejected_rows = authority_rows()
mode = slot.stat().st_mode & 0o777
assert mode == 0o700
try:
    # Reads and the existing lock remain available, but creating a
    # replacement state file is denied to the non-root client.
    slot.chmod(0o500)
    blocked = machine(cli("result", "--pending", "--format", "jsonl", cwd=pending_live, code=7),
                      "result", "LOCAL_RECOVERY_REQUIRED")
    assert blocked["authority_outcome"] == "NOT_ACCEPTED" and blocked["local_state"] == "FINALIZATION_REQUIRED", blocked
    assert blocked["request"] == key and blocked["terminal"] == terminal["terminal"] and blocked.get("accepted") is None
    assert manifest.read_bytes() == good and state.read_bytes() == state_before
    assert pending_file.read_bytes() == live_bytes and authority_rows() == rejected_rows
finally:
    slot.chmod(mode)
recovered = machine(cli("result", "--pending", "--format", "json", cwd=pending_live),
                    "result", "NOT_ACCEPTED")
assert recovered["local_state"] == "READY" and recovered["request"] == key and recovered["terminal"] == blocked["terminal"]
assert pending_file.read_bytes() == live_bytes and not manifest.exists() and authority_rows() == rejected_rows
print("E6_A06_REJECTED_FINALIZE exit=7 original_rejection_retained=true recovered=true exact_rows=true")


@contextmanager
def fault_profile(mode):
    private = FIXTURE / f"{mode}-key"
    local = Path(f"/client-fs/{mode}-key")
    subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(private)], check=True)
    subprocess.run(["install", "-m", "0600", "-o", str(ACTOR.pw_uid), "-g", str(ACTOR.pw_gid),
                    str(private), str(local)], check=True)
    endpoint_key = private.with_suffix(".pub").read_bytes().strip()
    try:
        entry = f'restrict,command="/opt/dot/bin/faultproxy {mode} {owner}" '.encode() + endpoint_key + b"\n"
        keys.write_bytes(original_keys + entry)
        PROFILE.write_bytes(original_profile.replace(b'/client-fs/client"', str(local).encode() + b'"'))
        yield Path("/client-fs/fault-evidence") / mode
    finally:
        PROFILE.write_bytes(original_profile)
        keys.write_bytes(original_keys)
        local.unlink()


# Pause only on the actual PostgreSQL-backed Add CREATED terminal. Obstruct
# the previously empty state name after observing that terminal and before
# the client can publish. No edit to an existing workspace state or receipt.
add_name = "e6-a06-add-publication"
add_live = ROOT / add_name
add_live.mkdir(mode=0o700)
os.chown(add_live, ACTOR.pw_uid, ACTOR.pw_gid)
imported = add_live / "draft.txt"
imported.write_bytes(b"preserve original imported draft\n")
os.chown(imported, ACTOR.pw_uid, ACTOR.pw_gid)
with fault_profile("a06-add-hold") as mark:
    release = mark.with_name(mark.name + "-release")
    state_path = None
    with subprocess.Popen(["runuser", "-u", ACTOR.pw_name, "--", DOT,
                           "add", add_name, "--format", "jsonl"],
                          cwd=ROOT, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
        try:
            deadline = time.monotonic() + 15
            while not mark.is_file() and child.poll() is None and time.monotonic() < deadline:
                time.sleep(0.05)
            observed = json.loads(mark.read_bytes())
            akey = observed["query"]
            assert observed["outcome"] == "CREATED" and akey["repository_id"] == repo and akey["name"] == add_name
            [(workspace_id, recorded, add_strand)] = registry(
                ROOT, "SELECT w.workspace_id,a.request_id,w.strand_id FROM workspace w"
                      " JOIN add_intent a USING(workspace_id) WHERE w.name=? AND phase='ADD_INTENT'", add_name,
            )
            assert (recorded, add_strand) == (akey["request_id"], akey["strand_id"])
            assert sql(f"""SELECT outcome||'|'||proposed_strand_id||'|'||genesis_revision_id
                FROM dot.strand_creation_receipt WHERE repository_id='{repo}' AND request_id='{recorded}'""") == (
                f'CREATED|{add_strand}|{observed["genesis_revision_id"]}'
            )
            add_rows = authority_rows()
            state_path = ROOT / ".dot" / "workspaces" / workspace_id / "state"
            state_path.mkdir(mode=0o700)
            os.chown(state_path, ACTOR.pw_uid, ACTOR.pw_gid)
            release.touch()
            out, err = child.communicate(timeout=30)
            assert child.returncode == 7, (child.returncode, out, err)
            failed = machine(subprocess.CompletedProcess(child.args, child.returncode, out, err),
                             "add", "LOCAL_RECOVERY_REQUIRED")
            assert failed["type"] == "error" and failed.get("local_state") is None and failed.get("data") is None, failed
            [(retained, body)] = registry(ROOT, "SELECT request_id,body FROM add_intent WHERE workspace_id=?", workspace_id)
            assert retained == recorded and json.loads(body)["terminal"] == observed
            assert imported.read_bytes() == b"preserve original imported draft\n" and authority_rows() == add_rows
        finally:
            release.touch(exist_ok=True)
            if child.poll() is None:
                child.terminate()
            if state_path is not None and state_path.is_dir():
                state_path.rmdir()
replayed_add = machine(cli("add", add_name, "--format", "jsonl", cwd=ROOT), "add", "OK")
assert replayed_add["local_state"] == "READY" and replayed_add["scope"] == {"repository_id": repo, "strand_id": add_strand}
assert replayed_add["data"]["revision_id"] == observed["genesis_revision_id"] and replayed_add["data"]["sequence"] == "0"
assert registry(ROOT, "SELECT request_id FROM add_intent WHERE workspace_id=?", workspace_id) == []
assert imported.read_bytes() == b"preserve original imported draft\n" and authority_rows() == add_rows
print("E6_A06_ADD_PUBLICATION exit=7 verified_created=true exact_genesis_replayed=true exact_rows=true")

# An authenticated read-only command can time out without accepting
# ambiguity. Real data is staged, but a missing END cannot produce any
# item or complete record. The client itself must reach its idle deadline.
with fault_profile("a06-log-idle") as mark:
    start = time.monotonic()
    timed = machine(cli("log", "--format", "jsonl", cwd=managed, code=8, timeout=80), "log", "RETRYABLE")
    elapsed = time.monotonic() - start
    assert 55 <= elapsed <= 75, elapsed
    assert timed["type"] == "error" and timed.get("data") is None and timed.get("authority_outcome") is None, timed
    assert json.loads(mark.read_bytes())["status"] == "OK"
assert machine(cli(*result_args), "result", "ACCEPTED") == accepted and authority_rows() == add_rows
print("E6_A06_READ_IDLE exit=8 no_partial_output=true exact_rows=true")
# Exercise exit 9 end-to-end without bypassing the local Pending guard.
# This fixture has two independent legitimate callers for one original
# frozen key; the first publishes exact approved bytes over real SSH.
binding_name = "e6-a06-binding"
binding_live = ROOT / binding_name
binding_live.mkdir(mode=0o700)
os.chown(binding_live, ACTOR.pw_uid, ACTOR.pw_gid)
seed = machine(cli("add", binding_name, "--format", "json", cwd=ROOT), "add", "OK")
binding_file = binding_live / "facts.md"
binding_file.write_bytes(b"binding fixture bytes\n")
os.chown(binding_file, ACTOR.pw_uid, ACTOR.pw_gid)
frozen_output = cli("freeze", "--format", "json", cwd=binding_live)
freeze = machine(frozen_output, "freeze", "OK")["data"]
assert freeze["base_sequence"] == "0" and freeze["base_revision_id"] == seed["data"]["revision_id"]
(FIXTURE / "e6-a06-binding-freeze.json").write_bytes(frozen_output.stdout)
subprocess.run(["/fixture/ssh.test", "-test.v", "-test.run", "^TestOpenSSHE6CLIBindingFixture$"],
               check=True, timeout=45)
original_end = json.loads((FIXTURE / "e6-a06-binding-accepted.json").read_bytes())
frozen_key = freeze["request_key"]
assert original_end["status"] == "ACCEPTED" and original_end["sequence"] == "1"
assert all(original_end[k] == v for k, v in frozen_key.items())


def input_digest(asset, msg):
    message_bytes = msg.encode()
    metadata = b"DOT-COMMIT-METADATA-V1\0" + struct.pack(">Q", len(message_bytes)) + message_bytes + b"\0"
    meta_binding = b"DOT-METADATA-BINDING-V1\0\x01" + struct.pack(">Q", len(metadata)) + hashlib.sha256(metadata).digest()
    return hashlib.sha256(b"DOT-INPUT-BINDING-V2\0" + bytes.fromhex(asset) + hashlib.sha256(meta_binding).digest()).hexdigest()


message = "different approved fixture input"
wanted = input_digest(freeze["asset_digest"], message)
assert original_end["input_digest"] == input_digest(freeze["asset_digest"], "first approved fixture input")
assert original_end["input_digest"] != wanted
before_mismatch = authority_rows()
rejected_input = machine(cli("commit", "-m", message, "--expect", wanted, "--format", "jsonl",
                             cwd=binding_live, code=9), "commit", "REQUEST_BINDING_MISMATCH")
assert rejected_input["reason"] == "REQUEST_BINDING_MISMATCH" and rejected_input["authority_outcome"] == "UNKNOWN"
assert rejected_input["local_state"] == "PENDING" and rejected_input["original_input_digest"] == wanted
assert rejected_input.get("accepted") is None and rejected_input.get("terminal") is None
expected = dict(frozen_key)
expected["principal_id"] = expected.pop("owner_principal_id")
assert rejected_input["request"] == expected and authority_rows() == before_mismatch

# The authorized remote reader can see A for this key, but a workspace
# retaining B must not adopt or disclose A through either local recovery
# path. Snapshot actual protected bytes as well as the public status.
binding_workspace_id = seed["data"]["workspace_uuid"]
workspace_row = registry(ROOT, "SELECT * FROM workspace WHERE workspace_id=?", binding_workspace_id)
assert len(workspace_row) == 1
binding_slot = ROOT / ".dot" / "workspaces" / binding_workspace_id
binding_pending = binding_slot / "pending" / frozen_key["request_id"]
binding_package = binding_slot / "packages" / frozen_key["request_id"]
pending_manifest = json.loads((binding_pending / "manifest").read_bytes())
assert pending_manifest["input_digest"] == wanted and pending_manifest["request"] == frozen_key["request_id"]
assert pending_manifest["base"]["revision"] == freeze["base_revision_id"]


def binding_local_snapshot():
    snapshot = {}
    for p in (binding_slot, *sorted(binding_slot.rglob("*"))):
        st = p.lstat()
        assert not p.is_symlink() and (p.is_dir() or p.is_file()), p
        snapshot[p.relative_to(binding_slot)] = (
            st.st_dev, st.st_ino, st.st_mode, p.read_bytes() if p.is_file() else None,
        )
    return snapshot


before_local = binding_local_snapshot()
assert all(p.relative_to(binding_slot) in before_local for p in (
    binding_slot / "state", binding_pending / "manifest", binding_pending / "descriptor",
    binding_pending / "metadata", binding_package / "candidate" / "facts.md",
    binding_slot / "generations",
))
assert (binding_package / "candidate" / "facts.md").read_bytes() == b"binding fixture bytes\n"
before_status = machine(cli("status", "--format", "json", cwd=binding_live), "status", "OK")
assert before_status["local_state"] == "PENDING" and before_status["data"]["pending_input_digest"] == wanted
assert before_status["data"]["base_revision_id"] == freeze["base_revision_id"]
assert before_status["data"]["base_sequence"] == "0"
assert before_status["data"].get("latest_disposition") is None
assert all(before_status["data"]["pending_key"][k] == v for k, v in frozen_key.items())


def assert_binding_state_unchanged():
    assert authority_rows() == before_mismatch
    assert registry(ROOT, "SELECT * FROM workspace WHERE workspace_id=?", binding_workspace_id) == workspace_row
    assert binding_local_snapshot() == before_local
    assert machine(cli("status", "--format", "json", cwd=binding_live), "status", "OK") == before_status
    assert binding_file.read_bytes() == b"binding fixture bytes\n"


for op in ("result", "resolve"):
    attempt = cli(op, "--pending", "--format", "json", cwd=binding_live, code=9)
    outcome = machine(attempt, op, "REQUEST_BINDING_MISMATCH")
    assert outcome["reason"] == "REQUEST_BINDING_MISMATCH" and outcome["authority_outcome"] == "UNKNOWN"
    assert outcome["local_state"] == "PENDING" and outcome["original_input_digest"] == wanted
    assert outcome["request"] == expected and outcome["authority_binding"] == freeze["authority_binding"]
    assert all(outcome.get(k) is None for k in ("terminal", "accepted", "latest_disposition", "serving_authority_binding"))
    assert all(original_end[k].encode() not in attempt.stdout for k in ("input_digest", "transaction_id", "revision_id"))
    assert_binding_state_unchanged()

fresh = machine(cli("commit", "-m", "fresh request must remain blocked", "--format", "json",
                    cwd=binding_live, code=7), "commit", "LOCAL_RECOVERY_REQUIRED")
assert fresh["local_state"] == "PENDING"
assert all(fresh.get(k) is None for k in ("request", "authority_outcome", "terminal", "accepted"))
assert_binding_state_unchanged()
original_result = machine(
    cli("result", "--remote", "fixture", "--authority", freeze["authority_binding"],
        "--repository", frozen_key["repository_id"], "--strand", frozen_key["strand_id"],
        "--owner", frozen_key["owner_principal_id"], "--request", frozen_key["request_id"], "--format", "json"),
    "result", "ACCEPTED",
)
assert original_result["request"] == expected and original_result["local_state"] is None
assert original_result["accepted"] == {k: original_end[k] for k in (
    "transaction_id", "revision_id", "base_revision_id", "sequence", "base_sequence", "input_digest",
)}
assert binding_file.read_bytes() == b"binding fixture bytes\n" and authority_rows() == before_mismatch
print("E6_A06_BINDING_MISMATCH exit=9 pending_retained=true exact_original_receipt=true exact_rows=true")
print("E6_A06_BINDING_PENDING_RECOVERY result_exit=9 resolve_exit=9 no_terminal=true fresh_commit_blocked=true local_bytes_unchanged=true exact_original_receipt=true exact_rows=true")

# Q01-A: three real, dirty, independently addressable Strand targets.
# Test multiple targets in one command, not two sequential commits. Both
# rejected forms must leave every table and local observation unchanged.
other_root = WORK / "alternate"
assert other_root.is_dir()
scopes = []
for root, target, draft in (
    (ROOT, "e6-q01-primary", b"primary draft\n"),
    (ROOT, "e6-q01-sibling", b"same repository draft\n"),
    (other_root, "e6-q01-other", b"other repository draft\n"),
):
    live = root / target
    live.mkdir(mode=0o700)
    os.chown(live, ACTOR.pw_uid, ACTOR.pw_gid)
    added = machine(cli("add", target, "--format", "json", cwd=root), "add", "OK")
    f = live / "facts.md"
    f.write_bytes(draft)
    os.chown(f, ACTOR.pw_uid, ACTOR.pw_gid)
    scopes.append((live, added["scope"], draft))
(primary, primary_scope, _), (peer, peer_scope, _), (other, other_scope, _) = scopes
assert primary_scope["repository_id"] == peer_scope["repository_id"] == repo
assert other_scope["repository_id"] != repo
assert len({scope["strand_id"] for _, scope, _ in scopes}) == 3
extra = primary / "notes.md"
extra_bytes = b"second asset in the same accepted Strand\n"
extra.write_bytes(extra_bytes)
os.chown(extra, ACTOR.pw_uid, ACTOR.pw_gid)


def observe_targets():
    observed = []
    for live, scope, draft in scopes:
        d = machine(cli("status", "--format", "json", cwd=live), "status", "OK")
        assert d["scope"] == scope and d["local_state"] == "READY" and d["data"]["dirty"], d
        assert d["data"].get("pending_key") is None and (live / "facts.md").read_bytes() == draft
        observed.append(d)
    return observed


observations = observe_targets()
original_rows = authority_rows()
for second in (peer, other):
    for destinations in ((str(primary), str(second)), (str(primary), "--workspace", str(second))):
        denied = machine(
            cli("commit", *destinations, "-m", "unsupported two-scope submission",
                "--format", "jsonl", cwd=ROOT, code=2),
            "commit", "INVALID_INPUT",
        )
        assert denied["type"] == "error" and all(
            denied.get(k) is None for k in ("request", "authority_outcome", "accepted", "terminal")
        ), denied
        assert authority_rows() == original_rows
        assert observe_targets() == observations and extra.read_bytes() == extra_bytes

# One Strand with two assets is a supported atomic control. Keep both peers
# at their original Workspace observation and compare all non-target SQL
# rows, not only the three HEAD counters.
single = machine(
    cli("commit", primary.name, "-m", "single Strand two assets", "--format", "json", cwd=ROOT),
    "commit", "ACCEPTED",
)
assert single["authority_outcome"] == "ACCEPTED" and single["local_state"] == "READY", single
assert (single["request"]["repository_id"], single["request"]["strand_id"]) == (
    primary_scope["repository_id"], primary_scope["strand_id"],
)
assert single["accepted"]["sequence"] == "1" and single["accepted"]["base_sequence"] == "0"
target_id = primary_scope["strand_id"]
assert sql(f"""SELECT path||'|'||encode(c.bytes,'hex') FROM dot.assets a
    JOIN dot.asset_versions v USING(repository_id,strand_id,asset_id)
    JOIN dot.contents c USING(repository_id,strand_id,digest)
    WHERE a.repository_id='{repo}' AND a.strand_id='{target_id}' AND v.seq=1
    ORDER BY path COLLATE "C" """).splitlines() == [
    f"facts.md|{scopes[0][2].hex()}", f"notes.md|{extra_bytes.hex()}",
]
assert sql(f"""SELECT count(*) FROM dot.request_results
    WHERE repository_id='{repo}' AND strand_id='{target_id}' AND outcome=1 AND accepted_seq=1""") == "1"


def outside_target(rows):
    return {
        table: [line for line in values.splitlines()
                if not all(json.loads(line).get(k) == v for k, v in primary_scope.items())]
        for table, values in rows.items()
    }


assert outside_target(authority_rows()) == outside_target(original_rows)
for (live, _, draft), observed in zip(scopes[1:], observations[1:], strict=True):
    assert machine(cli("status", "--format", "json", cwd=live), "status", "OK") == observed
    assert (live / "facts.md").read_bytes() == draft
print("E6_Q01_SINGLE_STRAND complete same_repository_rejected=true cross_repository_rejected=true exact_rows=true no_pending=true single_strand_two_assets=true")

print("E5C_CLI_CONTRACT complete")
