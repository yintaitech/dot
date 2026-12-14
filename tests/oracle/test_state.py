import unittest
from hashlib import sha256
from state import Strand, Version, Deleted, Metadata


def binding(label):
    # Deterministic stand-in for a separately verified full input digest.
    # Actual canonical input encoding is exercised by golden.py independently.
    return sha256(label.encode("utf-8")).hexdigest()


MESSAGE = Metadata(b"fixture change")


class FixtureOracleTest(unittest.TestCase):
    def test_atomic_history_and_exact_result(self):
        s = Strand()
        other = Strand()
        key = ("repo", "s", "owner", "r1")
        initial = {
            "facts.md": Version("a1", "v1", b"one"),
            "notes.md": Version("a2", "v2", b"unchanged"),
        }
        result = s.commit(key, binding("digest1"), 0, initial, MESSAGE)
        self.assertEqual(result, ("ACCEPTED", binding("digest1"), 1))
        before = s.manifest(1)
        s.commit(("repo", "s", "owner", "r2"), binding("digest2"), 1, {
            "facts.md": Version("a1", "v3", b"two"),
        }, MESSAGE)
        self.assertEqual(s.manifest(1), before)
        self.assertEqual(s.manifest(2)["notes.md"], before["notes.md"])
        self.assertEqual(s.result(key), result)
        self.assertEqual(s.commit(key, binding("digest1"), 0, initial, MESSAGE), result)
        self.assertEqual(s.commit(key, binding("different"), 0, initial, MESSAGE)[0],
                         "REQUEST_BINDING_MISMATCH")
        self.assertEqual(len(s.snapshots), 3)
        self.assertEqual(other.manifest(0), {})
        self.assertEqual(s.commit(("repo", "s", "owner", "stale"), binding("d"), 1, {})[0],
                         "NOT_ACCEPTED")
        s.commit(("repo", "s", "owner", "r3"), binding("d3"), 2,
                 {"facts.md": Deleted("v4")}, MESSAGE)
        s.commit(("repo", "s", "owner", "r4"), binding("d4"), 3,
                 {"facts.md": Version("a3", "v5", b"one")}, MESSAGE)
        self.assertNotEqual(s.manifest(4)["facts.md"][0], before["facts.md"][0])
        self.assertEqual(s.manifest(1), before)

    def test_never_arrived_barrier(self):
        s = Strand()
        key = ("repo", "s", "owner", "delayed")
        self.assertEqual(s.result(key), ("UNKNOWN", None, None))
        self.assertEqual(s.results, {})
        result = s.resolve(key)
        self.assertEqual(result, ("NOT_ACCEPTED", None, None))
        self.assertEqual(s.commit(key, binding("d"), 0, {"a": Version("a", "v", b"x")}, MESSAGE),
                         result)
        self.assertEqual(len(s.snapshots), 1)

    def test_invalid_fixture_does_not_partially_mutate(self):
        s = Strand()
        with self.assertRaises(ValueError):
            s.commit(("repo", "s", "owner", "r"), binding("d"), 0, {
                "a": Version("a", "v", b"a"), "b": Version("b", "v", b"b")
            }, MESSAGE)
        self.assertEqual(s.manifest(0), {})
        self.assertEqual(len(s.snapshots), 1)
        self.assertFalse(s.results)
        self.assertFalse(s.history)
        self.assertFalse(s.metadata)


if __name__ == "__main__":
    unittest.main()
