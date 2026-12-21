"""Exercise live member changes in isolated containers or a systemd guest."""
from pathlib import Path
import json
import os
import secrets
import socket
import subprocess
import sys
import time
from fleet_pressure import Pressure, exchange

assert Path("/qa/guest-only").exists()
mode = sys.argv[1]
sides = ("right", "left", "extra")
state = {s: Path("/var/lib/private/marmot-" + s) for s in sides}


def cpu_pressure():
    # Linux PSI "some": wall time when runnable work waited for CPU.
    # Only the disposable VM owns the whole guest scheduling domain.
    try:
        path = "/sys/fs/cgroup/cpu.pressure" if stem else "/proc/pressure/cpu"
        line = Path(path).read_text().splitlines()[0]
        return time.monotonic_ns(), int(line.split("total=")[1])
    except (OSError, ValueError, IndexError):
        return None


def snapshot(side):
    with socket.socket(socket.AF_UNIX) as c:
        c.settimeout(10)
        c.connect(str(state[side] / ".totals"))
        with c.makefile() as f:
            return json.load(f)


stem = Path(sys.argv[2]) if len(sys.argv) > 2 else None


def pid(side):
    if stem:
        # The supervisor control socket is bound once per process.
        return (state[side] / ".generation").stat().st_ino
    return int(subprocess.check_output(["systemctl", "show", "-p", "MainPID", "--value", "marmot-"+side]))


def call(side, action, token):
    return subprocess.run(["nice", "-n", "10", "/qa/marmot", "generation", str(state[side]), action, token],
                          env=dict(os.environ, GOMAXPROCS="1"),
                          cwd="/opt/marmot-"+side, timeout=85, capture_output=True)


def change(step, retained):
    token = secrets.token_hex(13)
    for side in retained:
        root = Path("/opt/marmot-"+side)
        os.link("/qa/marmot", root / ("candidate-"+token))
        bundle = root / ("next-"+token)
        bundle.mkdir(mode=0o700)
        archive = Path("/qa/fixtures") / mode / side / f"{step}.tar"
        subprocess.run(["tar", "-xf", archive, "-C", bundle], check=True)
        result = call(side, "members", token)
        assert not result.returncode, (side, "members", step, result.stderr)
    if step == 1:
        if stem:
            stem.with_suffix(".start").touch()
            for _ in range(300):
                if (state["extra"] / ".generation").exists():
                    break
                time.sleep(.1)
        else:
            subprocess.run(["systemctl", "start", "marmot-extra"], check=True, timeout=75)
        pids["extra"] = pid("extra")
    for side in retained:
        for _ in range(40):
            if call(side, "check", token).returncode == 0:
                break
            time.sleep(.5)
        else:
            raise TimeoutError((step, side, "check"))
    for action in ("switch", "finish"):
        for side in retained:
            assert not call(side, action, token).returncode, (step, side, action)
    if step == 2:
        assert not call("right", "pause-members", first).returncode
        assert call("right", "idle", first).returncode != 0, "active exit released"
        assert snapshot("right")["Forwarder"]["Active"] > 0, "old streams lost"
    load.progress()
    assert all(value and pid(s) == value for s, value in pids.items())
    print("QA CHANGE", mode, step, sum(load.rounds), flush=True)
    return token


pids = {s: pid(s) for s in ("right", "left")}
clients = int(os.getenv("MARMOT_MEMBER_CLIENTS", "16"))
assert 1 <= clients <= 64
held = None
if int(os.getenv("MARMOT_HELD_TCP", "0")):
    from fleet_capacity import HeldTCP
    held = HeldTCP(int(os.environ["MARMOT_HELD_TCP"]), emulated=not stem)
    held.burst("before")
initial = cpu_pressure()
load = Pressure(clients)
try:
    load.progress()
    first = change(1, ("right", "left"))
    change(2, ("extra", "left"))
    before = snapshot("extra")["Forwarder"]["BytesIn"]
    with socket.create_connection(("127.0.0.1", 25000), 12) as tcp, socket.socket(type=socket.SOCK_DGRAM) as udp:
        udp.connect(("127.0.0.1", 25000))
        udp.settimeout(12)
        exchange(tcp, 16384)
        exchange(udp, 512)
    load.progress()
    assert snapshot("extra")["Forwarder"]["BytesIn"] > before, "new exit unused"
    if held and stem:
        held.burst("after")
except BaseException:
    load.finish(report=False)
    raise
else:
    load.finish()
    if held and not stem:
        held.burst("after")
finally:
    final = cpu_pressure() if initial else None
    if held:
        held.close()
    if initial and final and final[0] > initial[0]:
        pct = 100_000 * (final[1] - initial[1]) / (final[0] - initial[0])
        scope = "INGRESS CGROUP" if stem else "CPU"
        print("QA", scope, "WAIT PCT", mode, round(pct, 1), flush=True)
