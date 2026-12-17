"""Build one legal synthetic history for adjacent real human-log spool limits.

Only fixture SQL is emitted. Use two adjacent fixed pins and the same bounded
window; one contains the first item and the other the last instead. No 100k
history, no actual accepts by direct SQL, no fabricated product evidence.
"""
import hashlib
import json
import sys
from pathlib import Path
from uuid import UUID

from e4_fixture import ident, sql_fixture

CAP = 512 * 1024 * 1024
MAX_ESCAPED_MESSAGE = 6 * 4096
SEED = "e6-human-spool"
REPO = UUID("00000000-0000-4000-8000-000000000001")
OWNER = UUID("00000000-0000-4000-8000-000000000003")


def encode(obj):
    # Independent Go encoding/json HTML escape rule. Fixture uses only ASCII.
    raw = json.dumps(obj, ensure_ascii=True, separators=(",", ":"))
    return raw.replace("<", r"\u003c").encode() + b"\n"


def rid(seq):
    return str(ident(SEED, "revision", seq))


def pin(seq):
    return encode({"revision_id": rid(seq), "sequence": str(seq)})


def item(seq, message):
    return encode({
        "revision_id": rid(seq),
        "sequence": str(seq),
        "transaction_id": str(ident(SEED, "transaction", seq)),
        "base_revision_id": rid(seq - 1),
        "base_sequence": str(seq - 1),
        "owner_principal_id": str(OWNER),
        "request_id": str(ident(SEED, "request", seq)),
        "message": message,
    })


def fixture_plan():
    base = [0]
    units = 0
    n = 0
    # A cushion allows row 1 to be short and the final padding row to use
    # ordinary letters for byte remainders without exceeding 4,096 raw bytes.
    while units < CAP + 3 * MAX_ESCAPED_MESSAGE:
        n += 1
        base.append(len(item(n, "")))
        units += base[n] + MAX_ESCAPED_MESSAGE
    assert 10000 < n < 25000
    count = n
    final_pin = n + 1
    widths = [0] + [1] * count
    widths[1] = 110
    remaining = CAP - len(pin(count)) - sum(base) - sum(widths)
    assert remaining > 0
    for i in range(2, count + 1):
        width = min(MAX_ESCAPED_MESSAGE, remaining + 1)
        q, r = divmod(width, 6)
        if q + r > 4096:
            width = 6 * q
        widths[i] = width
        remaining -= width - 1
    assert remaining == 0
    widths.append(widths[1] + 1 + len(pin(count)) - len(pin(final_pin)) + base[1] - len(item(final_pin, "")))

    def message(seq):
        q, r = divmod(widths[seq], 6)
        s = "<" * q + "a" * r
        assert 0 < len(s) <= 4096
        return s

    exact_digest = hashlib.sha256()
    actual = len(pin(count))
    exact_digest.update(pin(count))
    for seq in range(count, 0, -1):
        body = item(seq, message(seq))
        actual += len(body)
        exact_digest.update(body)
    excess = actual - len(pin(count)) - len(item(1, message(1))) + len(pin(final_pin)) + len(item(final_pin, message(final_pin)))
    assert (actual, excess) == (CAP, CAP + 1), (actual, excess)
    return final_pin, message, {
        "repository": str(REPO), "strand": str(ident(SEED, "strand", 0)),
        "count": count, "exact_pin": rid(count), "over_pin": rid(final_pin),
        "exact_sha256": exact_digest.hexdigest(), "exact": actual, "over": excess,
    }


if __name__ == "__main__":
    n, message, expected = fixture_plan()
    sql_fixture(n, 1, REPO, OWNER, SEED, sys.stdout, None, fixed=True, message=message)
    Path(sys.argv[1]).write_text(json.dumps(expected), encoding="ascii")
