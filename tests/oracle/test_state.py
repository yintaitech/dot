import unittest
from state import Strand, Version


class FixtureOracleTest(unittest.TestCase):
    def test_atomic_history_and_exact_result(self):
        s = Strand()
        other = Strand()
        key = ("repo", "s", "owner", "r1")
        result = s.commit(key, "digest1", 0, {
            "facts.md": Version("a1", "v1", b"one"),
            "notes.md": Version("a2", "v2", b"unchanged"),
        })
        self.assertEqual(result, ("ACCEPTED", "digest1", 1))
        before = s.manifest(1)
        s.commit(("repo","s","owner","r2"), "digest2", 1, {
            "facts.md": Version("a1","v3",b"two"),
        })
        self.assertEqual(s.manifest(1), before)
        self.assertEqual(s.manifest(2)["notes.md"], before["notes.md"])
        self.assertEqual(s.result(key), result)
        self.assertEqual(s.commit(key,"digest1",0,{}), result)
        self.assertEqual(s.commit(key,"different",0,{})[0],"REQUEST_BINDING_MISMATCH")
        self.assertEqual(len(s.snapshots),3)
        self.assertEqual(other.manifest(0),{})
        self.assertEqual(s.commit(("repo","s","owner","stale"),"d",1,{})[0],"NOT_ACCEPTED")
        s.commit(("repo","s","owner","r3"),"d3",2,{"facts.md":None})
        s.commit(("repo","s","owner","r4"),"d4",3,{"facts.md":Version("a3","v4",b"one")})
        self.assertNotEqual(s.manifest(4)["facts.md"][0],before["facts.md"][0])
        self.assertEqual(s.manifest(1),before)

    def test_never_arrived_barrier(self):
        s=Strand()
        key=("repo","s","owner","delayed")
        self.assertEqual(s.result(key),("UNKNOWN",None,None))
        self.assertEqual(s.results,{})
        result=s.resolve(key)
        self.assertEqual(result,("NOT_ACCEPTED",None,None))
        self.assertEqual(s.commit(key,"d",0,{"a":Version("a","v",b"x")}),result)
        self.assertEqual(len(s.snapshots),1)

    def test_invalid_fixture_does_not_partially_mutate(self):
        s=Strand()
        with self.assertRaises(ValueError):
            s.commit(("repo","s","owner","r"),"d",0,{
                "a":Version("a","v",b"a"), "b":Version("b","v",b"b")
            })
        self.assertEqual(s.manifest(0),{})
        self.assertEqual(len(s.snapshots),1)
        self.assertFalse(s.results)


if __name__=="__main__":
    unittest.main()
