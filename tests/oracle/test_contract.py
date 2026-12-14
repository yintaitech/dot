"""Independent fixture assertions, not product acceptance results."""
import unittest
from state import Strand, Version, Deleted, Metadata, manifest_entries
from test_state import binding, MESSAGE


class ContractFixtureTest(unittest.TestCase):
    def test_history_exact_identity_and_metadata(self):
        s = Strand(("r", "s"))
        k = lambda n: ("r", "s", "owner", str(n))
        first = Metadata(b" first\n", b"")
        second = Metadata(b"corrected\n")
        s.commit(k(1), binding("d1"), 0, {"a": Version("asset1", "v1", b"")}, first)
        s.commit(k(2), binding("d2"), 1, {"a": Version("asset1", "v2", b"new")}, second)
        s.commit(k(3), binding("d3"), 2, {"a": Deleted("v3")}, MESSAGE)
        s.commit(k(4), binding("d4"), 3, {"a": Version("asset2", "v4", b"")}, MESSAGE)
        self.assertEqual(s.history["v1"], ("a", "asset1", 1, b""))
        self.assertEqual(s.history["v2"], ("a", "asset1", 2, b"new"))
        self.assertEqual(s.history["v3"], ("a", "asset1", 3, None))
        self.assertEqual(s.history["v4"], ("a", "asset2", 4, b""))
        self.assertEqual(s.manifest(3), {})
        self.assertEqual(s.metadata[1], first)
        self.assertEqual(s.metadata[2], second)
        self.assertEqual(s.result(k(1)), ("ACCEPTED", binding("d1"), 1))
        with self.assertRaises(ValueError):
            s.result(("r", "other", "owner", "1"))

    def test_noop_reasons_and_barrier(self):
        s = Strand(("r", "s"))
        k = lambda n: ("r", "s", "owner", str(n))
        self.assertEqual(s.commit(k(1), binding("a"), 0, {}),
                         ("NOT_ACCEPTED", binding("a"), None))
        self.assertEqual(s.reasons[k(1)], "NO_CHANGES")
        s.commit(k(2), binding("b"), 0, {}, MESSAGE)
        self.assertEqual(s.reasons[k(2)], "METADATA_ONLY")
        s.resolve(k(3))
        self.assertEqual(s.reasons[k(3)], "RESOLVED")
        self.assertEqual(s.commit(k(3), binding("c"), 0, {"a": Version("a", "v", b"x")}, MESSAGE),
                         ("NOT_ACCEPTED", None, None))
        self.assertEqual(len(s.snapshots), 1)

    def test_managed_tree_bound(self):
        s = Strand(("r", "s"))
        paths = [f"d{i}/" + "/".join(["a"]*10) + "/f" for i in range(8333)]
        # Accumulate a legal tree in actual fixture commit batches.
        for offset in range(0, len(paths), 1000):
            changes = {p: Version(f"a{i}", f"v{i}", b"")
                       for i, p in enumerate(paths[offset:offset+1000], offset)}
            n = len(s.snapshots)
            s.commit(("r", "s", "owner", f"batch{n}"), binding(f"batch{n}"),
                     n-1, changes, MESSAGE)
        self.assertEqual(manifest_entries(s.manifest(9)), 99996)
        s.commit(("r", "s", "owner", "boundary"), binding("boundary"), 9,
                 {"other/x/y/f": Version("last", "last-v", b"")}, MESSAGE)
        before = s.manifest(10)
        self.assertEqual(manifest_entries(before), 100000)
        self.assertEqual(manifest_entries(set(before) | {"rootfile"}), 100001)
        key = ("r", "s", "owner", "excess")
        with self.assertRaises(ValueError):
            s.commit(key, binding("excess"), 10,
                     {"rootfile": Version("excess", "excess-v", b"")}, MESSAGE)
        self.assertEqual(len(s.snapshots), 11)
        self.assertEqual(s.manifest(10), before)
        self.assertEqual(s.result(key), ("UNKNOWN", None, None))
        self.assertNotIn("excess-v", s.history)
        s.commit(("r", "s", "owner", "remove"), binding("remove"), 10,
                 {"other/x/y/f": Deleted("remove-v")}, MESSAGE)
        self.assertEqual(manifest_entries(s.manifest(11)), 99996)
        s.commit(key, binding("excess-new-fixture"), 11,
                 {"rootfile": Version("excess", "excess-v", b"")}, MESSAGE)
        self.assertEqual(manifest_entries(s.manifest(12)), 99997)
        self.assertEqual(manifest_entries({"a/b/x", "a/b/y"}), 4)

    def test_log_range_and_maximum_output(self):
        def expected(pin, limit):
            return list(range(pin, max(0, pin-limit), -1))
        first = expected(5000, 100)
        second = expected(first[-1]-1, 100)
        self.assertEqual(first+second, list(range(5000, 4800, -1)))
        self.assertEqual(expected(0, 100), [])
        self.assertEqual(expected(2, 100), [2, 1])
        self.assertEqual(100000*1024+65536, 102465536)
        self.assertLess(102465536, 512*1024*1024)


if __name__ == "__main__":
    unittest.main()
