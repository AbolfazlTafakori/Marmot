"""Inside the two disposable containers created by fleet_containers.py."""
import os
from pathlib import Path
import shutil
import subprocess
import sys
import time

base = Path("/qa")
assert (base / "guest-only").exists()
side = sys.argv[1]
catalog = (base / "user-modes").read_text().split()
modes = sys.argv[2:] or catalog
assert set(modes) <= set(catalog) | {"multi"}
root, state = base / "opt" / side, base / "state" / side
failed = []
for number, mode in enumerate(modes):
    stem = base / str(number)
    # Wait until the previous listener has exited. Redialling an old
    # listener on the same port would attach to a retiring generation.
    if side == "left":
        for _ in range(250):
            if stem.with_suffix(".ready").exists():
                break
            time.sleep(.1)
        else:
            raise TimeoutError("peer setup failed")
    for folder in (state, root):
        if folder.exists():
            shutil.rmtree(folder)
        folder.mkdir(mode=0o700)
    fixture = base / "fixtures" / ("tcp+udp" if mode == "multi" else mode) / side
    os.link(base / "marmot", root / "marmot")
    (root / "current").write_text("A" * 26)
    for src in ("identity.key", "node.toml"):
        shutil.copy(fixture / src, state)
    if mode == "multi":
        import fleet_multi
        fleet_multi.expand(state / "node.toml")
    units = ""
    if (fixture / "assets.tar").exists():
        shutil.copy(fixture / "assets.tar", state)
        units = subprocess.check_output(["tar", "-xOf", "assets.tar", "units"], cwd=state,
                                        stderr=subprocess.DEVNULL, text=True) if mode in (
                                            "vision", "xhttp", "shabdiz-tcp", "shabdiz-udp") else ""
    env = dict(os.environ, MARMOT_GENERATION="supervise", MARMOT_FLEET_PROFILES="1",
               MARMOT_NATIVE_UNITS=units, MARMOT_MANAGED_UNITS=units)
    with (base / (side + ".log")).open("w") as log:
        proc = subprocess.Popen([str(root / "marmot"), "run", "-config", "node.toml"],
                                cwd=state, env=env, stderr=log)
        try:
            if side == "right":
                stem.with_suffix(".ready").touch()
                for _ in range(900):
                    if stem.with_suffix(".done").exists():
                        break
                    time.sleep(.2)
            else:
                print("QA START", mode, flush=True)
                subprocess.run(["python3", "/scripts/fleet_vm_probe.py", "client"], timeout=35, check=True)
                subprocess.run(["python3", "/scripts/fleet_vm_live.py", mode], timeout=110, check=True)
                print("QA PASS", mode, flush=True)
        except (subprocess.SubprocessError, OSError) as exc:
            print("QA FAIL", mode, exc, flush=True)
            failed.append(mode)
            for s in ("left", "right"):
                print((base / (s + ".log")).read_text()[-1300:], flush=True)
        finally:
            proc.terminate()
            proc.wait(timeout=20)
            if side == "left":
                stem.with_suffix(".done").touch()
if failed:
    raise SystemExit("Failed: " + str(failed))
