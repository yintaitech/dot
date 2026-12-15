import io
import unittest
from uuid import UUID
from e4_history_boundary import emit_history, MESSAGE, CONTEXT

class E4MaxHistoryFixture(unittest.TestCase):
    def test_small_full_metadata_fixture(self):
        a,b=io.StringIO(),io.StringIO()
        args=(20,UUID(int=1),UUID(int=3))
        self.assertEqual(emit_history(*args,a),emit_history(*args,b))
        self.assertEqual(a.getvalue(),b.getvalue())
        self.assertEqual((len(MESSAGE.encode()),len(CONTEXT.encode())),(4096,32768))
        rows=a.getvalue().split('COPY e4_headers FROM STDIN WITH (FORMAT csv);\n')[1].split('\\.\n')[0].splitlines()
        self.assertEqual(len(rows),20)
        self.assertEqual([int(row.split(',')[0]) for row in rows],list(range(1,21)))
