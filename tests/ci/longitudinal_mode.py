"""Only skip the long phase for a verified, incremental engineering-doc update.

All ambiguity is full. A successful ordinary regression is not itself proof
of a new longitudinal run. Manual and ready-for-review events are always full.
"""
import json
import os
import re
import subprocess
import urllib.parse
import urllib.request
from pathlib import Path


def sha(value):
    return isinstance(value, str) and re.fullmatch(r"[0-9a-f]{40}", value) is not None


def git(*args):
    return subprocess.check_output(["git", *args], stderr=subprocess.PIPE)


def docs_only(paths):
    return bool(paths) and all(
        re.fullmatch(rb"docs/engineering/[A-Za-z0-9_.-]+\.md", path)
        for path in paths
    )


def mode(event, event_name, repo, token):
    if event_name != "pull_request" or event.get("action") != "synchronize":
        return "full"
    pr = event["pull_request"]
    before, head, base = event.get("before"), pr["head"]["sha"], pr["base"]["sha"]
    if not all(map(sha, (before, head, base))) or event.get("after") != head:
        return "full"
    if pr["head"]["repo"]["full_name"] != repo or before == head:
        return "full"
    # Conservative for rebases, force pushes, changed base, shallow history.
    git("merge-base", "--is-ancestor", before, head)
    git("merge-base", "--is-ancestor", base, before)
    # No renames: a code-to-docs move must still expose its removed code path.
    paths = git("diff", "--name-only", "--no-renames", "-z", before, head).split(b"\0")
    if paths[-1:] != [b""] or not docs_only(paths[:-1]):
        return "full"
    # Do not skip after a failed, cancelled, running or missing predecessor.
    # Success can be chained through docs-only runs, which themselves require
    # a successful predecessor and unchanged executable tree.
    query = urllib.parse.urlencode({"head_sha": before, "event": "pull_request", "per_page": 10})
    url = os.environ["GITHUB_API_URL"] + "/repos/" + repo + "/actions/workflows/e0-ci.yml/runs?" + query
    req = urllib.request.Request(url, headers={"Authorization": "Bearer " + token,
        "Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"})
    with urllib.request.urlopen(req, timeout=15) as response:
        runs = json.load(response)["workflow_runs"]
    if not runs:
        return "full"
    latest = runs[0]
    if (latest.get("head_sha") != before or latest.get("event") != "pull_request"
            or latest.get("head_branch") != pr["head"]["ref"]
            or latest.get("status") != "completed" or latest.get("conclusion") != "success"):
        return "full"
    return "docs-only"


if __name__ == "__main__":
    result = "full"
    try:
        result = mode(json.loads(Path(os.environ["GITHUB_EVENT_PATH"]).read_text()),
                      os.environ["GITHUB_EVENT_NAME"], os.environ["GITHUB_REPOSITORY"],
                      os.environ["GH_TOKEN"])
    except Exception as exc:
        # Never log API credentials, URLs or exception payloads.
        print("Longitudinal classifier fallback:", type(exc).__name__)
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as out:
        out.write("mode=" + result + "\n")
    print("LONGITUDINAL_MODE", result)
