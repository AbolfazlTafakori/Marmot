"""Launch a disposable, offline Linux guest and check each real systemd pair.
Build the builder first with docker build -f scripts/fleet-vm.Dockerfile -t marmot-vm scripts.
Requires local golang:1.27 and populated Go dependency cache (marmot-gomod).
"""
from pathlib import Path
import subprocess
import uuid

root = Path(__file__).resolve().parents[1]
modes = "tcp+udp gre ip6gre xgre ipip sit fou-gre gue-ipip tun direct-tls direct-masque awg openvpn-udp openvpn-tcp".split()


def docker(*args, capture=False, timeout=600):
    return subprocess.run(["docker", *args], check=True, timeout=timeout, text=True,
                          stdout=subprocess.PIPE if capture else None)


def main():
    name = "marmot-vm-" + uuid.uuid4().hex[:12]
    base = ["run", "--pull=never", "--rm", "--network", "none",
            "-v", str(root / "scripts") + ":/scripts:ro"]
    docker("volume", "create", name)
    try:
        docker(*base, "-v", str(root / "backend") + ":/src:ro", "-w", "/src",
               "-v", "marmot-gomod:/go/pkg/mod", "-v", "marmot-gobuild-cache:/root/.cache/go-build",
               "-v", name + ":/out", "-e", "CGO_ENABLED=0", "-e", "GOTOOLCHAIN=local",
               "-e", "GOPROXY=off", "golang:1.27", "sh", "-ec",
               """echo '{"Replace":{"/src/internal/provision/vm_test.go":"/scripts/fleet_vm_test.go.txt"}}' >/tmp/overlay.json
go test -count=1 -overlay=/tmp/overlay.json -run ^TestVMFixtures$ ./internal/provision
go build -o /out/marmot ./cmd/marmot""")
        run = docker(*base, "--name", name, "--memory=3500m", "--cpus=3",
                     "-v", str(root / "backend") + ":/project:ro", "-v", name + ":/build:ro",
                     "-w", "/", "marmot-vm", "sh", "/scripts/fleet_vm_boot.sh",
                     *modes, capture=True, timeout=3000)
        print(run.stdout)
        if "QA-DONE" not in run.stdout or "QA RESTART PASS" not in run.stdout or any(
                "QA PASS " + mode not in run.stdout.splitlines() for mode in modes):
            raise SystemExit("VM tests incomplete")
    finally:
        subprocess.run(["docker", "rm", "-f", name], stderr=subprocess.DEVNULL, check=False)
        docker("volume", "rm", name)


if __name__ == "__main__":
    main()
