"""Independent fixture assertions, not product acceptance results."""
import unittest
from state import Strand, Version, Deleted


def manifest_entries(paths):
    dirs = {"/".join(p.split("/")[:i])
            for p in paths for i in range(1, len(p.split("/")))}
    return len(paths) + len(dirs)


class ContractFixtureTest(unittest.TestCase):
    def test_history_exact_identity_and_metadata(self):
        s = Strand(("r", "s"))
        k = lambda n: ("r", "s", "owner", str(n))
        s.commit(k(1), "d1", 0, {"a": Version("asset1", "v1", b"")},
                 metadata=b"first\n")
        s.commit(k(2), "d2", 1, {"a": Version("asset1", "v2", b"new")},
                 metadata=b"corrected\n")
        s.commit(k(3), "d3", 2, {"a": Deleted("v3")})
        s.commit(k(4), "d4", 3, {"a": Version("asset2", "v4", b"")})
        self.assertEqual(s.history["v1"], ("a", "asset1", 1, b""))
        self.assertEqual(s.history["v2"], ("a", "asset1", 2, b"new"))
        self.assertEqual(s.history["v3"], ("a", "asset1", 3, None))
        self.assertEqual(s.history["v4"], ("a", "asset2", 4, b""))
        self.assertEqual(s.manifest(3), {})
        self.assertEqual(s.metadata[1], b"first\n")
        self.assertEqual(s.metadata[2], b"corrected\n")
        self.assertEqual(s.result(k(1)), ("ACCEPTED", "d1", 1))
        with self.assertRaises(ValueError):
            s.result(("r", "other", "owner", "1"))

    def test_noop_reasons_and_barrier(self):
        s = Strand(("r", "s"))
        k = lambda n: ("r", "s", "owner", str(n))
        self.assertEqual(s.commit(k(1), "a", 0, {}), ("NOT_ACCEPTED", "a", None))
        self.assertEqual(s.reasons[k(1)], "NO_CHANGES")
        s.commit(k(2), "b", 0, {}, metadata=b"reason")
        self.assertEqual(s.reasons[k(2)], "METADATA_ONLY")
        s.resolve(k(3))
        self.assertEqual(s.reasons[k(3)], "RESOLVED")
        self.assertEqual(s.commit(k(3), "c", 0, {"a": Version("a", "v", b"x")}),
                         ("NOT_ACCEPTED", None, None))
        self.assertEqual(len(s.snapshots), 1)

    def test_managed_tree_bound(self):
        paths = {f"d{i}/" + "/".join(["a"]*10) + "/f" for i in range(8333)}
        self.assertEqual(manifest_entries(paths), 99996)
        paths.add("other/x/y/f")
        self.assertEqual(manifest_entries(paths), 100000)
        paths.add("rootfile")
        self.assertEqual(manifest_entries(paths), 100001)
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
