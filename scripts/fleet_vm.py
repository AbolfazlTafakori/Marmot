"""Launch a disposable, offline Linux guest and check each real systemd pair.
Build the builder first with docker build -f scripts/fleet-vm.Dockerfile -t marmot-vm scripts.
Requires local golang:1.27 and populated Go dependency cache (marmot-gomod).
"""
from pathlib import Path
from concurrent.futures import ThreadPoolExecutor
import os
import tempfile
import zipfile
import subprocess
import sys
import uuid

root = Path(__file__).resolve().parents[1]


def docker(*args, capture=False, timeout=600):
    return subprocess.run(["docker", *args], check=True, timeout=timeout, text=True,
                          stdout=subprocess.PIPE if capture else None)


def revision(ref):
    return subprocess.check_output(["git", "rev-parse", "--verify", "--end-of-options",
                                    ref + "^{commit}"], cwd=root, text=True).strip()


def build_fixtures(name, base, env=()):
    docker(*base, *env, "-e", "MEMBERS=" + os.getenv("MARMOT_MEMBERS", "0"),
           "-v", str(root / "backend") + ":/backend:ro", "-w", "/backend",
           "-v", "marmot-gomod:/go/pkg/mod", "-v", "marmot-gobuild-cache:/root/.cache/go-build",
           "-v", name + ":/out", "-e", "BASE_REF=" + os.getenv("MARMOT_BASE_REF", ""), "-e", "CGO_ENABLED=0", "-e", "GOTOOLCHAIN=local",
           "-e", "GOPROXY=off", "-e", "CANDIDATE=" + revision("HEAD"), "golang:1.27", "sh", "-ec",
           """echo '{"Replace":{"/backend/internal/provision/vm_test.go":"/scripts/fleet_vm_test.go.txt"}}' >/tmp/overlay.json
go test -count=1 -overlay=/tmp/overlay.json -run ^TestVMFixtures$ ./internal/provision
if [ -z "$BASE_REF" ]; then python3 -B /scripts/embedded_xray.py build -o /out/marmot ./cmd/marmot; fi
python3 -B /scripts/embedded_xray.py build -ldflags "-X main.version=$CANDIDATE" -o /out/candidate ./cmd/marmot""")
    if not os.getenv("MARMOT_BASE_REF"):
        return
    old, new = revision(os.environ["MARMOT_BASE_REF"]), revision("HEAD")
    if old == new:
        raise ValueError("choose a distinct base revision")
    subprocess.run(["git", "diff", "--exit-code", "HEAD", "--", "backend"], cwd=root, check=True)
    print("QA VERSIONS", old, new, flush=True)
    with tempfile.TemporaryDirectory() as tmp:
        archive = Path(tmp) / "base.zip"
        subprocess.run(["git", "archive", "--format=zip", "-o", str(archive), old,
                        "backend", "scripts/embedded_xray.py"], cwd=root, check=True)
        with zipfile.ZipFile(archive) as source:
            source.extractall(tmp)
        docker(*base, "-v", tmp + ":/old:ro", "-w", "/old/backend", "-v", name + ":/out",
               "-v", "marmot-gomod:/go/pkg/mod", "-v", "marmot-gobuild-cache:/root/.cache/go-build",
               "-e", "CGO_ENABLED=0", "-e", "GOTOOLCHAIN=local", "-e", "GOPROXY=off",
               "golang:1.27", "sh", "-ec",
               'python3 -B /old/scripts/embedded_xray.py build -ldflags "-X main.version=' +
               old + '" -o /out/marmot ./cmd/marmot; sha256sum /out/marmot /out/candidate')


def verified_batch(lines, batch, held):
    """Require the requested count and both probes inside each successful run."""
    pending = iter(batch)
    mode = None
    phases = []
    for line in lines:
        if line.startswith(("QA FAIL", "QA FLOW FAILURE")):
            return False
        if line.startswith("QA START "):
            if mode is not None or line[9:] != (mode := next(pending, None)):
                return False
            phases = []
        elif held and line.startswith("QA ESTABLISHED "):
            if not line.startswith(f"QA ESTABLISHED {held} "):
                return False
            phases.append("open")
        elif held and line.startswith("QA HELD WINDOW "):
            parts = line.split()
            if len(parts) != 11 or parts[3:5] != ["24", "MS"] or parts[6] != str(held):
                return False
            phases.append(parts[5])
        elif line.startswith("QA PASS "):
            if mode is None or line != f"QA PASS {mode}":
                return False
            if held and phases != ["open", "before", "after"]:
                return False
            mode = None
    return mode is None and next(pending, None) is None and "QA-DONE" in lines


def main():
    members = os.getenv("MARMOT_MEMBERS") == "1"
    held = int(os.getenv("MARMOT_HELD_TCP", "0"))
    if not 0 <= held <= 20000 or (held and not members):
        raise SystemExit("MARMOT_HELD_TCP requires membership mode and 0..20000 sockets")
    clients = int(os.getenv("MARMOT_MEMBER_CLIENTS", "16"))
    if members and not 1 <= clients <= 64:
        raise SystemExit("choose between 1 and 64 clients")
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
                run = docker(*base, "--name", guest, "-e", f"MARMOT_MEMBER_CLIENTS={clients}",
                             "-e", f"MEMBERS={int(members)}", "-e", f"MARMOT_HELD_TCP={held}",
                             "--memory=6600m" if held else "--memory=3500m",
                             "--cpus=5" if held else "--cpus=3",
                             "-v", str(root / "backend") + ":/project:ro", "-v", name + ":/build:ro",
                             "-w", "/", "marmot-vm", "sh", "/scripts/fleet_vm_boot.sh",
                             *batch, capture=True, timeout=11000 if held else 3700)
                print(run.stdout, flush=True)
                lines = run.stdout.splitlines()
                return (verified_batch(lines, batch, held) and
                        (members or "tcp+udp" not in batch or {"QA RESTART PASS", "QA REPEAT PASS"} <= set(lines)))
            finally:
                subprocess.run(["docker", "rm", "-f", guest], stderr=subprocess.DEVNULL, check=False)

        default_jobs = "1" if held else "2"
        parallel = min(max(1, int(os.getenv("MARMOT_VM_JOBS", default_jobs))), 4, len(modes))
        with ThreadPoolExecutor(parallel) as pool:
            if not all(list(pool.map(boot, range(parallel)))):
                raise SystemExit("VM tests incomplete")
    finally:
        docker("volume", "rm", name)


if __name__ == "__main__":
    main()
