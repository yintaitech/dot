"""Regression oracles for PR #11 P2-01..03 and P3-01."""
import unittest
from copy import deepcopy
from state import Strand, Version, Deleted, Metadata
from test_state import binding, MESSAGE


class ReviewRegressions(unittest.TestCase):
    def setUp(self):
        self.s = Strand(("repo", "strand"))
        self.key = ("repo", "strand", "owner", "request")
        self.add = {"a": Version("a1", "v1", b"one")}

    def unchanged_rejection(self, digest, changes, metadata, base=0, key=None):
        before = deepcopy(self.s.__dict__)
        with self.assertRaises(ValueError):
            self.s.commit(key or self.key, digest, base, changes, metadata)
        self.assertEqual(self.s.__dict__, before)

    def test_missing_or_malformed_binding(self):
        for digest in (None, "", "d", "0"*63, "g"*64, "A"*64, b"x"*32):
            with self.subTest(digest=digest):
                self.unchanged_rejection(digest, self.add, MESSAGE)
                self.unchanged_rejection(digest, {}, None)
        d = binding("original")
        accepted = self.s.commit(self.key, d, 0, self.add, MESSAGE)
        self.unchanged_rejection(None, self.add, MESSAGE)
        before = deepcopy(self.s.__dict__)
        self.assertEqual(self.s.commit(self.key, binding("different"), 0, self.add, MESSAGE),
                         ("REQUEST_BINDING_MISMATCH", None, None))
        self.assertEqual(self.s.__dict__, before)
        self.assertEqual(self.s.result(self.key), accepted)

    def test_only_resolve_creates_unbound_barrier(self):
        self.unchanged_rejection(None, self.add, MESSAGE)
        result = self.s.resolve(self.key)
        self.assertEqual(result, ("NOT_ACCEPTED", None, None))
        self.assertEqual(self.s.reasons[self.key], "RESOLVED")
        self.unchanged_rejection(None, self.add, MESSAGE)
        for d in (binding("late"), binding("other")):
            self.assertEqual(self.s.commit(self.key, d, 0, self.add, MESSAGE), result)
        self.assertEqual(len(self.s.snapshots), 1)

    def test_message_required_and_exact(self):
        invalid = [None, b"raw opaque bytes", Metadata(b""), Metadata(b" \t\r\n"),
                   Metadata("\u3000\u00a0".encode()), Metadata(b"\xff"),
                   Metadata(b"a\0"), Metadata(b"x"*4097),
                   Metadata(b"ok", b"\xff"), Metadata(b"ok", b"\0"),
                   Metadata(b"ok", b"x"*32769)]
        for m in invalid:
            with self.subTest(metadata=repr(m)[:60]):
                self.unchanged_rejection(binding("invalid"), self.add, m)
        exact = Metadata(" \u4fee\u6539 ".encode(), b"")
        self.s.commit(self.key, binding("valid"), 0, self.add, exact)
        self.assertEqual(self.s.metadata[1], exact)
        # Modify and delete also require Message, not just ADD.
        k = ("repo", "strand", "owner", "later")
        for changes in ({"a": Version("a1", "v2", b"two")}, {"a": Deleted("v2")}):
            self.unchanged_rejection(binding("later"), changes, None, 1, k)

    def test_final_tree_conflict_and_conversion(self):
        nested = {"a": Version("a1", "v1", b"one"), "a/b": Version("b1", "v2", b"two")}
        self.unchanged_rejection(binding("conflict"), nested, MESSAGE)
        self.s.commit(self.key, binding("valid"), 0, self.add, MESSAGE)
        k = ("repo", "strand", "owner", "child")
        self.unchanged_rejection(binding("child"), {"a/b": nested["a/b"]}, MESSAGE, 1, k)
        # Add first, delete ancestor second: valid final state independent of order.
        self.s.commit(k, binding("convert"), 1,
                      {"a/b": nested["a/b"], "a": Deleted("v3")}, MESSAGE)
        self.assertEqual(set(self.s.manifest(2)), {"a/b"})
        k2 = ("repo", "strand", "owner", "parent")
        self.unchanged_rejection(binding("parent"), {"a": Version("a2", "v4", b"x")},
                                 MESSAGE, 2, k2)
        self.s.commit(k2, binding("convert-back"), 2,
                      {"a": Version("a2", "v4", b"x"), "a/b": Deleted("v5")}, MESSAGE)
        self.assertEqual(set(self.s.manifest(3)), {"a"})
        self.assertEqual(self.s.manifest(1)["a"][0], "a1")
        self.assertEqual(self.s.manifest(3)["a"][0], "a2")

    def test_invalid_paths_and_revision(self):
        for path in ("", "/a", "a/", "a//b", "../x", ".dot/x",
                     ".dotignore/x", "a\\b", "a\0", "a\x7f", "a/"*32+"b"):
            with self.subTest(path=path):
                self.unchanged_rejection(binding("badpath"), {path: self.add["a"]}, MESSAGE)
        self.s.commit(self.key, binding("ok"), 0, self.add, MESSAGE)
        for seq in (-1, -2, 2, 100000, True, None, "1", 1.0):
            with self.subTest(seq=seq):
                with self.assertRaises(ValueError):
                    self.s.manifest(seq)
        self.assertEqual(self.s.manifest(0), {})
        self.assertEqual(set(self.s.manifest(1)), {"a"})
