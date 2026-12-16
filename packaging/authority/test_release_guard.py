import hashlib
import json
import tempfile
import unittest
from pathlib import Path
from release_guard import ASSETS, manifest, release, tag


class GuardTests(unittest.TestCase):
    def test_remote_tag_moved_or_ambiguous(self):
        ref, sha = "refs/tags/v1.0.0", "a"*40
        tag(sha+"\t"+ref+"\n", ref, sha)
        tag("b"*40+"\t"+ref+"\n"+sha+"\t"+ref+"^{}\n", ref, sha)
        for wrong in ("", "b"*40+"\t"+ref, sha+"\t"+ref+"\n"+sha+"\t"+ref):
            with self.assertRaises(ValueError):
                tag(wrong, ref, sha)

    def test_registry_missing_existing_and_mismatch(self):
        cid = "sha256:"+"a"*64
        raw = json.dumps({"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json",
                          "config":{"digest":cid}}).encode()
        digest = "sha256:"+hashlib.sha256(raw).hexdigest()
        headers = "Docker-Content-Digest: "+digest+"\n"
        self.assertEqual(manifest("200", headers, raw, cid), digest)
        self.assertEqual(manifest("404", "", b'{"errors":[{"code":"MANIFEST_UNKNOWN"}]}',cid),"ABSENT")
        for status,h,b,c in (("401","",b"{}",cid),("404","",b'{"errors":[{"code":"NAME_UNKNOWN"}]}',cid),
                               ("200",headers,raw,"sha256:"+"b"*64),("200","",raw,cid)):
            with self.assertRaises(ValueError):
                manifest(status,h,b,c)

    def test_resume_only_exact_existing_assets(self):
        with tempfile.TemporaryDirectory() as td:
            d=Path(td)
            for n in ASSETS:
                (d/n).write_text(n)
            r={"body":"source.txt", "draft":True}
            def item(n):
                data=(d/n).read_bytes()
                return {"name":n,"state":"uploaded","size":len(data),"digest":"sha256:"+hashlib.sha256(data).hexdigest()}
            partial=[item("dot-linux-amd64")]
            self.assertEqual(set(release([r],partial,d)),set(ASSETS)-{"dot-linux-amd64"})
            self.assertEqual(release([r],[item(n) for n in ASSETS],d),[])
            for bad in ([dict(partial[0],digest="sha256:"+"0"*64)],
                        [dict(partial[0],state="starter")],
                        [partial[0],partial[0]], [{"name":"unexpected"}]):
                with self.assertRaises(ValueError):
                    release([r],bad,d)
            with self.assertRaises(ValueError):
                release([dict(r,draft=False)],partial,d)
            with self.assertRaises(ValueError):
                release([dict(r,body="other")],partial,d)
            self.assertEqual(release([dict(r,draft=False)],[item(n) for n in ASSETS],d),[])
