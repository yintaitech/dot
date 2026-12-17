"""R03/L18: independent block and inode ENOSPC at real local finalization.

Only the normal non-root Dot editor writes to a bounded ext4. The real
authority accepts once, loses the ACK, returns that same receipt through
Result, and is never modified by the injected local storage pressure.
"""
from contextlib import contextmanager
import errno
import json
import os
from pathlib import Path
import pwd
import re
import shutil
import stat
import sqlite3
import subprocess
import sys
import time
import uuid


assert Path("/.dockerenv").is_file()
assert os.environ.get("DOT_E3_SSH_FIXTURE") == os.environ.get("DOT_E6_ENOSPC_FIXTURE") == "1"
ACTOR = pwd.getpwnam("dotfixture")
assert ACTOR.pw_uid != 0
DOT = "/opt/dot/bin/dot"
PROFILE = Path("/etc/dot/profiles/fixture.json")
KEYS = Path("/etc/dot/authorized_keys")
FIXTURE = Path("/fixture")
EVIDENCE = Path("/client-fs/fault-evidence")
FS_ROOT = Path("/client-fs/work")
CASES = ("blocks", "inodes")
IMAGE_SIZE = 128 * 1024 * 1024
TABLES = (
    "asset_versions", "assets", "contents", "namespaces", "principals", "repositories",
    "repository_grants", "request_results", "revisions", "strand_creation_receipt", "strands",
)


def mount_identity(case):
    assert case in CASES
    mount = FS_ROOT / ("e6-enospc-" + case)
    assert mount.is_dir() and mount.resolve() == mount
    records = [line.split(" - ", 1) for line in Path("/proc/self/mountinfo").read_text().splitlines()]
    [(record, source)] = [(left.split(), right.split()) for left, right in records if left.split()[4] == str(mount)]
    device = mount.stat().st_dev
    assert record[2] == f"{os.major(device)}:{os.minor(device)}" and record[3] == "/" and os.major(device) == 7, record
    assert source[0] == "ext4" and re.fullmatch(r"/dev/loop[0-9]+", source[1]), source
    assert {"rw", "nodev", "nosuid", "noexec"} <= set(record[5].split(",")), record
    v = os.statvfs(mount)
    assert 0 < v.f_blocks * v.f_frsize <= IMAGE_SIZE and 0 < v.f_files <= 2048, v
    assert device not in {p.stat().st_dev for p in (FS_ROOT, FIXTURE, EVIDENCE, Path("/var/lib/postgresql/data"))}
    return mount, (record[0], device, source[1])


def available(path):
    info = os.statvfs(path)
    return {"blocks": info.f_bavail, "inodes": info.f_favail, "block_size": info.f_frsize}


def fill(case):
    assert os.geteuid() == ACTOR.pw_uid and os.getegid() == ACTOR.pw_gid
    mount, _ = mount_identity(case)
    filler = mount / "filler"
    st = filler.lstat()
    assert stat.S_ISDIR(st.st_mode) and stat.S_IMODE(st.st_mode) == 0o700, st
    assert (st.st_uid, st.st_gid, st.st_dev) == (ACTOR.pw_uid, ACTOR.pw_gid, mount.stat().st_dev), st
    assert not any(filler.iterdir()), filler
    # Every write stays inside this freshly-created mount and directory.
    # Posix fallocate consumes real blocks, with a hard logical size cap.
    if case == "blocks":
        path = filler / "blocks"
        with path.open("xb", buffering=0) as f:
            off = 0
            state = available(filler)
            unit = state["block_size"]
            chunk = min(256, max(1, state["blocks"]))
            for _ in range(1024):
                # Prove a final failed allocation; a preflight count alone
                # is not evidence of a real exhausted filesystem.
                blocks = max(1, min(chunk, available(filler)["blocks"]))
                assert off + blocks * unit <= IMAGE_SIZE + unit
                try:
                    os.posix_fallocate(f.fileno(), off, blocks * unit)
                except OSError as exc:
                    if exc.errno != errno.ENOSPC:
                        raise
                    if blocks == 1:
                        break
                    chunk = max(1, blocks // 2)
                else:
                    off += blocks * unit
            else:
                raise AssertionError("bounded allocation did not reach ENOSPC")
            os.fsync(f.fileno())
            state = available(filler)
            assert state["blocks"] == 0 and state["inodes"] > 0, state
            # Sparse writes or unwritten logical length alone cannot count.
            assert os.fstat(f.fileno()).st_blocks * 512 >= off > 0
    elif case == "inodes":
        for i in range(os.statvfs(filler).f_files + 1):
            try:
                (filler / f"i-{i}").touch(exist_ok=False)
            except OSError as exc:
                if exc.errno != errno.ENOSPC:
                    raise
                break
        else:
            raise AssertionError("bounded inode creation did not reach ENOSPC")
        state = available(filler)
        assert state["inodes"] == 0 and state["blocks"] > 0, state
    else:
        raise AssertionError(case)
    print(json.dumps(dict(state, errno=errno.ENOSPC, writer_uid=os.geteuid())))


def sql(query):
    return subprocess.check_output(
        ["psql", "-X", "-U", "postgres", "-d", "postgres", "-At", "-v", "ON_ERROR_STOP=1", "-c", query],
        text=True, timeout=30,
    ).strip()


def authority_rows(repository):
    repository = str(uuid.UUID(repository))
    tables = sql("SELECT tablename FROM pg_tables WHERE schemaname='dot' ORDER BY tablename COLLATE \"C\"")
    assert tuple(tables.splitlines()) == TABLES, tables
    # Full row bytes for the dedicated Repository (all Strands and receipts),
    # plus the shared identity tables. Do not pull the unrelated 512 MiB
    # history fixture into the client being tested for ENOSPC.
    rows = {}
    for table in TABLES:
        where = "" if table in {"namespaces", "principals"} else f"WHERE repository_id='{repository}'"
        rows[table] = sql(f'SELECT to_jsonb(t)::text FROM dot.{table} t {where} ORDER BY to_jsonb(t)::text COLLATE "C"')
    return rows


def cli(cwd, *args, code=0):
    proc = subprocess.run(["/usr/sbin/runuser", "-u", ACTOR.pw_name, "--", DOT, *args, "--format", "json"],
                          cwd=cwd, capture_output=True, timeout=30)
    return envelope(proc, args[0], code)


def envelope(proc, cmd, code):
    assert proc.returncode == code and not proc.stderr, (cmd, proc.returncode, proc.stdout, proc.stderr)
    assert proc.stdout.endswith(b"\n") and proc.stdout.count(b"\n") == 1, proc.stdout
    data = json.loads(proc.stdout)
    assert data["schema"] == "dot-cli/1" and data["command"] == cmd, data
    return data


@contextmanager
def fixture_keys(prefix, owner):
    original_profile = PROFILE.read_bytes()
    original_keys = KEYS.read_bytes()
    assert json.loads(original_profile)["principal_id"] == owner
    local_keys = {}
    try:
        for phase in ("seed", "result"):
            mode = f"{prefix}-{phase}"
            key = FIXTURE / f"{mode}.key"
            local = Path("/client-fs") / f"{mode}.key"
            subprocess.run(["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", str(key)],
                           check=True, timeout=15)
            subprocess.run(["install", "-m", "0600", "-o", str(ACTOR.pw_uid), "-g", str(ACTOR.pw_gid),
                            str(key), str(local)], check=True)
            local_keys[phase] = local
            pub = key.with_suffix(".key.pub").read_bytes().strip()
            with KEYS.open("ab") as keys:
                keys.write(f'restrict,command="/opt/dot/bin/faultproxy {mode} {owner}" '.encode() + pub + b"\n")

        def select(phase):
            profile = json.loads(original_profile)
            profile["identity_file"] = str(local_keys[phase])
            PROFILE.write_text(json.dumps(profile))
            return EVIDENCE / f"{prefix}-{phase}"

        yield select
    finally:
        PROFILE.write_bytes(original_profile)
        KEYS.write_bytes(original_keys)
        for key in local_keys.values():
            key.unlink()


def protected_snapshot(slot, ignored=()):
    items = {}
    for path in (slot, *sorted(slot.rglob("*"))):
        rel = path.relative_to(slot)
        if rel in ignored:
            continue
        assert not path.is_symlink() and (path.is_dir() or path.is_file()), path
        st = path.lstat()
        items[rel] = (st.st_dev, st.st_ino, st.st_mode, path.read_bytes() if path.is_file() else None)
    return items


def local_row(project, workspace_id):
    db = project / ".dot/registry.sqlite"
    with sqlite3.connect(f"file:{db}?mode=ro", uri=True) as con:
        [row] = con.execute("SELECT * FROM workspace WHERE workspace_id=?", (workspace_id,)).fetchall()
        return row


def match_failed_syscall(trace, slot):
    # Match only Dot's selected-record temp relative to the protected slot.
    # -yy supplies actual cwd/dirfd/descriptor paths; require a traced OS
    # ENOSPC on open, write or fsync at that exact path, not filler failure.
    s = re.escape(str(slot))
    temp = r"state-tmp-[a-f0-9]{32}"
    at = rf'openat\(\d+<{s}>, "{temp}", '
    fd = rf'(?:write|fsync)\(\d+<{s}/{temp}>'
    # Separate per-thread traces avoid an unfinished/resumed split across
    # the exact failing syscall while SSH and the Go runtime are active.
    logs = sorted(trace.parent.glob(trace.name + ".[0-9]*"))
    assert logs, trace
    found = [line for log in logs for line in log.read_text().splitlines()
             if re.search(rf"(?:{at}|{fd})", line) and " = -1 ENOSPC (" in line]
    assert len(found) == 1, found
    [name] = re.findall(temp, found[0])
    if "openat(" in found[0]:
        return name, "openat"
    if "write(" in found[0]:
        return name, "write"
    return name, "fsync"


def wait_marker(mark, child):
    deadline = time.monotonic() + 12
    while not mark.is_file() and child.poll() is None and time.monotonic() < deadline:
        time.sleep(0.025)
    assert mark.is_file() and child.poll() is None, (mark, child.poll())
    return json.loads(mark.read_bytes())


def test_case(case):
    prefix = "e6-enospc-" + case
    mount, ident = mount_identity(case)
    capacity = available(mount)
    assert capacity["blocks"] > 0 and capacity["inodes"] > 50
    # Provision just the dedicated directory after verifying the mounted
    # device, using the actor identity inside this disposable container.
    filler = mount / "filler"
    filler.mkdir(mode=0o700)
    os.chown(filler, ACTOR.pw_uid, ACTOR.pw_gid, follow_symlinks=False)
    assert filler.lstat().st_dev == ident[1] and mount_identity(case)[1] == ident
    parent = mount / "workspace"
    parent.mkdir(mode=0o700)
    os.chown(parent, ACTOR.pw_uid, ACTOR.pw_gid)
    project = parent / "checkout"
    repository = sql(f"SELECT repository_id FROM dot.repositories WHERE name='{prefix}'")
    repository = str(uuid.UUID(repository))
    assert sql(f"SELECT count(*) FROM dot.strands WHERE repository_id='{repository}'") == "0"
    locator = f"dotfixture@127.0.0.1:fixture/{prefix}.dot"
    try:
        clone = cli(parent, "clone", locator, str(project))
    except AssertionError as exc:
        raise AssertionError(f"{case} empty-clone pre-fault capacity={capacity}, current={available(mount)}") from exc
    assert clone["status"] == "OK" and clone["data"]["repository_id"] == repository, clone
    assert clone["data"]["member_count"] == clone["data"]["batch_sessions"] == 0, clone
    print(f"E6_ENOSPC_PREFLIGHT case={case} empty_clone=true mount_id={ident[0]} capacity={available(mount)}", flush=True)
    live = project / prefix
    live.mkdir(mode=0o700)
    os.chown(live, ACTOR.pw_uid, ACTOR.pw_gid)
    added = cli(project, "add", prefix)
    assert added["status"] == "OK" and added["local_state"] == "READY", added
    workspace_id = added["data"]["workspace_uuid"]
    slot = project / ".dot/workspaces" / workspace_id
    assert slot.stat().st_dev == live.stat().st_dev == ident[1]
    draft = live / "facts.md"
    accepted_bytes = f"accepted {case} bytes\n".encode()
    later_bytes = f"later {case} editor bytes\n".encode()
    draft.write_bytes(accepted_bytes)
    os.chown(draft, ACTOR.pw_uid, ACTOR.pw_gid)
    owner = added["data"]["principal_id"]
    original = added["data"]["authority_binding"]
    scope = added["scope"]
    assert scope["repository_id"] == repository, added
    with fixture_keys(prefix, owner) as activate:
        seed_marker = activate("seed")
        first = cli(live, "commit", "-m", f"{case} original", code=5)
        assert first["status"] == first["authority_outcome"] == "UNKNOWN" and first["local_state"] == "PENDING", first
        seed = json.loads(seed_marker.read_bytes())
        key = first["request"]
        assert key == dict(scope, principal_id=owner, request_id=seed["request_id"]), (key, seed)
        assert seed["status"] == seed["reason"] == "ACCEPTED" and seed["authority_binding"] == original
        assert seed["base_revision_id"] == added["data"]["revision_id"] and seed["base_sequence"] == "0"
        assert seed["input_digest"] == first["original_input_digest"] and seed["sequence"] == "1"
        assert first["authority_binding"] == original and first.get("accepted") is None and first.get("terminal") is None
        # Locally edited bytes must survive finalization; protected candidate
        # remains the earlier approved bytes throughout resource failure.
        draft.write_bytes(later_bytes)
        key_id = key["request_id"]
        package = slot / "packages" / key_id
        pending = slot / "pending" / key_id
        assert (package / "candidate/facts.md").read_bytes() == accepted_bytes
        assert json.loads((pending / "manifest").read_bytes())["input_digest"] == seed["input_digest"]
        snap = protected_snapshot(slot)
        row = local_row(project, workspace_id)
        before = authority_rows(repository)
        repository, strand, request, principal = (str(uuid.UUID(key[k])) for k in (
            "repository_id", "strand_id", "request_id", "principal_id",
        ))
        independent_receipt = json.loads(sql(f"""
            SELECT json_build_object(
                'transaction_id', v.transaction_id, 'revision_id', v.revision_id,
                'base_revision_id', b.revision_id, 'sequence', v.seq::text,
                'base_sequence', b.seq::text, 'input_digest', encode(r.input_digest,'hex'))
            FROM dot.request_results r
            JOIN dot.revisions v ON (v.repository_id,v.strand_id,v.seq)=(r.repository_id,r.strand_id,r.accepted_seq)
            JOIN dot.revisions b ON (b.repository_id,b.strand_id,b.seq)=(r.repository_id,r.strand_id,r.base_seq)
            WHERE r.repository_id='{repository}' AND r.strand_id='{strand}' AND r.request_id='{request}'
              AND r.owner_principal_id='{principal}' AND r.outcome=1 AND r.reason='ACCEPTED'
        """))
        assert independent_receipt and all(seed[k] == v for k, v in independent_receipt.items())
        result_marker = activate("result")
        release = result_marker.with_name(result_marker.name + "-release")
        trace = EVIDENCE / (prefix + ".trace")
        command = ["/usr/sbin/runuser", "-u", ACTOR.pw_name, "--", "/usr/bin/strace",
                   "-ff", "-yy", "-s", "160", "-e", "trace=openat,write,fsync",
                   "-o", str(trace), DOT, "result", "--pending", "--format", "json"]
        assert not list(trace.parent.glob(trace.name + ".*")) and not release.exists()
        with subprocess.Popen(command, cwd=live, stdout=subprocess.PIPE, stderr=subprocess.PIPE) as child:
            try:
                got = wait_marker(result_marker, child)
                assert got == dict(seed, operation="result"), (seed, got)
                fill_result = json.loads(subprocess.check_output(
                    ["/usr/sbin/runuser", "-u", ACTOR.pw_name, "--", sys.executable, __file__, "fill", case], timeout=8,
                ))
                assert fill_result["writer_uid"] == ACTOR.pw_uid and fill_result["errno"] == errno.ENOSPC, fill_result
                depleted = available(mount)
                assert depleted[case] == 0 and depleted["inodes" if case == "blocks" else "blocks"] > 0, depleted
                release.touch(exist_ok=False)
                stdout, stderr = child.communicate(timeout=30)
                failed = envelope(subprocess.CompletedProcess(command, child.returncode, stdout, stderr), "result", 7)
                assert failed["status"] == "LOCAL_RECOVERY_REQUIRED" and failed["local_state"] == "FINALIZATION_REQUIRED", failed
                assert failed["request"] == key and failed["authority_outcome"] == "ACCEPTED", failed
                exact = {k: got[k] for k in (
                    "transaction_id", "revision_id", "base_revision_id", "sequence", "base_sequence", "input_digest",
                )}
                assert failed["accepted"] == exact == independent_receipt and failed.get("terminal") is None, failed
                temp, syscall = match_failed_syscall(trace, slot)
                after = available(mount)
                assert after[case] == 0 and after["inodes" if case == "blocks" else "blocks"] > 0, after
                print(f"E6_ENOSPC_SYSCALL case={case} syscall={syscall} errno=ENOSPC uid={ACTOR.pw_uid}"
                      f" mount_id={ident[0]} device={ident[2]} free_blocks={after['blocks']} free_inodes={after['inodes']}")
                # A failed write can leave at most its observed unselected
                # state temp. Never remove it from the fixture: prove the
                # product recovers the original selection itself.
                assert Path(temp) not in snap
                assert protected_snapshot(slot, (Path(temp),)) == snap
                assert draft.read_bytes() == later_bytes
                assert authority_rows(repository) == before
            finally:
                release.touch(exist_ok=True)
                if child.poll() is None:
                    # Give the bounded fixture release a chance to finish.
                    try:
                        child.communicate(timeout=5)
                    except subprocess.TimeoutExpired:
                        child.kill()
                filler = mount / "filler"
                if filler.is_dir():
                    shutil.rmtree(filler)
    assert mount_identity(case)[1] == ident
    restored = available(mount)
    assert restored["blocks"] > 0 and restored["inodes"] > 0
    assert local_row(project, workspace_id) == row
    blocked = cli(live, "commit", "-m", "must not allocate another key", code=7)
    assert blocked["local_state"] == "PENDING" and blocked.get("request") is None, blocked
    assert protected_snapshot(slot, (Path(temp),)) == snap
    recovered = cli(live, "result", "--pending")
    assert recovered["status"] == recovered["authority_outcome"] == "ACCEPTED", recovered
    assert recovered["local_state"] == "READY" and recovered["request"] == key and recovered["accepted"] == exact
    status = cli(live, "status")
    assert status["status"] == "OK" and status["local_state"] == "READY" and status["data"]["dirty"], status
    assert status["data"]["base_revision_id"] == seed["revision_id"] and status["data"]["base_sequence"] == "1"
    assert status["data"].get("pending_key") is None and draft.read_bytes() == later_bytes
    assert not pending.exists() and authority_rows(repository) == before
    print(f"E6_ENOSPC_{case.upper()} complete real_ext4=true no_false_ready=true original_key=true exact_rows=true local_bytes_preserved=true")


if len(sys.argv) == 3 and sys.argv[1] == "fill":
    fill(sys.argv[2])
elif len(sys.argv) == 1:
    assert os.geteuid() == 0
    assert len({mount_identity(case)[1][1] for case in CASES}) == 2
    assert Path("/usr/bin/strace").is_file()
    assert Path("/opt/dot/bin/faultproxy").is_file()
    for case in CASES:
        test_case(case)
else:
    raise SystemExit(2)
