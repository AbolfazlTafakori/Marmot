"""Linux integration test. Pass a directory with awg-tool for test key generation only.
Set OPENVPN_IMAGE to a locally available image with openvpn and openssl.
"""
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import time
import uuid

root = Path(__file__).resolve().parents[1]
tools = Path(sys.argv[1]).resolve()
ovpn = os.environ.get("OPENVPN_IMAGE", "kylemanna/openvpn:latest")


def docker(*args, data=None):
    return subprocess.check_output(["docker", *args], input=data)


def shell(side, command, data=None, background=False):
    return docker("exec", "-d" if background else "-i", side, "sh", "-ec", command, data=data)


def pair(mode, out):
    outer6 = mode.endswith("-outer6")
    mode = mode.removesuffix("-outer6")
    ipv6 = mode == "direct-masque6"
    if ipv6:
        mode = "direct-masque"
    net = "vpn-" + uuid.uuid4().hex[:12]
    awg = mode == "awg"
    native = os.environ.get("VPN_NATIVE") == "1"
    direct = mode.startswith("direct-")
    unit = "marmot-" + ("awg" if awg else "tun" if direct else "openvpn") + "@test"
    cred = "/etc/marmot/credentials/" + unit
    profiles = "/var/lib/marmot/profiles"
    sides = []
    docker("network", "create", "--internal", *(["--ipv6"] if outer6 else []), net)
    try:
        for role in ["server", "client"]:
            side = net + role
            docker("run", "-d", "--pull=never", "--name", side, "--network", net,
                   "--device", "/dev/net/tun", "--cap-add", "NET_ADMIN",
                   "--entrypoint", "sh", "golang:1.27" if awg else ovpn, "-c", "sleep 300")
            sides.append(side)
            for binary in ["marmot" if native else "marmot-vpn", "echo"]:
                docker("cp", str(out / binary), side + ":/tmp/" + binary)
            shell(side, f"umask 077; mkdir -p {cred} {profiles}; chmod 700 /tmp/marmot* /tmp/echo")
            if awg:
                docker("cp", str(tools / "awg-tool"), side + ":/usr/bin/awg")
                shell(side, f"cd {cred}; chmod +x /usr/bin/awg; umask 077; awg genkey >private.key")
            else:
                shell(side, f"cd {cred}; umask 077; openssl req -new -newkey rsa:2048 -nodes -subj /CN={role} -keyout key.pem -out req 2>gen.log")
        server, client = sides
        addr_template = "{{range .NetworkSettings.Networks}}{{.GlobalIPv6Address}}{{end}}" if outer6 else "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}"
        ip = docker("inspect", "-f", addr_template, server).decode().strip()
        if outer6:
            ip = "[" + ip + "]"
        if not awg:
            shell(server, f"cd {cred}; umask 077; openssl req -new -x509 -nodes -days 1 -newkey rsa:2048 -subj /CN=test -keyout ca.key -out ca.pem 2>ca.log")
        advanced = not direct and os.environ.get("VPN_ADVANCED") == "1"
        if advanced and awg:
            shell(server, f"umask 077; awg genpsk >{cred}/preshared.key")
            shell(client, f"umask 077; cat >{cred}/preshared.key", shell(server, f"cat {cred}/preshared.key"))
        if advanced and not awg:
            shell(server, f"cd {cred}; umask 077; openvpn --genkey --secret tls-crypt.key")
            shell(client, f"umask 077; cat >{cred}/tls-crypt.key", shell(server, f"cat {cred}/tls-crypt.key"))
        for i, side in enumerate(sides):
            role = ["server", "client"][i]
            if awg:
                shell(side, f"cat >{cred}/peer.pub", shell(sides[1-i], f"awg pubkey <{cred}/private.key"))
            else:
                req = shell(side, f"cat {cred}/req")
                cert = shell(server, f"cd {cred}; echo keyUsage=digitalSignature,keyEncipherment >ext; echo extendedKeyUsage={role}Auth >>ext; openssl x509 -req -days 1 -CA ca.pem -CAkey ca.key -set_serial {i+1} -extfile ext", req)
                if i:
                    shell(side, f"cat >{cred}/ca.pem", shell(server, f"cat {cred}/ca.pem"))
                shell(side, f"cat >{cred}/cert.pem", cert)
            p = dict(mode=mode, role=role, device="mt0", mtu=1150 if direct else 1400,
                     addr=(ip if i else "[::]" if outer6 and not awg else "0.0.0.0") + ":1194",
                     local=f"10.77.0.{i+1}", peer=f"10.77.0.{2-i}")
            if ipv6:
                p.update(local=f"fd77::{i+1}", peer=f"fd77::{2-i}", mtu=1500)
            if advanced:
                p.update(near=f"10.88.{i}.0/24", far=f"10.88.{1-i}.0/24")
                if not awg:
                    p["tlsCrypt"] = True
                    if i:
                        p["source"] = docker("inspect", "-f", addr_template, client).decode().strip()
                else:
                    p["psk"] = True
                    if i:
                        p["keepalive"] = 17
            shell(side, f"cat >{profiles}/{unit}.json", json.dumps(p).encode())
        for i, side in enumerate(sides):
            if awg:
                shell(side, "rm /usr/bin/awg; test ! -e /usr/local/bin/amneziawg-go")
            if direct:
                shell(side, f"cat >{cred}/peer.pem", shell(sides[1-i], f"cat {cred}/cert.pem"))
                if not native:
                    docker("cp", str(out / "marmot-tun"), side + ":/tmp/marmot-tun")
                    shell(side, "chmod 700 /tmp/marmot-tun")
            if native:
                shell(side, "/tmp/marmot keygen -out /tmp/identity")
                shell(side, "cat >/tmp/node.toml", b'[node]\nid="lab"\nidentity_key_file="/tmp/identity"\n[api]\nlisten="127.0.0.1:19090"\ndata_dir="/tmp/data"\n')
                command = f"env MARMOT_NATIVE_UNITS={unit} MARMOT_MANAGED_UNITS={unit} /tmp/marmot run -config /tmp/node.toml"
            else:
                binary = "marmot-tun -profile" if direct else "marmot-vpn"
                command = f"/tmp/{binary} {unit}"
            shell(side, f"exec {command} >/tmp/log 2>&1", background=True)
        for side in sides:
            for _ in range(100):
                if shell(side, "test -e /sys/class/net/mt0 && echo up || true").strip():
                    break
                time.sleep(.1)
            else:
                raise RuntimeError("interface unavailable")
        time.sleep(.5)
        if advanced:
            for i, side in enumerate(sides):
                shell(side, f"grep -E '^mt0[[:space:]]+0{1-i}580A|^mt0[[:space:]]+000{1-i}580A' /proc/net/route")
        a, b = ("[fd77::1]", "[fd77::2]") if ipv6 else ("10.77.0.1", "10.77.0.2")
        extra = " full6" if ipv6 else ""
        shell(server, f"exec /tmp/echo {a}:43210 {b}:43210 echo{extra}", background=True)
        print(mode + ("-outer6" if outer6 else ""), shell(client, f"exec /tmp/echo {b}:43210 {a}:43210 send{extra}").decode().strip())
    except Exception:
        for side in sides:
            print(shell(side, "tail -20 /tmp/log 2>/dev/null || true").decode())
        raise
    finally:
        for side in sides:
            docker("rm", "-f", "-v", side)
        docker("network", "rm", net)


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as tmp:
        out = Path(tmp)
        (out / "echo.go").write_bytes((root / "scripts/kernel_echo.go.txt").read_bytes())
        native = os.environ.get("VPN_NATIVE") == "1"
        binaries = ["marmot"] if native else ["marmot-vpn", "marmot-tun"]
        for binary, src in [("echo", str(out / "echo.go"))] + [(b, "./cmd/" + b) for b in binaries]:
            subprocess.run(["go", "build", "-o", str(out / binary), src], cwd=root / "backend",
                           env=dict(os.environ, GOOS="linux", CGO_ENABLED="0"), check=True)
        defaults = ["awg", "direct-tls", "direct-masque", "direct-masque6"]
        if not native:
            defaults.extend(["openvpn-udp", "openvpn-tcp"])
        for method in sys.argv[2:] or defaults:
            pair(method, out)
