"""Disposable C1 oracle: abandon an authenticated reply after SQL acceptance."""
import json
import os
import select
import struct
import subprocess
import sys
import time

network, image, root, principal, authority_id, activation_id = sys.argv[1:]
ssh = subprocess.Popen(
    [
        "docker", "run", "--rm", "-i", "--network", network,
        "--user", "10001:10001", "--entrypoint", "/usr/bin/ssh",
        "-v", f"{root}/fs:/client-fs:ro", image,
        "-F", "/dev/null", "-T", "-oBatchMode=yes",
        "-oStrictHostKeyChecking=yes",
        "-oUserKnownHostsFile=/client-fs/arm_known_hosts",
        "-oGlobalKnownHostsFile=/dev/null",
        "-oIdentitiesOnly=yes", "-i", "/client-fs/manager",
        "-p", "2222", "dot-admin@authority",
        "/opt/dot/bin/dot serve-management",
    ],
    stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
)


def write(kind, payload):
    encoded = json.dumps(payload, separators=(",", ":")).encode()
    ssh.stdin.write(struct.pack(">IB", len(encoded), kind) + encoded)
    ssh.stdin.flush()


def read_exact(size):
    deadline = time.monotonic() + 15
    data = b""
    while len(data) < size:
        if not select.select([ssh.stdout], [], [], max(0, deadline - time.monotonic()))[0]:
            raise RuntimeError("timed out waiting for real SSH reply")
        got = os.read(ssh.stdout.fileno(), size - len(data))
        if not got:
            raise RuntimeError("unexpected EOF before configured loss boundary")
        data += got
    return data


def read_control(kind):
    length, actual = struct.unpack(">IB", read_exact(5))
    assert actual == kind and 0 < length < 4096, (actual, kind, length)
    return json.loads(read_exact(length))


try:
    write(1, {"protocol_min": 1, "protocol_max": 1})
    assert read_control(2) == {
        "protocol": 1, "principal_id": principal, "authority_id": authority_id,
        "activation_id": activation_id,
    }
    write(3, {
        "operation": "arm_principal_create", "authority_id": authority_id,
        "activation_id": activation_id, "name": "c1-dropped-ssh-reply", "admin": "",
    })
    ssh.stdin.close()
    ssh.stdin = None
    header = read_control(3)
    assert header["operation"] == "stream_begin" and header["kind"] == "arm_result"
    # The database oracle checks acceptance independently. Deliberately do not
    # read or infer the record, terminal digest, EOF, or SSH process status.
    ssh.stdout.close()
    if ssh.poll() is None:
        ssh.kill()
    ssh.wait(timeout=15)
finally:
    if ssh.poll() is None:
        ssh.kill()
        ssh.wait(timeout=15)
