"""W01/L09: real OpenSSH/PG Update at projected 100,000 and 100,001.

Run only in the disposable E6 resources fixture after Repository-local setup.
The local bulk population is empty untracked directories, not seeded Authority
history. All authoritative history and all updates go through the real CLI.
"""
import hashlib
import json
import os
from pathlib import Path
import pwd
import stat
import subprocess
import sys


assert os.environ.get("DOT_E3_SSH_FIXTURE") == os.environ.get("DOT_E6_RESOURCE_BOUNDARIES") == "1"
assert os.geteuid() == 0 and Path("/.dockerenv").is_file()
mount = Path("/client-fs")
assert mount.is_dir() and not mount.is_symlink()
assert subprocess.check_output(
    ["findmnt", "-T", str(mount), "-no", "FSTYPE"], text=True, timeout=15,
).strip() == "ext4"
mount_device = mount.stat().st_dev
space = os.statvfs(mount)
assert space.f_favail >= 110_000 and space.f_bavail * space.f_frsize >= 1024**3, space
limit = 100_000
directories = limit - 4
actor = pwd.getpwnam("dotfixture")
work = mount / "work"
assert work.is_dir() and not work.is_symlink() and work.stat().st_dev == mount_device
writer = work / "e6-project-writer"
editor = work / "e6-project-editor"
assert not writer.exists() and not editor.exists()
name = "e6-projected-update"
locator = "dotfixture@127.0.0.1:fixture/local-init-fixture.dot"


def cli(*args, cwd, command, status="OK", rc=0):
    p = subprocess.run(
        ["runuser", "-u", actor.pw_name, "--", "/opt/dot/bin/dot", *args, "--format", "json"],
        cwd=cwd, capture_output=True, timeout=220,
    )
    assert p.returncode == rc and not p.stderr, (args, p.returncode, p.stdout, p.stderr)
    assert p.stdout.endswith(b"\n") and p.stdout.count(b"\n") == 1
    result = json.loads(p.stdout)
    assert (result["schema"], result["command"], result["status"]) == ("dot-cli/1", command, status), result
    return result


def q(query):
    return subprocess.check_output(
        ["psql", "-X", "-U", "postgres", "-d", "postgres", "-At", "-v", "ON_ERROR_STOP=1", "-c", query],
        timeout=30,
    )


def write_fixture(path, data):
    path.write_bytes(data)
    os.chown(path, actor.pw_uid, actor.pw_gid)


cli("clone", locator, str(writer), cwd=work, command="clone")
source = writer / name
source.mkdir(mode=0o700)
os.chown(source, actor.pw_uid, actor.pw_gid)
add = cli("add", name, cwd=writer, command="add")
scope = add["scope"]
repo, strand = scope["repository_id"], scope["strand_id"]
where = f"repository_id='{repo}' AND strand_id='{strand}'"


def authority_rows():
    # Exact selected Strand history, contents and terminal state rather than
    # only HEAD/counters; include the Repository ACL and its definition.
    return tuple(q(f"SELECT to_jsonb(t)::text FROM dot.{table} t WHERE {predicate}"
                   ' ORDER BY to_jsonb(t)::text COLLATE "C"')
                 for table, predicate in (
                     *((table, where) for table in ("strands", "revisions", "assets", "asset_versions",
                                                     "contents", "request_results")),
                     ("strand_creation_receipt", f"repository_id='{repo}' AND proposed_strand_id='{strand}'"),
                     ("repositories", f"repository_id='{repo}'"),
                     ("repository_grants", f"repository_id='{repo}'"),
                 ))


def authority_head(expected_seq, accepted, expected_files):
    head, rev = q(
        f"SELECT s.head_seq||'|'||r.revision_id FROM dot.strands s JOIN dot.revisions r"
        f" ON (s.repository_id,s.strand_id,s.head_seq)=(r.repository_id,r.strand_id,r.seq)"
        f" WHERE s.repository_id='{repo}' AND s.strand_id='{strand}'"
    ).decode().strip().split("|")
    assert head == str(expected_seq) and rev == accepted["revision_id"] and head == accepted["sequence"]
    rows = q(f"""
      WITH latest AS (
        SELECT DISTINCT ON (asset_id) asset_id, kind, digest
        FROM dot.asset_versions WHERE {where} AND seq<={expected_seq} ORDER BY asset_id,seq DESC
      )
      SELECT json_build_array(a.path,encode(c.bytes,'hex'))::text FROM latest l
        JOIN dot.assets a ON a.repository_id='{repo}' AND a.strand_id='{strand}' AND a.asset_id=l.asset_id
        JOIN dot.contents c ON c.repository_id=a.repository_id AND c.strand_id=a.strand_id AND c.digest=l.digest
      WHERE l.kind=1 ORDER BY a.path COLLATE "C"
    """).splitlines()
    assert len(rows) == len(expected_files)
    assert dict(json.loads(line) for line in rows) == {p: b.hex() for p, b in expected_files.items()}
    return {"revision_id": rev, "sequence": head}


def observe(pin):
    out = cli("status", name, cwd=editor, command="status")
    assert out["scope"] == scope and out["local_state"] == "READY", out
    data = out["data"]
    assert data["base_revision_id"] == pin["revision_id"] and data["base_sequence"] == pin["sequence"], out
    assert data["dirty"] is False and data["changes"] == [] and data.get("pending_key") is None, out
    return data


base_files = {".dotignore": b"*.tmp\n", "tracked.md": b"first approved value\n"}
for p, data in base_files.items():
    write_fixture(source / p, data)
base_accepted = cli("commit", name, "-m", "E6 projected Update baseline", cwd=writer,
                    command="commit", status="ACCEPTED")["accepted"]
pin1 = authority_head(1, base_accepted, base_files)
cli("clone", locator, str(editor), cwd=work, command="clone")
live = editor / name
base_status = observe(pin1)
slot = editor / ".dot" / "workspaces" / base_status["workspace_uuid"]
assert slot.is_dir() and not slot.is_symlink()
assert live.is_dir() and not live.is_symlink() and live.stat().st_dev == mount_device

# Populate solely as the ordinary client UID. Each empty directory is
# outside the ignore pattern; the binary sentinel is ignored by both pins.
private = b"\x00\x09\xff\nretained ignored bytes\n"
subprocess.run(
    ["runuser", "-u", actor.pw_name, "--", sys.executable, "-c",
     "import os,pathlib,sys\n"
     "p=pathlib.Path(sys.argv[1])\n"
     "(p/'private.tmp').write_bytes(bytes.fromhex(sys.argv[2]))\n"
     "for i in range(int(sys.argv[3])): os.mkdir(p/f'd{i:05d}',0o700)\n",
     str(live), private.hex(), str(directories)],
    check=True, timeout=180,
)


def inventory(expected_files, expected_entries, removed=False):
    files = {**expected_files, "private.tmp": private}
    entries = sorted(live.iterdir(), key=lambda p: p.name)
    assert len(entries) == expected_entries, (len(entries), expected_entries)
    dirs = {f"d{i:05d}" for i in range(directories - int(removed))}
    dirs_digest, all_digest = hashlib.sha256(), hashlib.sha256()
    for p in entries:
        st = p.lstat()
        identity = json.dumps([p.name, st.st_ino, st.st_dev, st.st_mode, st.st_uid, st.st_gid,
                               st.st_mtime_ns, st.st_ctime_ns]).encode() + b"\n"
        assert st.st_dev == mount_device
        if p.name in dirs:
            assert stat.S_ISDIR(st.st_mode), p
            with os.scandir(p) as it:
                assert next(it, None) is None, p
            dirs.remove(p.name)
            dirs_digest.update(identity)
        else:
            assert stat.S_ISREG(st.st_mode) and st.st_nlink == 1 and p.read_bytes() == files.pop(p.name), p
        all_digest.update(identity)
    assert not dirs and not files
    return dirs_digest.hexdigest(), all_digest.hexdigest()


def selected(pin):
    raw = (slot / "state").read_bytes()
    assert int.from_bytes(raw[:8], "big") == len(raw) - 40 and hashlib.sha256(raw[40:]).digest() == raw[8:40]
    s = json.loads(raw[40:])
    b = s["base"]
    assert (s["repository"], s["strand"], s["phase"]) == (repo, strand, "READY"), s
    assert (b["revision"], b["sequence"]) == (pin["revision_id"], pin["sequence"]), s
    assert s.get("pending") is None and s.get("transition") is None and s.get("cleanup") is None, s
    return s


def protected_objects():
    # Compare all selected workspace files and their complete bytes.
    # The state record is separately decoded so KnownHead may legitimately
    # advance on verified remote history even when publication is refused.
    snapshot = {}
    for p in slot.rglob("*"):
        if p == slot / "state":
            continue
        mode = p.lstat().st_mode
        assert stat.S_ISDIR(mode) or stat.S_ISREG(mode), p
        snapshot[str(p.relative_to(slot))] = None if stat.S_ISDIR(mode) else hashlib.sha256(p.read_bytes()).hexdigest()
    return snapshot


dirs_before, _ = inventory(base_files, 99_999)
files2 = {**base_files, "next.md": b"install the exact limit\n"}
write_fixture(source / "next.md", files2["next.md"])
ack2 = cli("commit", name, "-m", "E6 projected exact", cwd=writer,
           command="commit", status="ACCEPTED")["accepted"]
pin2 = authority_head(2, ack2, files2)
authority2 = authority_rows()
exact = cli("update", name, cwd=editor, command="update")
assert exact["scope"] == scope and exact["local_state"] == "READY", exact
assert exact["data"]["revision_id"] == pin2["revision_id"] and exact["data"]["dirty"] is False, exact
exact_dirs, exact_live = inventory(files2, limit)
assert exact_dirs == dirs_before, "retained directory identities changed"
state2 = selected(pin2)
assert state2["known_head"] == pin2
objects2 = protected_objects()
assert authority_rows() == authority2

# An unchanged-current scan of the exact tree is legal. The next candidate
# changes a previously tracked asset as well as adding a path, so a partial
# publication would be visible even without the overflow path.
assert observe(pin2)["manifest_digest"] == exact["data"]["manifest_digest"]
files3 = {**files2, "tracked.md": b"changed but must not publish on refusal\n",
          "overflow.md": b"one entry beyond the projected limit\n"}
for p in ("tracked.md", "overflow.md"):
    write_fixture(source / p, files3[p])
ack3 = cli("commit", name, "-m", "E6 projected plus one", cwd=writer,
           command="commit", status="ACCEPTED")["accepted"]
pin3 = authority_head(3, ack3, files3)
authority3 = authority_rows()
refused = cli("update", name, cwd=editor, command="update", status="LIMIT_EXCEEDED", rc=8)
assert refused.get("data") is None and refused.get("local_state") is None, refused
assert set(files3) - set(files2) == {"overflow.md"} and not set(files2) - set(files3)
assert len(files3) + directories + 1 == limit + 1
assert inventory(files2, limit) == (exact_dirs, exact_live), "refusal modified the live tree"
state3 = selected(pin2)
assert state3.pop("known_head") == pin3
assert state2.pop("known_head") == pin2
assert state3 == state2 and protected_objects() == objects2, "refusal changed selected Base or kept partial artifacts"
assert observe(pin2)["manifest_digest"] == exact["data"]["manifest_digest"]
assert authority_rows() == authority3

# Positive control: remove one known-empty, fixture-owned directory only.
# The very same authoritative pin must then publish at exactly the limit.
subprocess.run(["runuser", "-u", actor.pw_name, "--", "rmdir", str(live / f"d{directories-1:05d}")],
               check=True, timeout=15)
remaining_dirs, _ = inventory(files2, limit - 1, removed=True)
retry = cli("update", name, cwd=editor, command="update")
assert retry["scope"] == scope and retry["local_state"] == "READY", retry
assert retry["data"]["revision_id"] == pin3["revision_id"] and retry["data"]["dirty"] is False, retry
assert inventory(files3, limit, removed=True)[0] == remaining_dirs
assert selected(pin3)["known_head"] == pin3 and authority_rows() == authority3
print("E6_W01_L09_PROJECTED_UPDATE complete exact=100000 excess=100001 exact_retry=true "
      "ignored_and_untracked_preserved=true no_partial_publication=true selected_base_unchanged=true exact_authority_rows=true")
