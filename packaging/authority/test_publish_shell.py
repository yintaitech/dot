"""Run the actual Bash publisher with isolated fake external CLIs.

No real GHCR or GitHub access. Cases inject failures in the last audit, including
a partially written pagination response followed by nonzero exit. Mutation
trace proves draft edit is never executed after invalid preconditions.
"""
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
SHA = "a" * 40
CID = "sha256:" + "b" * 64
MOCK = r'''import hashlib,json,os,sys
from pathlib import Path
name=Path(sys.argv[0]).name
a=sys.argv[1:];p=Path.cwd();case=os.environ["PUBLISH_CASE"]
sha=os.environ["GITHUB_SHA"];cid=os.environ["MOCK_CONFIG"]
cli=hashlib.sha256((p/"dist/dot-linux-amd64").read_bytes()).hexdigest()
version="v1.0.0" if os.environ["GITHUB_REF"].startswith("refs/tags/") else "0.0.0-dev."+sha[:12]
manifest=json.dumps({"schemaVersion":2,"mediaType":"application/vnd.oci.image.manifest.v1+json","config":{"digest":cid}}).encode()
digest="sha256:"+hashlib.sha256(manifest).hexdigest()
body=f"version={version}\ncommit={sha}\ncli_sha256={cli}\nauthority_image_digest={digest}\n"
def trace(event):
    with (p/"trace").open("a") as f: f.write(event+"\n")
def out(obj): print(json.dumps(obj))
if name=="git":
    if "--tags" in a:
        print(sha+"\trefs/tags/v1.0.0")
    elif case=="main-fail":
        print(sha+"\trefs/heads/main") # partial output plus failure
        sys.exit(1)
    elif case=="main-bad":
        print("not-a-commit\trefs/heads/main")
    else:
        print(("d"*40 if case=="main-advanced" else sha)+"\trefs/heads/main")
elif name=="docker":
    if a[0]=="inspect":
        t=a[2]
        print(cid if t=="{{.Id}}" else version if "image.version" in t else sha if "image.revision" in t else cli)
    elif a[0]=="run": print(cli+"  /opt/dot/bin/dot")
    elif a[0]=="push": trace("push "+a[1])
    elif a[0] in ("load","login","logout","pull","tag"): pass
    else: sys.exit("unexpected mock docker command")
elif name=="curl":
    if "https://ghcr.io/token" in a:
        out({"token":"fixture-only"})
    else:
        Path(a[a.index("-D")+1]).write_text("Docker-Content-Digest: "+digest+"\n")
        Path(a[a.index("-o")+1]).write_bytes(manifest)
        print("200")
elif name=="gh":
    if a[0]=="api":
        endpoint=a[2]
        if "/assets?" not in endpoint:
            if case=="release-query-fail": sys.exit(1)
            out({"id":42,"tag_name":version,"draft":not (p/"published").exists(),"body":body})
        else:
            f=p/"audit-count";n=int(f.read_text())+1 if f.exists() else 1;f.write_text(str(n))
            rows=[]
            for path in sorted((p/"dist").iterdir()):
                b=path.read_bytes()
                if case=="incomplete" and path.name=="LICENSE": continue
                h="sha256:"+hashlib.sha256(b).hexdigest()
                if case=="hash-fail" and n==2 and path.name=="LICENSE": h="sha256:"+"0"*64
                rows.append({"name":path.name,"state":"uploaded","size":len(b),"digest":h})
            if case=="api-fail" and n==2: sys.exit(1)
            for row in rows: out(row)
            if case=="page-fail" and n==2: sys.exit(1)
            if case=="post-fail" and n==3: sys.exit(1)
    elif a[:2]==["release","upload"]:
        trace("upload "+a[3]) # incomplete case intentionally never becomes visible
    elif a[:2]==["release","edit"]:
        trace("edit");(p/"published").touch()
    else:
        sys.exit("unexpected mock gh command")
else:
    sys.exit("unrecognized fake command")
'''


class PublisherShellTests(unittest.TestCase):
    def run_case(self, case, mode="release"):
        with tempfile.TemporaryDirectory() as td:
            p=Path(td);mock=p/"bin";mock.mkdir()
            script=mock/"mock"
            script.write_text("#!"+sys.executable+"\n"+MOCK)
            script.chmod(0o755)
            for n in ("gh","git","docker","curl"):
                (mock/n).symlink_to(script)
            dest=p/"packaging/authority";dest.mkdir(parents=True)
            for n in ("publish.sh","release_guard.py"):
                shutil.copy(HERE/n,dest/n)
            dist=p/"dist";dist.mkdir();image=p/"image";image.mkdir()
            for d,n,data in ((dist,"dot-linux-amd64",b"synthetic-cli"),(image,"dot-authority.tar",b"synthetic-image")):
                (d/n).write_bytes(data)
                (d/(n+".sha256")).write_text(hashlib.sha256(data).hexdigest()+"  "+n+"\n")
            cli=hashlib.sha256((dist/"dot-linux-amd64").read_bytes()).hexdigest()
            v="v1.0.0" if mode=="release" else "0.0.0-dev."+SHA[:12]
            (dist/"source.txt").write_text(f"commit={SHA}\nversion={v}\ncli_sha256={cli}\n")
            for n in ("LICENSE","THIRD_PARTY_NOTICES.md","dot-third-party-licenses.tar.gz"):
                (dist/n).write_text(n)
            # Remove any real GitHub credentials. Mock network CLIs are first in PATH.
            env=dict(os.environ,PATH=str(mock)+os.pathsep+os.environ["PATH"],GH_TOKEN="synthetic-only",
                     GITHUB_TOKEN="synthetic-only",GITHUB_ACTOR="fixture",GITHUB_EVENT_NAME="push",
                     GITHUB_REPOSITORY="yintaitech/dot",GITHUB_SHA=SHA,GITHUB_REF_NAME=v,
                     GITHUB_REF="refs/tags/"+v if mode=="release" else "refs/heads/main",
                     PUBLISH_CASE=case,MOCK_CONFIG=CID)
            r=subprocess.run(["bash",str(dest/"publish.sh"),mode],cwd=p,env=env,text=True,
                             capture_output=True,timeout=30)
            trace=(p/"trace").read_text().splitlines() if (p/"trace").exists() else []
            return r,trace

    def test_final_asset_api_failure_never_publishes(self):
        for case in ("api-fail","page-fail","hash-fail","incomplete","release-query-fail"):
            with self.subTest(case=case):
                r,trace=self.run_case(case)
                self.assertNotEqual(r.returncode,0,r.stdout+r.stderr)
                self.assertNotIn("edit",trace)
                self.assertFalse(any(x.startswith("push ") for x in trace))
                if case=="incomplete":
                    self.assertTrue(any(x.startswith("upload ") for x in trace))

    def test_complete_assets_publish_and_postcondition_is_checked(self):
        r,trace=self.run_case("valid")
        self.assertEqual(r.returncode,0,r.stdout+r.stderr)
        self.assertEqual(trace,["edit"])
        r,trace=self.run_case("post-fail")
        self.assertNotEqual(r.returncode,0,r.stdout+r.stderr)
        self.assertEqual(trace,["edit"]) # only after successful final preflight

    def test_main_advanced_distinct_from_failed_query(self):
        for case,success,rolling in (("main-valid",True,True),("main-advanced",True,False),
                                     ("main-fail",False,False),("main-bad",False,False)):
            with self.subTest(case=case):
                r,trace=self.run_case(case,"main")
                self.assertEqual(r.returncode==0,success,r.stdout+r.stderr)
                self.assertEqual("push ghcr.io/yintaitech/dot:main" in trace,rolling)
                self.assertIn("push ghcr.io/yintaitech/dot:main-"+SHA,trace)


if __name__=="__main__":
    unittest.main()
