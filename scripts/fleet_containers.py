"""Exercise fleet modes on an isolated bridge. Device access is opt-in."""
import os
import subprocess
import sys
import uuid
from fleet_vm import build_fixtures, docker, root


def main():
    name = "marmot-flow-" + uuid.uuid4().hex[:12]
    scripts = ["-v", str(root / "scripts") + ":/scripts:ro"]
    left = name + "-left"
    created = []
    devices = os.getenv("MARMOT_DEVICES") == "1"
    if devices and (os.getenv("MARMOT_MEMBERS") != "1" or not sys.argv[1:]):
        raise SystemExit("select membership modes for device tests")
    flags = ["--cap-add=NET_ADMIN", "--device=/dev/net/tun"] if devices else []
    if os.getenv("MARMOT_LAB_CPUSET"):
        flags.append("--cpuset-cpus=" + os.environ["MARMOT_LAB_CPUSET"])
    held = int(os.getenv("MARMOT_HELD_TCP", "0"))
    if not 0 <= held <= 20000 or (held and os.getenv("MARMOT_MEMBERS") != "1"):
        raise SystemExit("MARMOT_HELD_TCP requires membership mode and 0..20000 sockets")
    if held:
        flags.extend(["--ulimit", "nofile=131072:131072", "-e", f"MARMOT_HELD_TCP={held}"])
    if os.getenv("MARMOT_MEMBERS") == "1":
        clients = int(os.getenv("MARMOT_MEMBER_CLIENTS", "16"))
        if not 1 <= clients <= 64:
            raise SystemExit("MARMOT_MEMBER_CLIENTS must be between 1 and 64")
        flags.extend(["-e", f"MARMOT_MEMBER_CLIENTS={clients}"])
    docker("network", "create", "--internal", *(["--ipv6"] if devices else []), name)
    try:
        docker("volume", "create", name)
        env = []
        members = os.getenv("MARMOT_MEMBERS") == "1"
        sides = ["left", "right"] + (["extra"] if members else [])
        for side in sides:
            host = name + "-" + side
            docker("run", "-d", "--pull=never", "--network", name, "--name", host,
                   *flags, "-v", name + ":/qa", *scripts, "marmot-vm", "sleep", "1800")
            created.append(host)
            ip = docker("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}",
                        host, capture=True).stdout.strip()
            if devices:
                ip6 = docker("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.GlobalIPv6Address}}{{end}}",
                             host, capture=True).stdout.strip()
                env.extend(["-e", "IP6_" + side.upper() + "=" + ip6])
            env.extend(["-e", "LAB_" + side.upper() + "=" + ip])
        if devices:
            docker("exec", left, "touch", "/qa/devices")
        if members:
            docker("exec", left, "touch", "/qa/members")
        build_fixtures(name, ["run", "--pull=never", "--rm", "--network", "none", *scripts], env)
        docker("exec", left, "sh", "-ec",
               "touch /qa/guest-only; cp /scripts/generation_probe.py /qa/flow.py; mkdir /qa/opt /qa/state")
        for host in created:
            docker("exec", host, "sh", "-ec", "mkdir -p /var/lib/private; "
                   "for s in left right extra; do ln -s /qa/opt/$s /opt/marmot-$s; "
                   "ln -s /qa/state/$s /var/lib/private/marmot-$s; done")
        for side in sides[1:]:
            echo = "/scripts/fleet_capacity.py" if held else "/qa/flow.py"
            docker("exec", "-d", name + "-" + side, "python3", "-B", echo, "server")
            docker("exec", "-d", name + "-" + side, "python3", "-B", "/scripts/fleet_side.py", side, *sys.argv[1:])
        docker("exec", left, "python3", "-u", "-B", "/scripts/fleet_side.py", "left", *sys.argv[1:], timeout=1750)
    finally:
        for host in created:
            subprocess.run(["docker", "rm", "-f", host], check=False)
        docker("volume", "rm", name)
        docker("network", "rm", name)


if __name__ == "__main__":
    main()
