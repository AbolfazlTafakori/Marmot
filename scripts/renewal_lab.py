"""Exercise the actual renewal loop using a temporary, test-only Go overlay."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile


def main():
    root = Path(__file__).resolve().parents[1]
    image = sys.argv[1] if len(sys.argv) > 1 else "marmot-ssh-lab"
    with tempfile.TemporaryDirectory() as work:
        tmp = Path(work)
        replacements = {}
        for file, old, new in [
            ("internal/provision/material.go", "now.AddDate(2, 0, 0)", "labExpiry(now)"),
            ("internal/api/renew.go", "time.NewTimer(2 * reportPeriod)", "time.NewTimer(95 * time.Second)"),
        ]:
            source = (root / "backend" / file).read_text(encoding="utf-8")
            if source.count(old) != 1:
                raise RuntimeError("Review renewal fixture for " + file)
            if file.endswith("material.go"):
                source = source.replace('import (', 'import (\n "os"', 1)
                source += """
func labExpiry(now time.Time) time.Time {
    if _,err:=os.Stat("/tmp/normal-lifetime");err==nil{return now.AddDate(2,0,0)}
    return now.AddDate(0,0,15)
}
"""
            target = tmp / Path(file).name
            target.write_bytes(source.replace(old, new).encode())
            replacements["/src/" + file] = "/out/" + target.name
        (tmp / "overlay.json").write_bytes(json.dumps({"Replace": replacements}).encode())
        subprocess.run([
            "docker", "run", "--pull=never", "--rm", "--network", "none",
            "-v", str(root / "backend") + ":/src:ro", "-w", "/src",
            "-v", "marmot-gomod:/go/pkg/mod", "-v", "marmot-gobuild-cache:/root/.cache/go-build",
            "-v", work + ":/out", "-e", "CGO_ENABLED=0", "-e", "GOTOOLCHAIN=local",
            "-e", "GOPROXY=off", "golang:1.27", "go", "build", "-overlay=/out/overlay.json",
            "-o", "/out/short", "./cmd/marmot",
        ], check=True)
        subprocess.run([sys.executable, "-B", str(root / "scripts/bootstrap_lab.py"),
                        str(tmp / "short"), image, "https", "renew", "live", "normal-lifetime"], check=True)


if __name__ == "__main__":
    main()
