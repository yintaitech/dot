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


def grant(repo, strand, principal, role):
    call("fixture", "admin", "grant", "--repository", repo, "--strand", strand,
         "--principal", principal, "--role", role)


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


def checkout(profile, repo, strand, name, revision=None):
    root = WORK / name
    args = ["checkout", *scope(repo, strand), "--workspace", str(root)]
    if revision:
        args += ["--revision", revision]
    call(profile, *args)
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
call("fixture", "strand", "create", "--repository", repo, "--name", "permission-matrix")
strand = sql(f"SELECT strand_id FROM dot.strands WHERE repository_id='{repo}' AND name='permission-matrix'")
assert strand
grant(HIST_REPO, HIST_STRAND, A, "read")
grant(repo, strand, A, "read")
grant(repo, strand, B, "write")
binding = json.loads(Path("/fixture/freeze.json").read_text())["data"]["authority_binding"]

# P01: read-only key, old bytes from a subsequently deleted identity, exact head.
r2 = "00000000-0000-4000-8000-000000000014"
old = checkout(A_PROFILE, HIST_REPO, HIST_STRAND, "permission-p01-r2", r2)
current = checkout(A_PROFILE, HIST_REPO, HIST_STRAND, "permission-p01-head")
assert (old / "facts.md").read_bytes() == b"bye\n"
assert (current / "facts.md").read_bytes() == b"updated\n"
assert call(A_PROFILE, "show", *scope(HIST_REPO, HIST_STRAND), "--revision", r2,
            "--path", "facts.md", "--output", "-", raw=True) == b"bye\n"
marker("P01")

# P02: Read cannot acquire a durable commit or detached recovery outcome.
readroot = checkout(A_PROFILE, repo, strand, "permission-read")
put(readroot, b"denied read\n")
before = rows(repo, strand)
no_terminal(call(None, "commit", "-m", "read denied", cwd=readroot, fail=True))
readkey = str(uuid.uuid4())
for op in ("result", "resolve"):
    no_terminal(recover(A_PROFILE, op, repo, strand, A, readkey, fail=True))
assert rows(repo, strand) == before == "0" and head(repo, strand) == "0"
marker("P02")

# P03: Write can commit and recover only own request. Result does not write.
grant(repo, strand, A, "write")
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
marker("P03")

# P04/P08: same UUID with distinct owners; B cannot inspect or resolve A.
before = rows(repo, strand)
for op in ("result", "resolve"):
    for k in (akey, shared):
        no_terminal(recover(B_PROFILE, op, repo, strand, A, k, fail=True))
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

put(root, b"three\n")
three = commit(root, "permission R3")
assert three["accepted"]["sequence"] == "3"
grant(repo, strand, A, "read")
before = rows(repo, strand)
# P09: effective downgrade before a fresh accepting request or recovery.
put(root, b"denied after downgrade\n")
no_terminal(call(None, "commit", "-m", "downgraded", cwd=root, fail=True))
for op, key in (("result", akey), ("resolve", str(uuid.uuid4()))):
    no_terminal(recover(A_PROFILE, op, repo, strand, A, key, fail=True))
assert call(A_PROFILE, "show", *scope(repo, strand), "--revision",
            two["accepted"]["revision_id"], "--path", "permission.txt",
            "--output", "-", raw=True) == b"two\n"
assert rows(repo, strand) == before and head(repo, strand) == "3"
marker("P09")

# P05: scoped Admin can recover exact R2 after R3 and writer downgrade.
# B has only strand Admin here, not repository Admin.
grant(repo, strand, B, "admin")
for op in ("result", "resolve"):
    assert recover(B_PROFILE, op, repo, strand, A, akey)["accepted"] == two["accepted"]
assert rows(repo, strand) == before and head(repo, strand) == "3"
marker("P05")

# P10: the same Admin cannot cross to sibling or unrelated repository.
sibling = sql(f"SELECT strand_id FROM dot.strands WHERE repository_id='{repo}' AND name='sibling'")
assert sibling
for target_repo, target_strand in ((repo, sibling), (HIST_REPO, HIST_STRAND)):
    for op in ("result", "resolve"):
        no_terminal(recover(B_PROFILE, op, target_repo, target_strand, A, akey, fail=True))
    denied = call(B_PROFILE, "show", *scope(target_repo, target_strand), "--asset",
                  "00000000-0000-4000-8000-000000000008", fail=True)
    assert denied.get("data") is None and denied.get("item_count") is None, denied
    denied = call(B_PROFILE, "admin", "list", *scope(target_repo, target_strand), fail=True)
    assert denied.get("data") is None, denied
call(B_PROFILE, "strand", "create", "--repository", repo, "--name", "permission-forbidden", fail=True)
assert sql(f"SELECT count(*) FROM dot.strands WHERE repository_id='{repo}' AND name='permission-forbidden'") == "0"
assert rows(repo, strand) == before and head(repo, strand) == "3"
marker("P10")
