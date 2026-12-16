"""Assert the v1 machine contract against actual disposable CLI responses."""
import json
import sys
from pathlib import Path

root = Path(sys.argv[1])
base = {
    "schema", "command", "status", "reason", "authority_outcome", "local_state",
    "authority_binding", "serving_authority_binding", "data",
}
identity = {"authority_id", "activation_id", "principal_id", "lane", "database", "protocol", "capabilities"}
namespace = {"namespace_id", "name"}
repo = {"namespace_id", "namespace_name", "repository_id", "name"}
catalog = {"repository_id", "name", "effective_role"}


def record(obj, command, status, outcome, more=frozenset()):
    assert set(obj) == base | more, (command, set(obj) ^ (base | more))
    assert (obj["schema"], obj["command"], obj["status"], obj["authority_outcome"]) == (
        "dot-cli/1", command, status, outcome
    )
    assert obj["local_state"] is None
    assert obj["authority_binding"].startswith("v1:")
    if status == "OK":
        assert obj["reason"] is None
        assert obj["authority_binding"] == obj["serving_authority_binding"]
    else:
        assert obj["data"] is None
    return obj["data"]


def data(file, command, status="OK", outcome=None):
    return record(json.loads((root / f"{file}.json").read_text()), command, status, outcome)


def jsonl(rows, command, items):
    assert len(rows) == items + 2
    seen = [record(r, command, "OK", None, {"type", "item_count"}) for r in rows]
    assert [r["type"] for r in rows] == ["begin", *(["item"] * items), "complete"]
    assert all(r["item_count"] == str(items) for r in rows)
    assert all(r["authority_binding"] == rows[0]["authority_binding"] for r in rows)
    assert seen[0] == seen[-1]
    return seen


def readl(file, command, items):
    rows = [json.loads(line) for line in (root / f"{file}.jsonl").read_text().splitlines()]
    result = jsonl(rows, command, items)
    try:
        jsonl(rows[:-1], command, items)
    except AssertionError:
        pass
    else:
        raise AssertionError("incomplete JSONL accepted")
    return result


ordinary = data("status-ordinary", "remote status")
management = readl("status-management", "remote status", 1)[1]
assert set(ordinary) == set(management) == identity
for field in ("authority_id", "activation_id", "principal_id", "database", "protocol"):
    assert ordinary[field] == management[field]
assert ordinary["database"] == "AVAILABLE" and ordinary["protocol"] == "1"
assert ordinary["lane"] == "ordinary" and ordinary["capabilities"] == ["asset_history", "repository_access", "repository_catalog"]
assert management["lane"] == "management" and management["capabilities"] == ["namespace_management", "repository_inventory"]
ns = data("create-namespace", "admin namespace create", outcome="ACCEPTED")
created = data("create-repository", "admin repository create", outcome="ACCEPTED")
assert set(ns) == namespace and set(created) == repo | {"admin"}
assert created["namespace_id"] == ns["namespace_id"] and created["namespace_name"] == ns["name"]
assert created["admin"] == ordinary["principal_id"]
assert data("list-empty", "admin repository list") == []
for role in ("admin", "operator", "none"):
    item, = data(f"list-{role}", "admin repository list")
    assert set(item) == repo | {"effective_role"} and item["effective_role"] == role
    assert item["repository_id"] == created["repository_id"]
empty_catalog, _ = readl("catalog-empty", "repository catalog", 0)
assert set(empty_catalog) == catalog and empty_catalog["repository_id"] == created["repository_id"]
data("conflict", "admin repository create", status="CONFLICT", outcome="NOT_ACCEPTED")
data("denied", "repository catalog", status="DENIED_OR_UNAVAILABLE")
data("unknown", "admin repository create", status="UNKNOWN", outcome="UNKNOWN")
data("integrity", "admin namespace create", status="INTEGRITY_ERROR", outcome="NOT_ACCEPTED")
print("DOT_ARM_B_MACHINE_CONTRACT complete identity_lanes=2 roles=3 empty_list_and_catalog=true incomplete_jsonl_refused=true")
