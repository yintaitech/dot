#!/usr/bin/env python3
"""Targeted H05 range equivalence on 10k synthetic accepted history rows.

The established E4 independent encoder generates fixture SQL with ordinary
constraints. History reads exercise the real CLI/SSH/PG path. The loader is
setup evidence only, not 10k real commits or a maximum-scale benchmark.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
from uuid import UUID

sys.path.insert(0, str(Path(__file__).parents[1] / "oracle"))
from e4_fixture import ident, sql_fixture

assert os.environ.get("DOT_E3_SSH_FIXTURE") == "1"
assert os.geteuid() == 0 and Path("/.dockerenv").is_file()
N, ASSETS, WINDOW = 10_000, 5, 100
SEED = "e5-history-10k"
OWNER = UUID("00000000-0000-4000-8000-000000000003")
SQL = ["psql", "-X", "-U", "postgres", "-d", "postgres", "-v", "ON_ERROR_STOP=1"]
repo = UUID(subprocess.check_output(
    [*SQL, "-Atc", "SELECT repository_id FROM dot.repositories WHERE name='operator-bootstrap-fixture'"],
    text=True, timeout=60,
).strip())
with tempfile.TemporaryFile(mode="w+", encoding="utf-8") as f:
    summary = sql_fixture(N, ASSETS, repo, OWNER, SEED, f, None)
    f.seek(0)
    subprocess.run(SQL, stdin=f, stdout=subprocess.DEVNULL, check=True, timeout=120)
strand = summary["strand"]
assert summary["revisions"] == N and summary["live_assets"] == ASSETS
scope = ["--remote", "fixture", "--repository", str(repo), "--strand", strand]


def dot(*args):
    return subprocess.check_output(
        ["runuser", "-u", "dotfixture", "--", "/opt/dot/bin/dot", *args, *scope],
        timeout=120,
    )


def key(kind, seq):
    return str(ident(SEED, kind, seq))


def expected(seq):
    return {
        "revision_id": key("revision", seq),
        "sequence": str(seq),
        "transaction_id": key("transaction", seq),
        "base_revision_id": key("revision", seq - 1),
        "base_sequence": str(seq - 1),
        "owner_principal_id": str(OWNER),
        "request_id": key("request", seq),
    }


def window_pin(upper, count):
    args = ("--revision", key("revision", upper), "--limit", str(count))
    return validate(dot("log", "--format", "jsonl", *args), upper, count)


def validate(raw, upper, count):
    assert raw.endswith(b"\n")
    lines = raw.splitlines()
    assert len(lines) == count + 2, (upper, count, len(lines))
    begin, end = json.loads(lines[0]), json.loads(lines[-1])
    assert begin["type"] == "begin" and end["type"] == "complete" and end["status"] == "OK"
    assert begin["schema"] == "dot-cli/1" and begin["command"] == "log"
    assert begin["scope"] == {"repository_id": str(repo), "strand_id": strand}
    assert begin["revision_id"] == key("revision", upper)
    assert begin["sequence"] == str(upper) and begin["item_count"] == str(count)
    assert all(end[k] == begin[k] for k in (
        "schema", "command", "scope", "authority_binding", "revision_id", "sequence", "item_count",
    ))
    result = []
    for seq, line in zip(range(upper, upper - count, -1), lines[1:-1], strict=True):
        assert len(line) + 1 <= 1024
        row = json.loads(line)
        assert row == {"type": "item", "data": expected(seq)}, (seq, row)
        result.append(row["data"])
    return result


assert json.loads(dot("verify", "--format", "json"))["status"] == "OK"
full = validate(dot("log", "--format", "jsonl"), N, N)
first, second = window_pin(5000, WINDOW), window_pin(4900, WINDOW)
assert first + second == full[(N - 5000):(N - 4800)]
one_query = window_pin(5000, 2 * WINDOW)
assert one_query == first + second
assert validate(dot("log", "--format", "jsonl", "--revision", key("revision", 0)), 0, 0) == []
print("E5C_HISTORY_10K complete revisions=10000 exact_ranges=5000..4901,4900..4801 combined_equivalent=true", flush=True)
