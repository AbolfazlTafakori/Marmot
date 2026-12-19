"""Build or test Marmot with the pinned Xray engine. Run inside Linux."""
import hashlib
import shutil
from pathlib import Path
import subprocess
import sys
import tempfile

root = Path(__file__).resolve().parents[1] / "backend"
digest = "d316c4cdd6bac9d9a16e180de3975db6c8338498207613f545fad4269f4b41b6"


def patched(source):
    # Both directions share the filter and detection state. Serialize only
    # state processing, never socket I/O. Re-audit on any upstream change.
    if hashlib.sha256(source).hexdigest() != digest:
        raise ValueError("unexpected Xray proxy source, review Vision synchronization")
    result = source.decode()
    for before, after in [
        ("import (", 'import (\n\t"sync"'),
        ("type TrafficState struct {", "const MarmotFilterSynchronized = true\n\ntype TrafficState struct {\n\tmarmotFilter sync.Mutex"),
        ("if *withinPaddingBuffers ||", "w.trafficState.marmotFilter.Lock()\n\tif *withinPaddingBuffers ||"),
        ("XtlsFilterTls(buffer, w.trafficState, w.ctx)\n\t}", "XtlsFilterTls(buffer, w.trafficState, w.ctx)\n\t}\n\tw.trafficState.marmotFilter.Unlock()"),
        ("if w.trafficState.NumberOfPacketToFilter > 0 {\n\t\tXtlsFilterTls(mb,", "w.trafficState.marmotFilter.Lock()\n\tif w.trafficState.NumberOfPacketToFilter > 0 {\n\t\tXtlsFilterTls(mb,"),
        ("if err := w.Writer.WriteMultiBuffer(mb);", "w.trafficState.marmotFilter.Unlock()\n\tif err := w.Writer.WriteMultiBuffer(mb);"),
    ]:
        if result.count(before) != 1:
            raise ValueError("unexpected Vision implementation: " + before)
        result = result.replace(before, after)
    return result


def main():
    if len(sys.argv) < 2 or sys.argv[1] not in ("build", "test", "vet"):
        raise SystemExit("use build, test or vet followed by Go flags and packages")
    location = subprocess.check_output(
        ["go", "list", "-f", "{{.Dir}}", "github.com/xtls/xray-core/proxy"],
        cwd=root, text=True).strip()
    original = Path(location) / "proxy.go"
    with tempfile.TemporaryDirectory() as tmp:
        engine = Path(tmp) / "engine"
        shutil.copytree(original.parent.parent, engine)
        replacement = engine / "proxy" / "proxy.go"
        replacement.chmod(0o600)
        replacement.write_bytes(patched(original.read_bytes()).encode())
        mod = Path(tmp) / "embedded.mod"
        mod.write_bytes((root / "go.mod").read_bytes())
        shutil.copyfile(root / "go.sum", mod.with_suffix(".sum"))
        subprocess.run(["go", "mod", "edit", "-modfile=" + str(mod),
                        "-replace=github.com/xtls/xray-core=" + str(engine)], cwd=root, check=True)
        return subprocess.call(["go", sys.argv[1], "-modfile=" + str(mod),
                                "-tags=xray", *sys.argv[2:]], cwd=root)


if __name__ == "__main__":
    sys.exit(main())
