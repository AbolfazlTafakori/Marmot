"""Exercise real supervisor commands in an isolated guest or container."""
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import time
from fleet_pressure import Pressure, exchange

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


def inventory(side, token):
    output = subprocess.check_output(["/qa/candidate", "generation", str(state[side]),
                                      "inventory", token], timeout=15)
    version, bits = output.strip().split(b":")
    assert version in (b"live", b"v2")
    return version, int(bits, 16 if version == b"v2" else 10)


def upgrade(slot):
    token = secrets.token_hex(13)
    for side in sides:
        root = Path("/opt/marmot-" + side)
        os.link("/qa/candidate", root / ("candidate-" + token))
        bundle = root / ("next-" + token)
        bundle.mkdir(mode=0o700)
        archive = Path("/qa/fixtures") / ("tcp+udp" if mode == "multi" else mode) / side / (str(slot) + ".tar")
        subprocess.run(["tar", "-xf", archive, "-C", bundle], check=True)
        if mode == "multi":
            fleet_multi.expand(bundle / "node.toml")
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
    if slot == 1:
        for side in sides:
            versions = {snapshot(path)["Version"] for path in state[side].glob(".plane-*/.meter")}
            assert len(versions) == 2, (side, versions)
            print("QA WORKERS", side, *sorted(versions), flush=True)
    totals = snapshot(state["left"] / ".totals")
    assert totals["Ports"][0]["ActiveTCP"] and totals["Ports"][0]["ActiveUDP"]
    streams = [s["Streams"] for p in totals["Peers"] for s in p["Sessions"] or []]
    assert sum(streams) >= 2, (streams, totals["Ports"], log.read_text()[-300:])
    assert len(totals["Peers"][0]["Sessions"]) >= 2
    for side in sides:
        assert inventory(side, token)[1] & (1 << slot)
    load.progress()
    return totals["Peers"][0]["BytesSent"]


with log.open("w") as out:
    flow = subprocess.Popen([sys.executable, "/qa/flow.py", "127.0.0.1"], stdout=out,
                            stderr=subprocess.STDOUT, env=dict(os.environ, PROBE_TIMEOUT="15"))
load = None
pins = []
try:
    for _ in range(100):
        if flow.poll() is not None:
            raise RuntimeError(log.read_text())
        if log.stat().st_size:
            break
        time.sleep(.2)
    else:
        raise RuntimeError("no initial traffic")
    container = Path("/scripts/fleet_side.py").exists()
    load = Pressure(16 if container else 2)
    load.progress()
    if mode == "multi":
        import fleet_multi
        fleet_multi.probe(pins)
    sent = upgrade(1)
    if mode == "multi":
        fleet_multi.probe(pins)
        fleet_multi.check(snapshot(state["left"] / ".totals"))
    if mode == "tcp+udp":
        token = "A" * 26
        extended = inventory("left", token)[0] == b"v2"
        for slot in range(2, 6 if extended and container else 3):
            pins.append(socket.create_connection(("127.0.0.1", 25000), 12))
            for client in pins:
                exchange(client, 1024)
            current = upgrade(slot)
            assert current > sent
            sent = current
            for client in pins:
                exchange(client, 1024)
            for side in sides:
                assert inventory(side, token)[1] == (1 << (slot + 1)) - 1
            print("QA PINNED", slot + 1, flush=True)
        print("QA REPEAT PASS", flush=True)
    load.progress()
    release.touch()
    assert flow.wait(timeout=20) == 0, log.read_text()[-500:]
    load.finish()
    load = None
    print("QA LIVE", mode, log.read_text().splitlines()[-1], flush=True)
finally:
    if flow.poll() is None:
        flow.kill()
        flow.wait()
    for client in pins:
        client.close()
    if load is not None:
        load.finish(report=False)
