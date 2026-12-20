"""Launch a disposable, offline Linux guest and check each real systemd pair.
Build the builder first with docker build -f scripts/fleet-vm.Dockerfile -t marmot-vm scripts.
Requires local golang:1.27 and populated Go dependency cache (marmot-gomod).
"""
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor
import os
import subprocess
import sys
import uuid

root = Path(__file__).resolve().parents[1]


def docker(*args, capture=False, timeout=600):
    return subprocess.run(["docker", *args], check=True, timeout=timeout, text=True,
                          stdout=subprocess.PIPE if capture else None)


def build_fixtures(name, base, env=()):
    docker(*base, *env, "-v", str(root / "backend") + ":/backend:ro", "-w", "/backend",
           "-v", "marmot-gomod:/go/pkg/mod", "-v", "marmot-gobuild-cache:/root/.cache/go-build",
           "-v", name + ":/out", "-e", "CGO_ENABLED=0", "-e", "GOTOOLCHAIN=local",
           "-e", "GOPROXY=off", "golang:1.27", "sh", "-ec",
           """echo '{"Replace":{"/backend/internal/provision/vm_test.go":"/scripts/fleet_vm_test.go.txt"}}' >/tmp/overlay.json
go test -count=1 -overlay=/tmp/overlay.json -run ^TestVMFixtures$ ./internal/provision
python3 -B /scripts/embedded_xray.py build -o /out/marmot ./cmd/marmot
python3 -B /scripts/embedded_xray.py build -ldflags "-X main.version=next" -o /out/candidate ./cmd/marmot""")


def main():
    name = "marmot-vm-" + uuid.uuid4().hex[:12]
    base = ["run", "--pull=never", "--rm", "--network", "none",
            "-v", str(root / "scripts") + ":/scripts:ro"]
    docker("volume", "create", name)
    try:
        build_fixtures(name, base)
        catalog = docker(*base, "-v", name + ":/build:ro", "marmot-vm",
                         "cat", "/build/modes", capture=True).stdout.split()
        modes = sys.argv[1:] or catalog
        if not modes or set(modes) - set(catalog):
            raise SystemExit("unknown mode")
        print("Testing", len(modes), modes, flush=True)

        def boot(index):
            guest = name + "-" + str(index)
            batch = modes[index::parallel]
            try:
                run = docker(*base, "--name", guest, "--memory=3500m", "--cpus=3",
                             "-v", str(root / "backend") + ":/project:ro", "-v", name + ":/build:ro",
                             "-w", "/", "marmot-vm", "sh", "/scripts/fleet_vm_boot.sh",
                             *batch, capture=True, timeout=3700)
                print(run.stdout, flush=True)
                lines = run.stdout.splitlines()
                return ("QA-DONE" in lines and
                        ("tcp+udp" not in batch or {"QA RESTART PASS", "QA REPEAT PASS"} <= set(lines)) and
                        all("QA PASS " + mode in lines for mode in batch))
            finally:
                subprocess.run(["docker", "rm", "-f", guest], stderr=subprocess.DEVNULL, check=False)

        parallel = min(max(1, int(os.getenv("MARMOT_VM_JOBS", "2"))), 4, len(modes))
        with ThreadPoolExecutor(parallel) as pool:
            if not all(list(pool.map(boot, range(parallel)))):
                raise SystemExit("VM tests incomplete")
    finally:
        docker("volume", "rm", name)


if __name__ == "__main__":
    main()
