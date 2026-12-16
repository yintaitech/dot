"""Actual SSH mutations whose client deliberately abandons the terminal."""
import json
import os
import select
import struct
import subprocess
import sys
import time

network, image, root, principal, aid, activation, scope, extra = sys.argv[1:]
ssh = [
    "docker", "run", "--rm", "-i", "--network", network,
    "--user", "10001:10001", "--entrypoint", "/usr/bin/ssh",
    "-v", f"{root}/fs:/client-fs:ro", image, "-F", "/dev/null", "-T",
    "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
    "-oUserKnownHostsFile=/client-fs/arm_known_hosts",
    "-oGlobalKnownHostsFile=/dev/null", "-oIdentitiesOnly=yes",
    "-i", "/client-fs/manager", "-p", "2222", "dot-admin@authority",
    "/opt/dot/bin/dot serve-management",
]


def abandon(query):
    p = subprocess.Popen(ssh, stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
    deadline = time.monotonic() + 20

    def frame():
        def exact(n):
            out = bytearray()
            while len(out) < n:
                if not select.select([p.stdout], [], [], max(0, deadline-time.monotonic()))[0]:
                    raise RuntimeError("mutation response deadline")
                b = os.read(p.stdout.fileno(), n-len(out))
                if not b:
                    raise RuntimeError("eof before deliberate terminal abandonment")
                out += b
            return out
        n, kind = struct.unpack(">IB", exact(5))
        assert 0 < n < 8192
        return kind, json.loads(exact(n))

    def send(kind, data):
        raw = json.dumps(data, separators=(",", ":")).encode()
        p.stdin.write(struct.pack(">IB", len(raw), kind)+raw)
        p.stdin.flush()

    try:
        send(1, {"protocol_min":1,"protocol_max":1})
        assert frame() == (2, {"protocol":1,"principal_id":principal,"authority_id":aid,"activation_id":activation})
        send(3, query)
        p.stdin.close()
        kind, begin = frame()
        assert kind == 3 and begin["operation"] == "stream_begin" and begin["kind"] == "arm_result"
        # Intentionally do not read data, STREAM_END, operation END, EOF,
        # or infer success from exit. Independent SQL/file observers follow.
        p.stdout.close()
    finally:
        if p.poll() is None:
            p.kill()
        p.wait(timeout=10)
    print("DOT_ARM_D_TERMINAL_ABANDONED",query["operation"],"terminal_unobserved=true client_cannot_decide=true",flush=True)


common = {"authority_id":aid,"activation_id":activation}
if scope == "catalog":
    abandon(dict(operation="arm_namespace_create",**common,name="arm-d-lost",admin=""))
    abandon(dict(operation="arm_repository_create",**common,name="arm-d-lost/customer",admin=principal))
elif scope == "key":
    target = "ffffffff-ffff-4fff-8fff-000000000001"
    abandon(dict(operation="arm_key_add",**common,name="",admin="",target_principal_id=target,public_key=extra))
else:
    raise ValueError(scope)
