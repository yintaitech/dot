#!/usr/bin/env python3
"""Fail-closed checks on authenticated Git/registry/release observations."""
import hashlib
import json
import re
import sys
from pathlib import Path

SHA = re.compile(r"sha256:[0-9a-f]{64}\Z")
ASSETS = ("dot-linux-amd64", "dot-linux-amd64.sha256", "LICENSE",
          "THIRD_PARTY_NOTICES.md", "dot-third-party-licenses.tar.gz", "source.txt")


def check(condition, message):
    if not condition:
        raise ValueError(message)


def tag(text, ref, commit):
    lines = [line.split("\t") for line in text.splitlines()]
    check(all(len(row) == 2 for row in lines), "invalid remote refs")
    by_ref = {row[1]: row[0] for row in lines}
    check(len(by_ref) == len(lines) and set(by_ref).issubset({ref, ref + "^{}"}) and ref in by_ref,
          "ambiguous or absent remote tag")
    check(by_ref.get(ref + "^{}", by_ref[ref]) == commit, "remote tag moved")


def head(text):
    lines = text.splitlines()
    check(len(lines) == 1, "ambiguous or absent main ref")
    parts = lines[0].split("\t")
    check(len(parts) == 2 and parts[1] == "refs/heads/main" and re.fullmatch(r"[0-9a-f]{40}", parts[0]),
          "invalid main ref")
    return parts[0]


def manifest(status, headers, raw, local_config):
    check(SHA.fullmatch(local_config), "invalid expected config digest")
    d = json.loads(raw)
    if status == "404":
        codes = [e.get("code") for e in d.get("errors", [])]
        check(codes == ["MANIFEST_UNKNOWN"], "ambiguous registry absence")
        return "ABSENT"
    check(status == "200", "registry request did not succeed")
    media = d.get("mediaType")
    check(d.get("schemaVersion") == 2 and media in (
        "application/vnd.oci.image.manifest.v1+json",
        "application/vnd.docker.distribution.manifest.v2+json"), "not a single image manifest")
    check(d.get("config", {}).get("digest") == local_config, "version already binds different tested image")
    found = [line.split(":", 1)[1].strip() for line in headers.splitlines()
             if line.lower().startswith("docker-content-digest:")]
    expected = "sha256:" + hashlib.sha256(raw).hexdigest()
    check(found == [expected], "registry manifest digest mismatch")
    return expected


def release(releases, existing, directory):
    directory = Path(directory)
    check(len(releases) == 1, "missing or ambiguous release")
    r = releases[0]
    check(r.get("body", "").rstrip("\n") == (directory / "source.txt").read_text().rstrip("\n"),
          "existing release bound to different source or artifacts")
    check(isinstance(r.get("draft"), bool), "not a verified release")
    by_name = {a.get("name"): a for a in existing}
    check(len(by_name) == len(existing) and set(by_name).issubset(ASSETS), "duplicate or unexpected release asset")
    for name, a in by_name.items():
        data = (directory / name).read_bytes()
        want = "sha256:" + hashlib.sha256(data).hexdigest()
        check(a.get("state") == "uploaded" and a.get("size") == len(data) and a.get("digest") == want,
              "existing release asset differs or has unverified digest: " + name)
    missing = [n for n in ASSETS if n not in by_name]
    check(r["draft"] or not missing, "published release is incomplete")
    return missing


def main(args):
    kind, *a = args
    if kind == "tag":
        tag(Path(a[0]).read_text(), *a[1:])
    elif kind == "head":
        print(head(Path(a[0]).read_text()))
    elif kind == "manifest":
        print(manifest(a[0], Path(a[1]).read_text(), Path(a[2]).read_bytes(), a[3]))
    elif kind == "release":
        print("\n".join(release(json.loads(Path(a[0]).read_text()),
                                json.loads(Path(a[1]).read_text()), a[2])))
    else:
        raise ValueError("unknown check")


if __name__ == "__main__":
    try:
        main(sys.argv[1:])
    except (ValueError, KeyError, OSError, TypeError) as e:
        sys.exit("Publication refused: " + str(e))
