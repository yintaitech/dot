import unittest
from uuid import UUID
from e4_fixture import generate, content

class E4FixtureTest(unittest.TestCase):
    def test_deterministic_and_churn(self):
        repo=UUID(int=1); owner=UUID(int=3)
        def run():
            rows=[]; summary=generate(20,12,repo,owner,'e4-unit',lambda t,r:rows.append((t,r)))
            return summary,rows
        s, rows=run(); self.assertEqual((s,rows),run())
        self.assertEqual(UUID(s['strand']).version,4); self.assertEqual(UUID(s['revision']).version,4)
        self.assertEqual(s['revisions'],20); self.assertEqual(s['live_assets'],12)
        self.assertEqual(s['transitions'],12+19*5)
        self.assertEqual(sum(s['content_versions_by_size'].values()),12+19*4)
        self.assertEqual(sum(t=='request_results' for t,r in rows),20)
        self.assertEqual(sum(t=='asset_versions' and r[-2]==2 for t,r in rows),19)
        self.assertNotEqual(content(0,0),content(0,1))
        self.assertEqual(content(0,0),content(96,31))
        self.assertEqual(len(content(2,0)),16384)
    def test_reject_bad_envelope(self):
        with self.assertRaises(ValueError): generate(1,10000,UUID(int=1),UUID(int=3),'bad',lambda *a:None)

    def test_fixed_exact_history(self):
        rows=[]
        s=generate(4,3,UUID(int=1),UUID(int=3),'fixed-small',lambda t,r:rows.append((t,r)),fixed=True)
        self.assertEqual(s['transitions'],12)
        self.assertEqual(s['live_assets'],3)
        self.assertEqual(s['unique_contents'],2)
        self.assertEqual([c['sequence'] for c in s['checkpoints']],[1,2,4])
        self.assertEqual(sum(t=='asset_versions' for t,r in rows),12)
        self.assertEqual(sum(t=='assets' for t,r in rows),3)
        self.assertTrue(all(r[-2]==1 for t,r in rows if t=='asset_versions'))
        with self.assertRaises(ValueError):
            generate(2001,500,UUID(int=1),UUID(int=3),'oversized',lambda *a:None,fixed=True)
