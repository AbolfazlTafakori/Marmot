"""Run official Rakhsh with only the ordinary UDP and TCP carriers, no capabilities.
Pass a trusted Linux Rakhsh binary. Tests run on an isolated Docker network.
"""
import base64
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import sys
import tempfile
import uuid

from vpn_pair import docker, shell, root

unit = "marmot-shabdiz@pair"
cred = "/etc/marmot/credentials/" + unit
profiles = "/var/lib/marmot/profiles"
echo = """import socket
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM)
s.bind(('127.0.0.1',22101))
while True:
    data,addr=s.recvfrom(4096)
    s.sendto(data,addr)
"""
check = """import socket,os,time
s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM)
s.settimeout(1)
s.connect(('127.0.0.1',22100))
for size in [64,512,1024]:
    data=os.urandom(size)
    for _ in range(25):
        try:
            s.send(data)
            if s.recv(4096)==data:break
        except (ConnectionRefusedError,TimeoutError):time.sleep(.2)
    else:raise RuntimeError('missing UDP reply')
"""


def exercise(mode, helper, native=None, roles=()):
    net = "pair-" + uuid.uuid4().hex[:12]
    sides, keys = [], []
    docker("network", "create", "--internal", net)
    try:
        for role in ["server", "client"]:
            side = net + role
            docker("run", "-d", "--pull=never", "--network", net, "--name", side,
                   "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
                   "python:3.12-slim", "sleep", "180")
            sides.append(side)
            docker("cp", str(helper), side + ":/usr/local/bin/marmot-shabdiz")
            docker("cp", str(Path(sys.argv[1]).resolve()), side + ":/usr/local/bin/rakhsh")
            shell(side, f"mkdir -p {profiles} {cred}; chmod 755 /usr/local/bin/marmot-shabdiz /usr/local/bin/rakhsh")
            raw = docker("exec", "-u", "65534", side, "rakhsh", "keygen")
            values = dict(re.findall(rb'(static_secret|public) = "([^"]+)"', raw))
            keys.append(values)
        server, client = sides
        ip = docker("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", server).decode().strip()
        token = base64.b64encode(secrets.token_bytes(32))
        for i, side in enumerate(sides):
            p = dict(mode=mode, role="client" if i else "server",
                     addr=(ip if i else "0.0.0.0") + ":24000", peer=f"127.0.0.1:{22100+i}")
            shell(side, f"cat >{profiles}/{unit}.json", json.dumps(p).encode())
            # The unprivileged user owns all files inside its private directory.
            shell(side, f"chmod 733 {cred}")
            for name, value in [("private.key", keys[i][b"static_secret"]),
                                ("peer.pub", keys[1-i][b"public"]), ("token", token)]:
                docker("exec", "-i", "-u", "65534", side, "sh", "-ec",
                       f"umask 077; cat >{cred}/{name}", data=value)
            shell(side, f"chmod 755 {cred}")
            command = f"marmot-shabdiz {unit}"
            if p["role"] in roles:
                docker("cp", str(native), side + ":/tmp/marmot")
                shell(side, "chmod 755 /tmp/marmot")
                docker("exec", "-u", "65534", side, "/tmp/marmot", "keygen", "-out", "/tmp/identity")
                shell(side, "cat >/tmp/node.toml", b'[node]\nid="lab"\nidentity_key_file="/tmp/identity"\n[api]\nlisten="127.0.0.1:19090"\ndata_dir="/tmp/data"\n')
                command = f"env MARMOT_NATIVE_UNITS={unit} MARMOT_MANAGED_UNITS={unit} /tmp/marmot run -config /tmp/node.toml"
            docker("exec", "-d", "-u", "65534", side, "sh", "-ec",
                   f"exec {command} >/tmp/worker.log 2>&1")
        docker("exec", "-d", "-u", "65534", client, "python", "-c", echo)
        docker("exec", "-u", "65534", server, "python", "-c", check)
        print(mode, roles, "verified 64, 512 and 1024 byte UDP echoes")
    except Exception:
        for side in sides:
            log = shell(side, "tail -10 /tmp/worker.log 2>/dev/null || true")
            print(re.sub(rb"[A-Za-z0-9+/]{40,}=?", b"[redacted]", log).decode(errors="replace"))
        raise
    finally:
        for side in sides:
            docker("rm", "-f", "-v", side)
        docker("network", "rm", net)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "helper"
        subprocess.run(["go", "build", "-o", str(binary), "./cmd/marmot-shabdiz"],
                       cwd=root / "backend", env=dict(os.environ, GOOS="linux", CGO_ENABLED="0"), check=True)
        native = Path(tmp) / "marmot"
        matrix = [()]
        if os.getenv("SHABDIZ_NATIVE") == "1":
            subprocess.run(["go", "build", "-o", str(native), "./cmd/marmot"],
                           cwd=root / "backend", env=dict(os.environ, GOOS="linux", CGO_ENABLED="0"), check=True)
            matrix = [("server",), ("client",), ("server", "client")]
        for roles in matrix:
            for method in ["shabdiz-udp", "shabdiz-tcp"]:
                exercise(method, binary, native, roles)
