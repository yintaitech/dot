"""Independent streaming CLI result oracle: no partial result can look complete."""
import json
import sys


def check(mode, response, oracle=None, count=None):
    with open(response, encoding="utf-8") as output:
        head = json.loads(next(output))
        assert head["schema"] == "dot-cli/1", head
        if mode == "error":
            assert head["type"] == "error" and head["status"] == "LIMIT_EXCEEDED", head
            assert head.get("data") is None and head.get("authority_outcome") is None, head
            assert output.read(1) == "", "unexpected partial or complete stream"
            return
        assert head["type"] == "begin" and int(head["item_count"]) == count, head
        i = -1
        with open(oracle, encoding="utf-8") as expected:
            for i, line in enumerate(expected):
                record = json.loads(next(output))
                assert record["type"] == "item", (i, record)
                row = json.loads(line)
                assert record["data"] == row, (i, record["data"], row)
            assert i + 1 == count, (i, count)
        tail = json.loads(next(output))
        assert tail["schema"] == head["schema"] and tail["command"] == head["command"], tail
        assert tail["type"] == "complete" and tail["status"] == "OK", tail
        assert tail["item_count"] == head["item_count"], tail
        assert output.read(1) == "", "unexpected data after complete"
        print(f"DOT_ARM_E63_EXACT {mode} rows={count} sql_order_and_values=true complete=true")


if __name__ == "__main__":
    if len(sys.argv) == 3:
        check(*sys.argv[1:])
    else:
        check(*sys.argv[1:4], int(sys.argv[4]))
