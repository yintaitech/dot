"""Witness revocation during a large, backpressured, actual authorized reply."""
import json
import os
import select
import struct
import subprocess
import sys
import time

network, image, root, authority, principal, authority_id, activation_id = sys.argv[1:]
ns = "arm-d-inventory-" + "n" * 220
profile = [
    "docker", "run", "--rm", "-i", "--network", network,
    "--user", "10001:10001", "--entrypoint", "/usr/bin/ssh",
    "-v", f"{root}/fs:/client-fs:ro", image, "-F", "/dev/null", "-T",
    "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
    "-oUserKnownHostsFile=/client-fs/arm_known_hosts",
    "-oGlobalKnownHostsFile=/dev/null", "-oIdentitiesOnly=yes",
    "-i", "/client-fs/manager", "-p", "2222", "dot-admin@authority",
    "/opt/dot/bin/dot serve-management",
]
p = subprocess.Popen(profile,stdin=subprocess.PIPE,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL)
cutoff = time.monotonic()+35


def send(kind, body):
    b=json.dumps(body,separators=(",",":")).encode()
    p.stdin.write(struct.pack(">IB",len(b),kind)+b)
    p.stdin.flush()


def read(n, allow_eof=False):
    result=b""
    while len(result)<n:
        if not select.select([p.stdout],[],[],max(0,cutoff-time.monotonic()))[0]:
            raise RuntimeError("large-response boundary deadline")
        part=os.read(p.stdout.fileno(),n-len(result))
        if not part:
            if allow_eof:
                return result
            raise RuntimeError("early EOF before authenticated stream start")
        result+=part
    return result


def header(allow_eof=False):
    h=read(5,allow_eof)
    return struct.unpack(">IB",h) if len(h)==5 else None


def manager(*args):
    cmd=["docker","exec",authority,"/opt/dot/bin/dot","admin","authority",*args,"--format","json"]
    r=json.loads(subprocess.check_output(cmd,timeout=8))
    assert r["status"]=="OK",r
    return r["data"]


revoked=None
try:
    send(1,{"protocol_min":1,"protocol_max":1})
    length,kind=header()
    assert kind==2 and 0<length<4096
    assert json.loads(read(length))=={"protocol":1,"principal_id":principal,
                                  "authority_id":authority_id,"activation_id":activation_id}
    send(3,{"operation":"arm_repository_list","authority_id":authority_id,
            "activation_id":activation_id,"name":ns,"admin":""})
    p.stdin.close()
    length,kind=header()
    assert kind==3 and 0<length<4096
    begin=json.loads(read(length))
    advertised=int(begin["length"])
    assert begin["kind"]=="arm_result" and begin["operation"]=="stream_begin" and advertised>5<<20
    # Don't drain the stdout pipe. The >5 MiB payload exceeds the SSH
    # initial channel and pipeline buffers. Require actual revocation to
    # succeed while that response is backpressured; no lock spans network.
    start=time.monotonic()
    (revoked,)=manager("revoke","--principal",principal)
    revoke_ms=round((time.monotonic()-start)*1000,3)
    data_bytes=0
    ends=[]
    while (h:=header(allow_eof=True)) is not None:
        length,kind=h
        assert 0<length<=8<<20
        body=read(length,allow_eof=True)
        if len(body)!=length:
            break
        if kind==4:
            data_bytes+=length
        else:
            ends.append(kind)
    rc=p.wait(timeout=7)
    assert 0<data_bytes<advertised and 5 not in ends and rc==5,(advertised,data_bytes,ends,rc)
    (replacement,)=manager("grant","--principal",principal,"--key-file","/etc/dot/manager.pub")
    assert replacement["fingerprint"]==revoked["fingerprint"] and replacement["enrollment_id"]!=revoked["enrollment_id"]
    revoked=None
    print("DOT_ARM_D_REVOKED_STREAM "+json.dumps(dict(advertised_bytes=advertised,
          admitted_bytes=data_bytes,revoke_wall_ms=revoke_ms,terminal_absent=True,ssh_exit=rc),sort_keys=True),flush=True)
finally:
    if p.poll() is None:
        p.kill()
        p.wait(timeout=7)
    if revoked is not None:
        manager("grant","--principal",principal,"--key-file","/etc/dot/manager.pub")
