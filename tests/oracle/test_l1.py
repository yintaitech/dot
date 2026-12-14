"""P3-03 paired independent fixture boundaries; not authority acceptance."""
import unittest
from copy import deepcopy
from state import Strand, Version, Deleted
from test_state import binding, MESSAGE


class L1FixtureTest(unittest.TestCase):
    def check_pair(self, valid, excess):
        key = ("repo", "strand", "owner", "fixture")
        s = Strand()
        before = deepcopy(s.__dict__)
        with self.assertRaises(ValueError):
            s.commit(key, binding("excess"), 0, excess, MESSAGE)
        self.assertEqual(s.__dict__, before)
        self.assertEqual(s.commit(key, binding("valid"), 0, valid, MESSAGE)[0],
                         "ACCEPTED")

    def test_changes_and_deletions_count(self):
        valid = {f"f{i}": Version(f"a{i}", f"v{i}", b"") for i in range(1000)}
        self.check_pair(valid, dict(valid, extra=Version("a1000", "v1000", b"")))
        s = Strand()
        s.commit(("r", "s", "o", "add1"), binding("add1"), 0, valid, MESSAGE)
        s.commit(("r", "s", "o", "add2"), binding("add2"), 1,
                 {"extra": Version("a1000", "v1000", b"")}, MESSAGE)
        deletions = {p: Deleted(f"del{i}") for i, p in enumerate(valid)}
        before = deepcopy(s.__dict__)
        with self.assertRaises(ValueError):
            s.commit(("r", "s", "o", "too-many"), binding("too-many"), 2,
                     dict(deletions, extra=Deleted("extra-del")), MESSAGE)
        self.assertEqual(s.__dict__, before)
        s.commit(("r", "s", "o", "remove"), binding("remove"), 2, deletions, MESSAGE)
        self.assertEqual(set(s.manifest(3)), {"extra"})

    def test_changed_bytes(self):
        chunk = b"x" * (16 * 1024 * 1024)
        valid = {f"f{i}": Version(f"a{i}", f"v{i}", chunk) for i in range(4)}
        self.check_pair(valid, dict(valid, extra=Version("extra", "extra-v", b"x")))

    def test_rule_file_bytes(self):
        # One valid comment line; isolates size from rule-count limit.
        self.check_pair({".dotignore": Version("a", "v", b"#" + b"x"*65535)},
                        {".dotignore": Version("a", "v", b"#" + b"x"*65536)})
