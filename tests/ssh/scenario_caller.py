#!/usr/bin/env python3
"""Disposable independent Python caller and separate privileged SQL oracle.

Only synthetic assets. The caller invokes public CLI as the configured
editor; SQL reads are test assertions, never part of a Dot client operation.
No Dot package, generated client, model, or alternate acceptance path.
"""
import hashlib
import json
import os
from pathlib import Path
import pwd
import struct
import subprocess
import sys
import time

assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1" and os.geteuid() == 0
USER = pwd.getpwnam("dotfixture")
OWNER = "00000000-0000-4000-8000-000000000003"
WORK = Path("/client-fs/work")
assert sys.argv[1:] in ([], ["--longitudinal"])
LONGITUDINAL = sys.argv[1:] == ["--longitudinal"]
EVIDENCE = Path("/fixture/longitudinal-caller" if LONGITUDINAL else "/fixture/scenario-caller")
EVIDENCE.mkdir(mode=0o700)
serial = 0


def sql(query):
    return subprocess.check_output(
        ["psql", "-X", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-Atc", query],
        text=True,
    ).strip()


REPO = sql("SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'")
assert REPO


def cli(*args, root=None, code=0, raw=False):
    global serial
    serial += 1
    argv = ["runuser", "-u", USER.pw_name, "--", "/opt/dot/bin/dot", *args]
    if not raw:
        argv += ["--format", "json"]
    p = subprocess.run(argv, cwd=root, capture_output=True, timeout=120)
    prefix = EVIDENCE / f"{serial:04d}-{args[0]}"
    prefix.with_suffix(".stdout").write_bytes(p.stdout)
    prefix.with_suffix(".stderr").write_bytes(p.stderr)
    prefix.with_suffix(".json").write_text(json.dumps(
        {"argv": argv, "cwd": str(root), "exit": p.returncode}, ensure_ascii=False))
    assert p.returncode == code, (argv, p.returncode, p.stdout, p.stderr)
    return p.stdout if raw else json.loads(p.stdout)


def new(name):
    instance = WORK / name
    cli("clone", "dotfixture@127.0.0.1:fixture/operator-bootstrap-fixture.dot", str(instance))
    root = instance / name
    root.mkdir(mode=0o700)
    os.chown(root, USER.pw_uid, USER.pw_gid)
    cli("add", name, root=instance)
    strand = sql(f"SELECT strand_id FROM dot.strands WHERE repository_id='{REPO}' AND name='{name}'")
    assert strand and head(strand) == 0
    return strand, root


def checkout(strand, name, rev=None, seq=None):
    label = sql(f"SELECT name FROM dot.strands WHERE repository_id='{REPO}' AND strand_id='{strand}'")
    assert label
    instance = WORK / name
    cli("clone", "dotfixture@127.0.0.1:fixture/operator-bootstrap-fixture.dot", str(instance))
    root = instance / label
    if rev:
        cli("checkout", label, "--revision", rev, root=instance)
    if seq is not None:
        assert root.is_dir()
        assert head(strand) == seq
    return root


def historical(strand, command, *args, raw=False, code=0):
    return cli(command, "--remote", "fixture", "--repository", REPO,
               "--strand", strand, *args, raw=raw, code=code)


def head(strand):
    return int(sql(f"SELECT head_seq FROM dot.strands WHERE repository_id='{REPO}' AND strand_id='{strand}'"))


def put(root, name, data):
    target = root / name
    missing = []
    parent = target.parent
    while not parent.exists():
        missing.append(parent)
        parent = parent.parent
    for d in reversed(missing):
        d.mkdir(mode=0o700)
        os.chown(d, USER.pw_uid, USER.pw_gid)
    target.write_bytes(data)
    os.chown(target, USER.pw_uid, USER.pw_gid)


def tree(root):
    return {str(p.relative_to(root)): p.read_bytes()
            for p in root.rglob("*") if p.is_file()}


def hash_bytes(data):
    return hashlib.sha256(data).digest()


def u64(n):
    return struct.pack(">Q", n)


def binding(asset_digest, message, context):
    m = message.encode()
    c = context.encode() if context is not None else None
    meta = b"DOT-COMMIT-METADATA-V1\0" + u64(len(m)) + m
    meta += b"\0" if c is None else b"\1" + u64(len(c)) + c
    md = hash_bytes(b"DOT-METADATA-BINDING-V1\0\1" + u64(len(meta)) + hash_bytes(meta))
    return hash_bytes(b"DOT-INPUT-BINDING-V2\0" + bytes.fromhex(asset_digest) + md).hex()


def approved(root, strand, expected, message, context=None, conflict=False, mismatch=False):
    before = head(strand)
    f = cli("freeze", root=root)["data"]
    assert f["candidate_complete"] and int(f["candidate_count"]) == len(expected)
    assert f["request_key"]["strand_id"] == strand
    assert f["request_key"]["owner_principal_id"] == OWNER
    assert tree(Path(f["validation_view"]["candidate_path"])) == expected
    assert {a["path"]: a["content"]["sha256"] for a in f["candidate_manifest"]} == {
        name: hash_bytes(data).hex() for name, data in expected.items()
    }
    assert head(strand) == before
    digest = binding(f["asset_digest"], message, context)
    args = ["commit", "-m", message, "--expect", digest]
    if context is not None:
        args += ["--context", context]
    if mismatch:
        bad = args.copy()
        bad[2] += " changed"
        out = cli(*bad, root=root, code=2)
        assert out["status"] == "REVIEW_MISMATCH" and head(strand) == before
    # Persist the independent review before invoking the accepting CLI.
    review = EVIDENCE / (f["request_key"]["request_id"] + ".approval")
    with review.open("xb") as out:
        out.write(json.dumps({"freeze": f, "input_digest": digest, "message": message,
                              "context": context}, ensure_ascii=False).encode())
        out.flush()
        os.fsync(out.fileno())
    fd = os.open(EVIDENCE, os.O_RDONLY | os.O_DIRECTORY)
    try:
        os.fsync(fd)
    finally:
        os.close(fd)
    out = cli(*args, root=root, code=4 if conflict else 0)
    assert out["request"]["request_id"] == f["request_key"]["request_id"]
    assert out["original_input_digest"] == digest
    assert out["local_state"] == "READY"
    key = f["request_key"]["request_id"]
    assert sql(f"SELECT count(*) FROM dot.request_results WHERE repository_id='{REPO}' "
               f"AND strand_id='{strand}' AND request_id='{key}'") == "1"
    if conflict:
        assert out["authority_outcome"] == "NOT_ACCEPTED" and out["reason"] == "CONFLICT"
        assert head(strand) == before
        assert tree(Path(f["validation_view"]["candidate_path"])) == expected
        return None
    assert out["authority_outcome"] == "ACCEPTED"
    assert out["accepted"]["input_digest"] == digest
    assert int(out["accepted"]["sequence"]) == before + 1 == head(strand)
    assert sql(f"SELECT count(*) FROM dot.request_results WHERE repository_id='{REPO}' "
               f"AND strand_id='{strand}' AND request_id='{key}' AND outcome=1 "
               f"AND encode(input_digest,'hex')='{digest}'") == "1"
    if LONGITUDINAL:
        # Print compact per-transaction evidence before another invocation.
        # Raw CLI artifacts remain in the disposable fixture until export.
        expected_hashes = {name: hash_bytes(data).hex() for name, data in sorted(expected.items())}
        print("LONGITUDINAL_RECEIPT " + json.dumps({
            "key": f["request_key"], "authority": f["authority_binding"],
            "base": f["base_revision_id"], "base_manifest": f["base_manifest_digest"],
            "asset_digest": f["asset_digest"], "input_digest": digest,
            "message": message, "context": context, "accepted": out["accepted"],
            "expected_sha256": expected_hashes,
            "candidate_identity": [
                {"path": a["path"], "asset_id": a.get("asset_id"), "version_id": a.get("version_id")}
                for a in f["candidate_manifest"]
            ],
        }, ensure_ascii=False, sort_keys=True, separators=(",", ":")), flush=True)
    return out["accepted"]["revision_id"]


def verify_pin(strand, revision, name, expected):
    root = checkout(strand, name, revision)
    assert tree(root) == expected
    return root


def longitudinal():
    # An independent fixed sequence of 3,000 accepted customer revisions.
    # No fixture loader or direct history writes. Each approved invocation
    # checks the full candidate before any accepting CLI and exact SQL result.
    started = time.monotonic()
    strand, root = new("scenario-customer-long")
    other, other_root = new("scenario-customer-long-other")
    other_bytes = {"understanding.md": b"independent customer\n"}
    put(other_root, "understanding.md", other_bytes["understanding.md"])
    cli("commit", "-m", "independent customer", root=other_root)
    assert head(other) == 1
    current = {
        "understanding.md": b"",
        "opportunities/O-001.json": b"",
        "objectives/G-001.json": b"",
        "activities/A-001.json": b'{"seller":"open"}',
        "activities/A-002.json": b'{"temporary":"initial"}',
        "evidence-index.json": b"",
        "product-notes.md": b"unchanged product\n",
    }
    milestones = {}
    prior = None
    stages = ("inquiry", "capacity confirmed", "timing clarified",
              "capacity corrected", "seller responsibility remains", "financing constraint")
    sample_steps = {1, 2, 6, 99, 100, 101, 499, 500, 999, 1000, 1500, 1999, 2000, 2500, 2999, 3000}
    immutable_product = None
    immutable_responsibility = None
    obsolete_asset = None
    for i in range(1, 3001):
        stage = stages[(i - 1) % len(stages)]
        current["understanding.md"] = f"window {i}: {stage}\n".encode()
        current["opportunities/O-001.json"] = json.dumps({"window": i, "stage": stage}).encode()
        current["objectives/G-001.json"] = json.dumps({"window": i, "goal": "verify capacity"}).encode()
        current["evidence-index.json"] = json.dumps({"evidence": f"E{i}", "prior": prior}).encode()
        # Real delete then recreate of the same ordinary path, with an
        # independent still-open seller responsibility untouched.
        if i == 100:
            del current["activities/A-002.json"]
            (root / "activities/A-002.json").unlink()
        elif i == 101:
            current["activities/A-002.json"] = b'{"temporary":"recreated"}'
        for name, data in current.items():
            path = root / name
            if not path.exists() or path.read_bytes() != data:
                put(root, name, data)
        message = f"window {i}: {stage}"
        context = json.dumps({"evidence": f"E{i}", "prior": prior}, separators=(",", ":"))
        pin = approved(root, strand, current, message, context)
        assert pin and pin != prior
        prior = pin
        if i in sample_steps:
            # Fresh independent pinned checkout verifies accepted bytes,
            # and freeze of that historical view exposes accepted IDs.
            view = verify_pin(strand, pin, f"scenario-long-pin-{i:04}", current)
            f = cli("freeze", root=view)["data"]
            assets = {a["path"]: a for a in f["candidate_manifest"]}
            assert f["base_revision_id"] == pin and int(f["base_sequence"]) == i
            assert not f["changes"]
            product = assets["product-notes.md"]
            responsibility = assets["activities/A-001.json"]
            if i == 1:
                immutable_product, immutable_responsibility = product, responsibility
                obsolete_asset = assets["activities/A-002.json"]["asset_id"]
            assert product == immutable_product and responsibility == immutable_responsibility
            if i == 100:
                assert "activities/A-002.json" not in assets
            if i >= 101:
                assert assets["activities/A-002.json"]["asset_id"] != obsolete_asset
            milestones[i] = (pin, current.copy())
            print(f"LONGITUDINAL_PIN verified sequence={i} revision={pin}", flush=True)
        if i % 100 == 0:
            assert head(strand) == i and head(other) == 1
            print(f"LONGITUDINAL_PROGRESS accepted={i}/3000 elapsed_seconds={time.monotonic()-started:.3f}", flush=True)
    # Re-read early, middle and final history AFTER all 3,000 real accepts.
    for i in (1, 100, 101, 1000, 2000, 3000):
        pin, expected = milestones[i]
        verify_pin(strand, pin, f"scenario-long-final-pin-{i:04}", expected)
    assert head(strand) == 3000 and head(other) == 1
    assert sql(f"SELECT count(*) FROM dot.request_results WHERE repository_id='{REPO}' "
               f"AND strand_id='{strand}' AND outcome=1") == "3000"
    assert sql(f"SELECT count(*) FROM dot.request_results WHERE repository_id='{REPO}' "
               f"AND strand_id='{strand}'") == "3000"
    print(f"SCENARIO_S4_LONG complete revisions=3000 pins={len(milestones)} "
          f"elapsed_seconds={time.monotonic()-started:.3f}", flush=True)


if LONGITUDINAL:
    longitudinal()
    sys.exit(0)


# Reference application policy lives in the caller. These gates precede
# even Freeze; only a permitted candidate can reach the shared CLI adapter.
def app_policy(files):
    return None if json.loads(files["state.json"])["step"] == 2 else "INVALID_TRANSITION"


def memory_policy(files):
    return None if json.loads(files["open-items.json"])["seller"] == "open" else "UNPROVEN_CLOSURE"


def knowledge_policy(files):
    return None if json.loads(files["dataset-001.json"])["item"] == 1 else "CATALOG_KEY_MISMATCH"


def apply_policy(root, strand, policy, message, *, accept=approved):
    candidate = tree(root)
    rejected = policy(candidate)
    if rejected is not None:
        return rejected, None
    return None, accept(root, strand, candidate, message)


def scope_rows(strands):
    ids = ",".join(f"'{strand}'" for strand in strands)
    return {
        table: sql(f"SELECT to_jsonb(t)::text FROM dot.{table} t "
                   f"WHERE repository_id='{REPO}' AND strand_id IN ({ids}) "
                   'ORDER BY to_jsonb(t)::text COLLATE "C"')
        for table in ("strands", "revisions", "assets", "asset_versions", "contents", "request_results")
    }


def refuse_candidate(scenario, root, strand, policy, expected_reason, peers=()):
    def forbidden(*args, **kwargs):
        raise AssertionError("caller rejection crossed the Dot acceptance boundary")

    strands = (strand, *peers)
    rows = scope_rows(strands)
    before_heads = tuple(head(s) for s in strands)
    candidate, before_serial = tree(root), serial
    assert apply_policy(root, strand, policy, scenario, accept=forbidden) == (expected_reason, None)
    assert serial == before_serial, "rejected candidate invoked Dot"
    assert tree(root) == candidate, "rejection discarded local bytes"
    assert tuple(head(s) for s in strands) == before_heads
    assert scope_rows(strands) == rows, "rejection changed authoritative rows"
    print(f"SCENARIO_{scenario}_CALLER_REJECT reason={expected_reason} cli_calls=0 rows_unchanged=true local_preserved=true", flush=True)


# E6.1: a domain schema/layout migration is an ordinary whole-Strand
# transaction. Compare immutable prior rows and historical bytes, without
# creating a domain history table or alternate acceptance authority.
def refactor(scenario, root, strand, previous_pin, previous, removed, added, peers=()):
    assert tree(root) == previous
    old_head = head(strand)
    old_rows = scope_rows((strand,))
    peer_rows = scope_rows(peers) if peers else None
    expected = previous.copy()
    for name in removed:
        del expected[name]
        (root / name).unlink()
    for name, data in added.items():
        assert name not in expected
        expected[name] = data
        put(root, name, data)
    assert tree(root) == expected
    # Intermediate offline edits must not become accepted history.
    assert head(strand) == old_head and scope_rows((strand,)) == old_rows
    message = f"{scenario} application schema/layout v2"
    context = json.dumps({"schema": 2, "previous": previous_pin}, separators=(",", ":"))
    pin = approved(root, strand, expected, message, context)
    assert pin != previous_pin and head(strand) == old_head + 1
    after = scope_rows((strand,))
    for table in ("revisions", "asset_versions", "request_results"):
        before_rows = set(old_rows[table].splitlines())
        after_rows = set(after[table].splitlines())
        assert before_rows <= after_rows, (scenario, table, "old immutable rows changed")
    assert len(after["revisions"].splitlines()) == len(old_rows["revisions"].splitlines()) + 1
    assert len(after["request_results"].splitlines()) == len(old_rows["request_results"].splitlines()) + 1
    if peers:
        assert scope_rows(peers) == peer_rows
    verify_pin(strand, previous_pin, f"e6-{scenario.lower()}-schema-old", previous)
    verify_pin(strand, pin, f"e6-{scenario.lower()}-schema-new", expected)
    print(f"E6_1_{scenario}_SCHEMA_REFACTOR old_pin_exact=true new_pin_exact=true "
          "offline_history_unchanged=true old_immutable_rows_preserved=true "
          "same_cli=true peer_rows_unchanged=true", flush=True)


# S1 subset: opaque shared domain identifier, independent Strands and
# multi-asset acceptance. The caller explicitly chooses domain legitimacy.
a, ar = new("scenario-app-a")
b, br = new("scenario-app-b")
initial = {"state.json": b'{"id":"shared","step":1}', "notes.md": b"initial\n"}
for root in (ar, br):
    for name, data in initial.items():
        put(root, name, data)
a1 = approved(ar, a, initial, "app A initial")
b1 = approved(br, b, initial, "app B initial")
b_before = scope_rows((b,))
a2map = dict(initial, **{"state.json": b'{"id":"shared","step":2}', "attachment.bin": b"\0\xff\x01"})
for name, data in a2map.items():
    put(ar, name, data)
a2 = approved(ar, a, a2map, "app A change", '{"evidence":"S1"}', mismatch=True)
assert head(b) == 1 and scope_rows((b,)) == b_before
assert historical(a, "show", "--revision", a2)["data"]["revision"]["context"] == '{"evidence":"S1"}'
verify_pin(a, a1, "scenario-app-a-old", initial)
verify_pin(a, a2, "scenario-app-a-new", a2map)
verify_pin(b, b1, "scenario-app-b-old", initial)
# S1.3 explicitly accepts B's independent same identifier after A's R2.
a_before = scope_rows((a,))
b2map = dict(initial, **{"shared-ref.json": b'{"id":"shared","independent":true}'})
put(br, "shared-ref.json", b2map["shared-ref.json"])
b2 = approved(br, b, b2map, "app B same ordinary identifier")
assert head(b) == 2 and scope_rows((a,)) == a_before
verify_pin(b, b2, "e6-s1-b-independent", b2map)
print("E6_1_S1_SHARED_IDENTIFIER both_accepted=true exact_peer_rows=true exact_metadata=true", flush=True)
print("SCENARIO_S1_SUBSET complete", flush=True)
put(ar, "state.json", b'{"id":"shared","step":99}')
refuse_candidate("S1", ar, a, app_policy, "INVALID_TRANSITION", peers=(b,))
# Deliberate scoped control: owner explicitly approves the identical bytes
# in this disposable fixture without the application policy.
opaque = tree(ar)
opaque_pin = approved(ar, a, opaque, "explicit opaque-byte control")
assert opaque_pin and head(a) == 3 and head(b) == 2
verify_pin(a, opaque_pin, "scenario-app-a-opaque-control", opaque)
print("SCENARIO_S1_OPAQUE_CONTROL identical_rejected_bytes_accepted=true", flush=True)
refactor("S1", ar, a, opaque_pin, opaque, ("state.json",),
         {"model/state-v2.json": b'{"schema":2,"customer":{"id":"shared"},"progress":99}'},
         peers=(b,))

# S2 subset: correction retains open item identity, stale rejection,
# deletion and historical bytes. Freeze shows unchanged asset identity.
m, mr = new("scenario-memory")
research, research_root = new("scenario-memory-research")
research_files = {"sources.json": b'{"source":"synthetic","checked":true}'}
put(research_root, "sources.json", research_files["sources.json"])
research_pin = approved(research_root, research, research_files, "research independent")
research_before = scope_rows((research,))
m1map = {"facts.md": b"capacity 80\n", "open-items.json": b'{"seller":"open"}'}
for name, data in m1map.items():
    put(mr, name, data)
m1 = approved(mr, m, m1map, "memory initial")
stale = verify_pin(m, m1, "scenario-memory-stale", m1map)
def asset(root, path):
    return next(a for a in cli("freeze", root=root)["data"]["candidate_manifest"] if a["path"] == path)
unchanged = asset(mr, "open-items.json")
m2map = dict(m1map, **{"facts.md": b"capacity 60\n"})
offline_before = scope_rows((m, research))
put(mr, "facts.md", m2map["facts.md"])
assert tree(mr) == m2map and scope_rows((m, research)) == offline_before
m2_context = json.dumps({"prior": m1}, separators=(",", ":"))
m2 = approved(mr, m, m2map, "correct capacity", m2_context)
assert historical(m, "show", "--revision", m2)["data"]["revision"]["context"] == m2_context
assert asset(mr, "open-items.json") == unchanged
# The application reads exact earlier bytes and uses that evidence for a
# new correction; an unmodified responsibility keeps its exact identity.
old_fact = historical(m, "show", "--revision", m1, "--path", "facts.md", "--output", "-", raw=True)
assert old_fact == m1map["facts.md"]
corrected = old_fact.replace(b"80", b"70")
corrected_map = dict(m2map, **{"facts.md": corrected})
put(mr, "facts.md", corrected)
correction_context = json.dumps({"prior": m1, "evidence_sha256": hash_bytes(old_fact).hex()}, separators=(",", ":"))
correction = approved(mr, m, corrected_map, "correct from exact old reference", correction_context)
assert asset(mr, "open-items.json") == unchanged
verify_pin(m, correction, "e6-memory-correction-pin", corrected_map)
revision = historical(m, "show", "--revision", correction)["data"]["revision"]
assert revision["message"] == "correct from exact old reference" and revision["context"] == correction_context
# S2.4 must conflict against R3, not R2. Only a new rejected receipt
# may be written; every accepted row and independent research row stays exact.
assert head(m) == 3 and tree(mr) == corrected_map
before_conflict = scope_rows((m,))
stale_map = dict(m1map, **{"facts.md": b"stale proposal\n"})
put(stale, "facts.md", stale_map["facts.md"])
assert approved(stale, m, stale_map, "stale R1 after R3", conflict=True) is None
after_conflict = scope_rows((m,))
for table in ("strands", "revisions", "assets", "asset_versions", "contents"):
    assert before_conflict[table] == after_conflict[table], table
old_receipts = set(before_conflict["request_results"].splitlines())
new_receipts = set(after_conflict["request_results"].splitlines())
assert old_receipts <= new_receipts and len(new_receipts - old_receipts) == 1
conflict_receipt = json.loads(next(iter(new_receipts - old_receipts)))
assert conflict_receipt["reason"] == "CONFLICT" and conflict_receipt["owner_principal_id"] == OWNER
# A stale bound conflict deliberately stores no accepted/base sequence.
assert conflict_receipt["base_seq"] is None and conflict_receipt["accepted_seq"] is None
assert conflict_receipt["input_digest"] is not None
assert head(m) == 3 and tree(mr) == corrected_map and tree(stale) == stale_map
assert scope_rows((research,)) == research_before
verify_pin(m, correction, "e6-memory-r3-after-conflict", corrected_map)
print("E6_1_S2_STALE_R1_AFTER_R3 head=3 history_unchanged=true exact_conflict_receipt=true local_preserved=true research_unchanged=true", flush=True)
(mr / "facts.md").unlink()
m4map = {"open-items.json": m1map["open-items.json"]}
m4 = approved(mr, m, m4map, "delete obsolete fact")
assert historical(m, "show", "--revision", m4)["data"]["revision"].get("context") is None
assert historical(m, "show", "--revision", correction, "--path", "facts.md", "--output", "-", raw=True) == corrected
print("E6_1_S2_EXACT_PRIOR correction=true provenance=true absent_context=true deleted_history_exact=true", flush=True)
verify_pin(m, m1, "scenario-memory-r1", m1map)
verify_pin(m, m2, "scenario-memory-r2", m2map)
verify_pin(m, m4, "scenario-memory-r4", m4map)
print("SCENARIO_S2_SUBSET complete", flush=True)
put(mr, "open-items.json", b'{"seller":"closed"}')
refuse_candidate("S2", mr, m, memory_policy, "UNPROVEN_CLOSURE")
put(mr, "open-items.json", m4map["open-items.json"])
assert tree(mr) == m4map
assert scope_rows((research,)) == research_before
refactor("S2", mr, m, m4, m4map, ("open-items.json",),
         {"responsibilities/open-v2.json": b'{"schema":2,"items":[{"owner":"seller","status":"open"}]}'},
         peers=(research,))
verify_pin(research, research_pin, "e6-s2-research-pin", research_files)

# S3 subset: exactly 200 deterministic text, JSON and binary assets;
# independently compare full old/new pinned views and one-asset update.
k, kr = new("scenario-knowledge")
datasets, datasets_root = new("scenario-knowledge-datasets")
dataset_peer = {"independent.json": b'{"dataset":"independent","version":1}'}
put(datasets_root, "independent.json", dataset_peer["independent.json"])
dataset_pin = approved(datasets_root, datasets, dataset_peer, "independent dataset")
datasets_before = scope_rows((datasets,))
k1map = {}
for n in range(200):
    if n % 3 == 0:
        path, data = f"manual-{n:03}.md", f"manual {n}\n".encode()
    elif n % 3 == 1:
        path, data = f"dataset-{n:03}.json", json.dumps({"item": n}).encode()
    else:
        path, data = f"binary-{n:03}.bin", bytes([0, n, 255])
    k1map[path] = data
    put(kr, path, data)
k1 = approved(kr, k, k1map, "knowledge collection")
reader = verify_pin(k, k1, "scenario-knowledge-reader", k1map)
k2map = dict(k1map, **{"manual-000.md": b"revised manual\n"})
put(kr, "manual-000.md", k2map["manual-000.md"])
k2 = approved(kr, k, k2map, "revise one asset")
cli("update", root=reader)
assert tree(reader) == k2map
verify_pin(k, k1, "scenario-knowledge-old", k1map)
assert head(k) == 2 and k1 != k2
old_binary = historical(k, "show", "--revision", k1, "--path", "binary-002.bin", "--output", "-", raw=True)
assert old_binary == k1map["binary-002.bin"]
diff = historical(k, "diff", "--from", k1, "--to", k2)
assert diff["status"] == "OK" and diff["item_count"] == "1"
assert [(row["path"], row["operation"]) for row in diff["data"]["changes"]] == [("manual-000.md", "MODIFIED")]
assert diff["data"]["content_comparison"] == "not_supported"
print("E6_1_S3_EXACT_DETAIL old_binary=true exact_diff=true content_diff_not_supported=true", flush=True)
print("SCENARIO_S3_SUBSET complete count=200", flush=True)
put(kr, "dataset-001.json", b'{"item":999}')
refuse_candidate("S3", kr, k, knowledge_policy, "CATALOG_KEY_MISMATCH")
put(kr, "dataset-001.json", k2map["dataset-001.json"])
assert tree(kr) == k2map
assert scope_rows((datasets,)) == datasets_before
refactor("S3", kr, k, k2, k2map, ("dataset-001.json",),
         {"catalog/dataset-001-v2.json": b'{"schema":2,"record":{"item":1}}'},
         peers=(datasets,))
verify_pin(datasets, dataset_pin, "e6-s3-datasets-pin", dataset_peer)

# S4 short synthetic customer trajectory, not the required long variant.
c, cr = new("scenario-customer")
d, dr = new("scenario-customer-other")
put(dr, "understanding.md", b"independent customer\n")
approved(dr, d, {"understanding.md": b"independent customer\n"}, "other customer")
customer = {
    "understanding.md": b"inquiry\n",
    "opportunities/O-001.json": b'{"stage":"inquiry"}',
    "objectives/G-001.json": b'{"goal":"verify capacity"}',
    "activities/A-001.json": b'{"seller":"open"}',
    "evidence-index.json": b'["E1"]',
    "product-notes.md": b"unchanged product\n",
}
for name, data in customer.items():
    put(cr, name, data)
pins = [(approved(cr, c, customer, "inquiry", '{"evidence":"E1"}'), customer.copy())]
product = asset(cr, "product-notes.md")
for idx, fact in enumerate(("capacity confirmed", "timing clarified", "capacity corrected",
                            "seller responsibility remains", "financing constraint"), 2):
    customer["understanding.md"] = (fact + "\n").encode()
    customer["opportunities/O-001.json"] = json.dumps({"stage": fact}).encode()
    customer["evidence-index.json"] = json.dumps([f"E{i}" for i in range(1, idx+1)]).encode()
    for name in ("understanding.md", "opportunities/O-001.json", "evidence-index.json"):
        put(cr, name, customer[name])
    context = json.dumps({"evidence": f"E{idx}", "prior": pins[-1][0]})
    pins.append((approved(cr, c, customer, fact, context), customer.copy()))
assert asset(cr, "product-notes.md") == product
assert (cr / "activities/A-001.json").read_bytes() == b'{"seller":"open"}'
assert head(c) == 6 and head(d) == 1
for idx, (pin, expected) in enumerate(pins):
    verify_pin(c, pin, f"scenario-customer-history-{idx}", expected)
print("SCENARIO_S4_SHORT_SUBSET complete windows=6", flush=True)
