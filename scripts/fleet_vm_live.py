"""Exercise real supervisor commands in the disposable systemd guest only."""
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import time

assert Path("/qa/guest-only").exists()
mode = sys.argv[1]
sides = ("right", "left")
state = {side: Path("/var/lib/private/marmot-" + side) for side in sides}
release = Path("/tmp/release")
release.unlink(missing_ok=True)
log = Path("/tmp/flow")


def snapshot(path):
    with socket.socket(socket.AF_UNIX) as c:
        c.settimeout(6)
        c.connect(str(path))
        with c.makefile() as f:
            return json.load(f)


def run(side, action, token):
    return subprocess.run(["/qa/marmot", "generation", str(state[side]), action, token],
                          cwd="/opt/marmot-" + side, timeout=85,
                          stderr=subprocess.PIPE, capture_output=False, stdout=subprocess.PIPE)


def upgrade(slot):
    token = secrets.token_hex(13)
    for side in sides:
        root = Path("/opt/marmot-" + side)
        os.link("/qa/candidate", root / ("candidate-" + token))
        bundle = root / ("next-" + token)
        bundle.mkdir(mode=0o700)
        archive = Path("/qa/fixtures") / mode / side / (str(slot) + ".tar")
        subprocess.run(["tar", "-xf", archive, "-C", bundle], check=True)
        assert run(side, "stage", token).returncode == 0, (side, "stage", slot)
    for side in sides:
        for _ in range(24):
            if run(side, "check", token).returncode == 0:
                break
            time.sleep(.5)
        else:
            raise RuntimeError((side, "check", slot))
    for action in ("switch", "finish"):
        for side in sides:
            result = run(side, action, token)
            assert result.returncode == 0, (side, action, slot, result.stderr, log.read_text()[-300:])
    time.sleep(2)
    assert flow.poll() is None, log.read_text()[-500:]
    totals = snapshot(state["left"] / ".totals")
    assert totals["Ports"][0]["ActiveTCP"] and totals["Ports"][0]["ActiveUDP"]
    streams = [s["Streams"] for p in totals["Peers"] for s in p["Sessions"] or []]
    assert sum(streams) >= 2, (streams, totals["Ports"], log.read_text()[-300:])
    assert len(totals["Peers"][0]["Sessions"]) >= 2
    assert int(run("left", "slots", token).stdout.split(b":")[1]) & (1 << slot)
    return totals["Peers"][0]["BytesSent"]


with log.open("w") as out:
    flow = subprocess.Popen([sys.executable, "/qa/flow.py", "127.0.0.1"], stdout=out,
                            stderr=subprocess.STDOUT, env=dict(os.environ, PROBE_TIMEOUT="15"))
try:
    for _ in range(100):
        if flow.poll() is not None:
            raise RuntimeError(log.read_text())
        if log.stat().st_size:
            break
        time.sleep(.2)
    else:
        raise RuntimeError("no initial traffic")
    sent = upgrade(1)
    if mode == "tcp+udp":
        assert upgrade(2) > sent
        print("QA REPEAT PASS", flush=True)
    release.touch()
    assert flow.wait(timeout=20) == 0, log.read_text()[-500:]
    print("QA LIVE", mode, log.read_text().splitlines()[-1], flush=True)
finally:
    if flow.poll() is None:
        flow.kill()
        flow.wait()
