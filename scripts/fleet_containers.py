"""Exercise all unprivileged fleet modes on an isolated Linux Docker bridge."""
import subprocess
import sys
import uuid
from fleet_vm import build_fixtures, docker, root


def main():
    name = "marmot-flow-" + uuid.uuid4().hex[:12]
    scripts = ["-v", str(root / "scripts") + ":/scripts:ro"]
    left, right = name + "-left", name + "-right"
    created = []
    docker("network", "create", "--internal", name)
    try:
        docker("volume", "create", name)
        env = []
        for side, host in [("left", left), ("right", right)]:
            docker("run", "-d", "--pull=never", "--network", name, "--name", host,
                   "-v", name + ":/qa", *scripts, "marmot-vm", "sleep", "1800")
            created.append(host)
            ip = docker("inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}",
                        host, capture=True).stdout.strip()
            env.extend(["-e", "LAB_" + side.upper() + "=" + ip])
        build_fixtures(name, ["run", "--pull=never", "--rm", "--network", "none", *scripts], env)
        docker("exec", left, "sh", "-ec",
               "touch /qa/guest-only; cp /scripts/generation_probe.py /qa/flow.py; mkdir /qa/opt /qa/state")
        for host in created:
            docker("exec", host, "sh", "-ec", "mkdir -p /var/lib/private; "
                   "for s in left right; do ln -s /qa/opt/$s /opt/marmot-$s; "
                   "ln -s /qa/state/$s /var/lib/private/marmot-$s; done")
        docker("exec", "-d", right, "python3", "/qa/flow.py", "server")
        docker("exec", "-d", right, "python3", "-B", "/scripts/fleet_side.py", "right", *sys.argv[1:])
        docker("exec", left, "python3", "-u", "-B", "/scripts/fleet_side.py", "left", *sys.argv[1:], timeout=1750)
    finally:
        for host in created:
            subprocess.run(["docker", "rm", "-f", host], check=False)
        docker("volume", "rm", name)
        docker("network", "rm", name)


if __name__ == "__main__":
    main()
