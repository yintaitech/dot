"""Preserve one real, authenticated management connection over key rotation."""
import json
import os
import select
import struct
import subprocess
import sys
import time

network, image, root, authority, principal, authority_id, activation_id = sys.argv[1:]
base = ["/opt/dot/bin/dot", "admin", "authority"]
ssh = subprocess.Popen(
    [
        "docker", "run", "--rm", "-i", "--network", network,
        "--user", "10001:10001", "--entrypoint", "/usr/bin/ssh",
        "-v", f"{root}/fs:/client-fs:ro", image,
        "-F", "/dev/null", "-T", "-oBatchMode=yes",
        "-oStrictHostKeyChecking=yes", "-oUserKnownHostsFile=/client-fs/arm_known_hosts",
        "-oGlobalKnownHostsFile=/dev/null", "-oIdentitiesOnly=yes", "-i", "/client-fs/manager",
        "-p", "2222", "dot-admin@authority", "/opt/dot/bin/dot serve-management",
    ],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
)


def send(frame_type, value):
    payload = json.dumps(value, separators=(",", ":")).encode()
    ssh.stdin.write(struct.pack(">IB", len(payload), frame_type) + payload)
    ssh.stdin.flush()


def read(n):
    end = time.monotonic() + 15
    data = b""
    while len(data) < n:
        if not select.select([ssh.stdout], [], [], max(0, end - time.monotonic()))[0]:
            raise RuntimeError("Timed out awaiting authenticated management connection")
        piece = os.read(ssh.stdout.fileno(), n - len(data))
        if not piece:
            raise RuntimeError("Unexpected EOF awaiting management handshake")
        data += piece
    return data


def local_manager(*args):
    raw = subprocess.check_output(
        ["docker", "exec", authority, *base, *args, "--format", "json"], timeout=15
    )
    result = json.loads(raw)
    assert result["status"] == "OK", result
    return result["data"]


try:
    send(1, {"protocol_min": 1, "protocol_max": 1})
    length, frame_type = struct.unpack(">IB", read(5))
    assert frame_type == 2 and 0 < length < 4096
    assert json.loads(read(length)) == {
        "protocol": 1,
        "principal_id": principal,
        "authority_id": authority_id,
        "activation_id": activation_id,
    }
    old, = local_manager("revoke", "--principal", principal)
    new, = local_manager("grant", "--principal", principal, "--key-file", "/etc/dot/manager.pub")
    assert old["fingerprint"] == new["fingerprint"]
    assert old["enrollment_id"] != new["enrollment_id"]
    send(3, {
        "operation": "arm_namespace_create",
        "authority_id": authority_id, "activation_id": activation_id,
        "name": "revoked-session-must-not-create", "admin": "",
    })
    ssh.stdin.close()
    ssh.stdin = None
    out, _ = ssh.communicate(timeout=15)
    assert ssh.returncode == 5, ssh.returncode
    assert out == b"", out
finally:
    if ssh.poll() is None:
        ssh.kill()
        ssh.communicate(timeout=10)
