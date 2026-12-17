"""Observe actual filesystem ordering on real CLI operations in E6.4 CI."""
import json
import os
from pathlib import Path
import pwd
import re
import subprocess

assert os.geteuid() == 0 and Path("/.dockerenv").is_file()
assert os.environ.get("DOT_E3_SSH_FIXTURE") == os.environ.get("DOT_E6_DURABILITY_RECOVERY") == "1"
ACTOR = pwd.getpwnam("dotfixture")
WORK = Path("/client-fs/work")
EVIDENCE = WORK / "e64-order-evidence"
EVIDENCE.mkdir(mode=0o700)
os.chown(EVIDENCE, ACTOR.pw_uid, ACTOR.pw_gid)
ADDRESS = "dotfixture@127.0.0.1:fixture/e64-order.dot"
SYNC = re.compile(r'(?:fsync|fdatasync)\(\d+<([^>]+)>\)\s+= 0$')
RENAME = re.compile(r'renameat2?\(\d+<([^>]+)>, "([^"]+)", \d+<([^>]+)>, "([^"]+)"(?:, [^)]+)?\)\s+= 0$')
WRITE = re.compile(r'write\(\d+<([^>]+)>, (.+), (\d+)\)\s+= (\d+)$')
UNLINK = re.compile(r'unlinkat\(\d+<([^>]+)>, "([^"]+)", [^)]+\)\s+= 0$')
PHASE = re.compile(r'\\"phase\\":\\"([A-Z_]+)\\"')
START = re.compile(r'^(\d+)\s+\d+\.\d+\s+(.*)$')
RESUME = re.compile(r'^<\.\.\. ([a-z0-9_]+) resumed>(.*)$')


def trace(tag, cwd, *args):
    dest = EVIDENCE / tag
    command = ["/usr/sbin/runuser", "-u", ACTOR.pw_name, "--", "/usr/bin/strace", "-f", "-ttt", "-yy",
               "-s", "8192", "-e", "trace=fsync,fdatasync,renameat,renameat2,unlinkat,write", "-o", str(dest),
               "/opt/dot/bin/dot", *args, "--format", "json"]
    result = subprocess.run(command, cwd=cwd, capture_output=True, timeout=60)
    assert result.returncode == 0 and not result.stderr, (tag, result.returncode, result.stdout, result.stderr)
    reply = json.loads(result.stdout)
    want = "ACCEPTED" if args[0] == "commit" else "OK"
    assert reply["schema"] == "dot-cli/1" and reply["command"] == args[0] and reply["status"] == want, reply
    if args[0] == "commit":
        assert reply["authority_outcome"] == "ACCEPTED" and reply["local_state"] == "READY", reply
    pending = {}
    events = []
    for line in dest.read_text().splitlines():
        parsed = START.match(line)
        if not parsed:
            continue
        pid, detail = parsed.groups()
        resumed = RESUME.match(detail)
        if resumed and pid in pending:
            detail = pending.pop(pid) + resumed[2]
        if detail.endswith("<unfinished ...>"):
            pending[pid] = detail.removesuffix("<unfinished ...>").rstrip()
            continue
        if found := SYNC.fullmatch(detail):
            events.append(("sync", Path(found[1]), None))
        if found := WRITE.fullmatch(detail):
            target, payload, size, written = found.groups()
            if size == written and target.startswith("pipe:[") and r'\"operation\":\"commit\"' in payload:
                # Full accepting CONTROL written to the SSH stdin pipe, not
                # a mere process launch, HELLO, or final stdout envelope.
                events.append(("commit-send", target, payload))
            elif size == written and Path(target).name.startswith("state-tmp-"):
                if phase := PHASE.search(payload):
                    events.append(("state-bytes", Path(target), phase[1]))
        if erased := UNLINK.fullmatch(detail):
            events.append(("remove", Path(erased[1]) / erased[2], None))
        if found := RENAME.fullmatch(detail):
            old_dir, old_name, new_dir, new_name = found.groups()
            events.append(("rename", Path(old_dir) / old_name, Path(new_dir) / new_name))
    assert events, f"{tag}: no real durability syscalls observed; see {dest.name}"
    return reply, events


def index(events, predicate, low=-1, high=None):
    indices = [i for i, e in enumerate(events) if i > low and (high is None or i < high) and predicate(e)]
    assert indices, (f"missing required syscall window [{low}, {high}]", events[-20:])
    return indices[0]


def sync(path):
    return lambda e: e[:2] == ("sync", path)


def renamed_to(path):
    return lambda e: e[0] == "rename" and e[2] == path


def ordered_selection(events, slot):
    selected = [i for i, e in enumerate(events) if renamed_to(slot / "state")(e)]
    assert selected, ("no selected-record replacement", slot)
    for j, i in enumerate(selected):
        previous = selected[j - 1] if j else -1
        following = selected[j + 1] if j + 1 < len(selected) else len(events)
        index(events, sync(events[i][1]), low=previous, high=i)
        index(events, sync(slot), low=i, high=following)
    return selected


def phase_selections(events, slot):
    return [(i, events[index(events, lambda e: e[:2] == ("state-bytes", events[i][1]), high=i)][2])
            for i in ordered_selection(events, slot)]


def strict_barrier(events, slot, published, dependent):
    index(events, sync(slot), low=published, high=dependent)
    # A late sync is not evidence for an earlier dependency. Independently
    # reject both omitted and reordered barriers for this exact window.
    for reversed_order in (False, True):
        relocated = [("omitted", None, None) if published < i < dependent and sync(slot)(e)
                     else e for i, e in enumerate(events)]
        if reversed_order:
            relocated.insert(dependent + 1, ("sync", slot, None))
        try:
            index(relocated, sync(slot), low=published, high=dependent)
        except AssertionError:
            pass
        else:
            raise AssertionError("omitted or reversed dependency barrier accepted")


def init_order(events, target, command):
    published = index(events, renamed_to(target / ".dot" if command == "init" else target))
    src = events[published][1]
    dot = src if command == "init" else src / ".dot"
    index(events, sync(dot / "publish-seal"), high=published)
    index(events, sync(dot / "registry.sqlite"), high=published)
    index(events, sync(dot), high=published)
    ready = index(events, renamed_to(target / ".dot/ready"), low=published)
    index(events, sync(target if command == "init" else target.parent), low=published, high=ready)
    index(events, sync(events[ready][1]), low=published, high=ready)
    index(events, sync(target / ".dot"), low=ready)
    # Removing the post-rename parent flush must fail the independent
    # prerequisite even though no kernel cache is actually powered off.
    missing_parent = [("omitted", None, None) if e == ("sync", target if command == "init" else target.parent, None)
                      and published < i < ready else e for i, e in enumerate(events)]
    try:
        index(missing_parent, sync(target if command == "init" else target.parent), low=published, high=ready)
    except AssertionError:
        pass
    else:
        raise AssertionError("omitted publication directory barrier was accepted")


def write(path, raw):
    path.write_bytes(raw)
    os.chown(path, ACTOR.pw_uid, ACTOR.pw_gid)
    with path.open("rb") as f:
        os.fsync(f.fileno())


writer = WORK / "e64-order-writer"
writer.mkdir(mode=0o700)
os.chown(writer, ACTOR.pw_uid, ACTOR.pw_gid)
preserve = writer / "ordinary.txt"
write(preserve, b"pre-existing\n")
_, events = trace("init", writer, "init", ADDRESS)
init_order(events, writer, "init")
assert preserve.read_bytes() == b"pre-existing\n"
strand = writer / "customer"
strand.mkdir(mode=0o700)
os.chown(strand, ACTOR.pw_uid, ACTOR.pw_gid)
# This live entry belongs to the caller; make it durable before Add.
fd = os.open(writer, os.O_RDONLY | os.O_DIRECTORY)
try:
    os.fsync(fd)
finally:
    os.close(fd)
old = b"order initial\n"
new = b"order second\n"
write(strand / "facts.md", old)
reply, events = trace("add", writer, "add", "customer")
slot = writer / ".dot/workspaces" / reply["data"]["workspace_uuid"]
ready = ordered_selection(events, slot)[-1]
index(events, sync(writer / ".dot/registry.sqlite-wal"), high=ready)
index(events, sync(writer / ".dot/registry.sqlite-wal"), low=ready)
frozen, events = trace("freeze", writer, "freeze", "customer")
first = ordered_selection(events, slot)[0]
index(events, lambda e: e[0] == "sync" and e[1].parent.parent == slot / "packages" and e[1].name == "manifest", high=first)
index(events, sync(slot / "packages"), high=first)
accepted, events = trace("commit", writer, "commit", "customer", "-m", "e64 first assets")
assert accepted["authority_outcome"] == "ACCEPTED", (frozen, accepted)
transitions = phase_selections(events, slot)
pending = slot / "pending"
request = accepted["request"]["request_id"]
pending_request = pending / request
publication = next(i for i, phase in transitions if phase == "PENDING")
send = index(events, lambda e: e[0] == "commit-send" and request in e[2])
assert publication < send, (publication, send)
strict_barrier(events, slot, publication, send)
for name in ("manifest", "descriptor", "metadata"):
    index(events, sync(pending_request / name), high=publication)
index(events, sync(pending_request), high=publication)
index(events, sync(pending), high=publication)

terminal = next(i for i, phase in transitions if phase == "TERMINAL_FINALIZING" and i > send)
generation = index(events, lambda e: e[0] == "sync" and "/generations/" in str(e[1])
                   and e[1].name == "facts.md", low=terminal)
strict_barrier(events, slot, terminal, generation)
selected_new = next(i for i, phase in transitions if phase == "READY" and i > generation)
index(events, sync(slot / "generations"), low=generation, high=selected_new)
protected = (slot / "pending", slot / "packages", slot / "generations")
cleanup = index(events, lambda e: e[0] == "remove" and any(d in e[1].parents for d in protected), low=send)
assert selected_new < cleanup, (selected_new, cleanup)
strict_barrier(events, slot, selected_new, cleanup)
index(events, sync(slot / "pending"), low=cleanup)
assert not pending_request.exists()
reader = WORK / "e64-order-reader"
_, events = trace("clone", WORK, "clone", ADDRESS, str(reader))
init_order(events, reader, "clone")
assert (reader / "customer/facts.md").read_bytes() == old
write(strand / "facts.md", new)
trace("commit-next", writer, "commit", "customer", "-m", "e64 second assets")
_, events = trace("update", reader, "update", "customer")
live = reader / "customer"
[reader_slot] = list((reader / ".dot/workspaces").iterdir())
selected = ordered_selection(events, reader_slot)
action = index(events, renamed_to(live / "facts.md"))
assert any(i < action for i in selected) and any(i > action for i in selected), (selected, action)
strict_barrier(events, reader_slot, max(i for i in selected if i < action), action)
next_cursor = next(i for i in selected if i > action)
source = events[action][1]
index(events, sync(source), high=action)
index(events, sync(source.parent), low=action, high=next_cursor)
index(events, sync(live), low=action, high=next_cursor)
assert (live / "facts.md").read_bytes() == new
print("E6_W04_PRODUCTION_ORDER init=true add_wal=true freeze=true commit_pending_and_ready=true clone=true update_cursor=true real_strace=true omission_rejected=true send_after_pending=true cleanup_after_ready=true reversed_barriers_rejected=true")
