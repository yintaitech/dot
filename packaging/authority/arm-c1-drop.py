"""Direct real SSH oracle for C1 gates and an intentionally abandoned reply."""
import hashlib
import json
import os
import select
import struct
import subprocess
import sys
import time

network, image, root, principal, authority_id, activation_id, scenario = sys.argv[1:]
other_id = "65432100-0000-4000-8000-000000000056"


def invoke(lane, operation, expected, wrong=""):
    management = lane == "management"
    user, key, command = ("dot-admin", "manager", "serve-management") if management else ("dot", "client", "serve")
    if scenario == "retire-session":
        key = "retire-old-key"
    ssh = subprocess.Popen(
        [
            "docker", "run", "--rm", "-i", "--network", network,
            "--user", "10001:10001", "--entrypoint", "/usr/bin/ssh",
            "-v", f"{root}/fs:/client-fs:ro", image,
            "-F", "/dev/null", "-T", "-oBatchMode=yes",
            "-oStrictHostKeyChecking=yes",
            "-oUserKnownHostsFile=/client-fs/arm_known_hosts",
            "-oGlobalKnownHostsFile=/dev/null",
            "-oIdentitiesOnly=yes", "-i", f"/client-fs/{key}",
            "-p", "2222", f"{user}@authority", f"/opt/dot/bin/dot {command}",
        ],
        stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
    )
    deadline = time.monotonic() + 15

    def write(kind, payload):
        encoded = json.dumps(payload, separators=(",", ":")).encode()
        ssh.stdin.write(struct.pack(">IB", len(encoded), kind) + encoded)
        ssh.stdin.flush()

    def read_exact(size):
        data = b""
        while len(data) < size:
            if not select.select([ssh.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
                raise RuntimeError("timed out waiting for real SSH reply")
            got = os.read(ssh.stdout.fileno(), size - len(data))
            if not got:
                raise RuntimeError("unexpected EOF before configured boundary")
            data += got
        return data

    def frame(kind, maximum=4096):
        length, actual = struct.unpack(">IB", read_exact(5))
        assert actual == kind and 0 < length <= maximum, (actual, kind, length)
        return read_exact(length)

    def final():
        out, _ = ssh.communicate(timeout=15)
        return out, ssh.returncode

    try:
        write(1, {"protocol_min": 1, "protocol_max": 1})
        assert json.loads(frame(2)) == {
            "protocol": 1, "principal_id": principal, "authority_id": authority_id,
            "activation_id": activation_id,
        }
        if scenario == "retire-session":
            response = subprocess.check_output([
                "docker", "run", "--rm", "--network", network, "--user", "10001:10001",
                "--entrypoint", "/opt/dot/bin/dot", "-v", f"{root}/client:/etc/dot:ro",
                "-v", f"{root}/fs:/client-fs:ro", image, "admin", "principal", "retire",
                "--remote", "release-admin", "--principal", principal, "--confirm", principal, "--format", "json",
            ], timeout=15)
            retired = json.loads(response)
            assert retired["status"] == "OK" and retired["authority_outcome"] == "ACCEPTED"
            assert retired["data"]["principal_id"] == principal
        query = {
            "operation": operation,
            "authority_id": other_id if wrong == "authority" else authority_id,
            "activation_id": other_id if wrong == "activation" else activation_id,
            "name": f"c1-wire-{scenario}" if operation == "arm_principal_create" else "",
            "admin": "",
        }
        write(3, query)
        ssh.stdin.close()
        ssh.stdin = None
        if expected == "incomplete":
            assert final() == (b"", 5)
            return
        header = json.loads(frame(3))
        assert header["operation"] == "stream_begin" and header["kind"] == "arm_result"
        if expected == "abandon":
            # Independently corroborate the row in SQL. Do not consume or
            # infer the record, terminal digest, EOF, or SSH process status.
            ssh.stdout.close()
            if ssh.poll() is None:
                ssh.kill()
            ssh.wait(timeout=15)
            return
        length = int(header["length"])
        assert 0 < length <= 4096
        raw = frame(4)
        assert len(raw) == length and hashlib.sha256(raw).hexdigest() == header["sha256"]
        assert json.loads(frame(3)) == {"operation": "stream_end"}
        assert frame(5).decode() == header["sha256"]
        assert json.loads(raw) == {
            "query": query, "status": "DENIED_OR_UNAVAILABLE", "items": [], "remote": None,
        }
        assert final() == (b"", 0)
    finally:
        if ssh.poll() is None:
            ssh.kill()
            ssh.communicate(timeout=15)


operations = ("arm_principal_create", "arm_principal_list")
if scenario in {"disabled", "malformed"}:
    for op in operations:
        invoke("management", op, "denied")
elif scenario == "binding":
    for op in operations:
        invoke("ordinary", op, "incomplete")
        for mismatch in ("authority", "activation"):
            invoke("management", op, "incomplete", mismatch)
elif scenario == "dropped-ssh-reply":
    invoke("management", "arm_principal_create", "abandon")
elif scenario == "retire-session":
    invoke("ordinary", "arm_status", "incomplete")
else:
    raise ValueError(scenario)
print("DOT_ARM_C1_WIRE", scenario, "verified")
