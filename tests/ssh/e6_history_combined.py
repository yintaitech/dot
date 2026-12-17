#!/usr/bin/env python3
"""E6.1 combined history, disposable PG/SSH fixture only.

The Python encoder sets up a canonical prefix and independent expected rows;
the real Authority test advances the head and checks revoke/corruption.
Then the real CLI reads the same verified final prefix. Setup is not real
accepting CLI evidence. The small smoke never earns maximum-scale credit.
"""
import base64
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
from uuid import UUID

sys.path.insert(0, str(Path(__file__).parents[1] / "oracle"))
from e4_history_boundary import emit_history, ident, MESSAGE, CONTEXT
from golden import metadata

assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1"
assert os.geteuid() == 0 and Path("/.dockerenv").is_file()
assert sys.argv[1:] in (["smoke"], ["full"])
N = 99999 if sys.argv[1] == "full" else 220
ROOT = Path("/fixture/e6-history-combined")
ROOT.mkdir(mode=0o700)
SQL = ["psql", "-X", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1"]
OWNER = UUID("00000000-0000-4000-8000-000000000003")
REPO = UUID(subprocess.check_output(
    [*SQL, "-Atc", "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'"],
    text=True, timeout=60,
).strip())
SEED = "e6-combined-history"
if N == 99999:
    # The maximum metadata is ~3.7 GB logical; require actual disposable
    # storage headroom rather than silently selecting a smaller fixture.
    assert shutil.disk_usage("/var/lib/postgresql/data").free >= 4 * 1024**3
    assert shutil.disk_usage(ROOT).free >= 512 * 1024**2

with tempfile.TemporaryFile(mode="w+", encoding="utf-8") as f:
    strand = emit_history(N, REPO, OWNER, f, SEED, "e6-combined-history")
    f.seek(0)
    subprocess.run(SQL, stdin=f, stdout=subprocess.DEVNULL, check=True, timeout=900)


def identity(kind, seq):
    return str(ident(SEED, kind, seq))


def expected(seq):
    return {
        "revision_id": identity("revision", seq),
        "sequence": str(seq),
        "transaction_id": identity("transaction", seq),
        "base_revision_id": identity("revision", seq - 1),
        "base_sequence": str(seq - 1),
        "owner_principal_id": str(OWNER),
        "request_id": identity("request", seq),
    }


(ROOT / "seed.json").write_text(json.dumps({
    "Repository": str(REPO), "Strand": str(strand),
    "Revision": identity("revision", N), "Message": MESSAGE,
    "Context": CONTEXT, "Count": N,
}), encoding="utf-8")
with (ROOT / "expected.jsonl").open("w", encoding="utf-8") as f:
    for seq in range(N, 0, -1):
        f.write(json.dumps(expected(seq), separators=(",", ":")) + "\n")
print(f"E6_H05_SETUP revisions={N} max_message_bytes=4096 max_context_bytes=32768", flush=True)
env = dict(os.environ, DOT_E1_PG_FIXTURE="1", DOT_E6_HISTORY_FIXTURE=str(ROOT))
subprocess.run(
    ["/fixture/store.test", "-test.v", "-test.run", "^TestPostgresE6HistoryCombined$", "-test.timeout", "13m"],
    env=env, check=True, timeout=800,
)
new = json.loads((ROOT / "advanced.json").read_bytes())
assert new["sequence"] == str(N + 1) and new["base_sequence"] == str(N)
assert new["base_revision_id"] == identity("revision", N)
assert new["owner_principal_id"] == str(OWNER)
assert UUID(new["revision_id"]) != UUID(new["base_revision_id"])
scope = ["--remote", "fixture", "--repository", str(REPO), "--strand", str(strand)]


def call(label, command, *args, fmt="jsonl"):
    out = ROOT / (label + ".stdout")
    err = ROOT / (label + ".stderr")
    with out.open("wb") as stdout, err.open("wb") as stderr:
        p = subprocess.run(
            ["runuser", "-u", "dotfixture", "--", "/opt/dot/bin/dot",
             "--format", fmt, command, *scope, *args],
            stdout=stdout, stderr=stderr, timeout=910,
        )
    assert p.returncode == 0, (label, p.returncode, err.read_bytes()[-4096:])
    return out


def validate(path, upper, count):
    def want(seq):
        return new if seq == N + 1 else expected(seq)

    with path.open("rb") as f:
        first = f.readline()
        begin = json.loads(first)
        assert begin["type"] == "begin" and begin["schema"] == "dot-cli/1"
        assert begin["command"] == "log"
        assert begin["scope"] == {"repository_id": str(REPO), "strand_id": str(strand)}
        assert begin["revision_id"] == want(upper)["revision_id"]
        assert begin["sequence"] == str(upper) and begin["item_count"] == str(count)
        for seq in range(upper, upper - count, -1):
            line = f.readline()
            assert line.endswith(b"\n") and len(line) <= 1024
            assert json.loads(line) == {"type": "item", "data": want(seq)}, seq
        last = f.readline()
        end = json.loads(last)
        assert end["type"] == "complete" and end["status"] == "OK"
        assert all(end[k] == begin[k] for k in (
            "schema", "command", "scope", "authority_binding", "revision_id", "sequence", "item_count",
        ))
        assert len(first) + len(last) <= 65536 and not f.read(1)


validate(call("full", "log"), N + 1, N + 1)
validate(call("pinned", "log", "--revision", identity("revision", N), "--limit", "2"), N, 2)
for seq in (1, N // 2, N + 1):
    tx = new["transaction_id"] if seq == N + 1 else identity("transaction", seq)
    result = json.loads(call(f"metadata-{seq}", "show", "--transaction", tx, fmt="json").read_bytes())
    revision = result["data"]["revision"]
    assert revision["transaction_id"] == tx
    assert revision["message"] == MESSAGE and revision["context"] == CONTEXT
    assert base64.b64decode(revision["raw_metadata"]) == metadata(MESSAGE, CONTEXT)
print(f"E6_H05_CLI complete revisions={N+1} exact_full=true fixed_pin=true exact_metadata=true", flush=True)
