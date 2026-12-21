"""Isolated failover lab. Mount a Linux Marmot binary as /lab/marmot in
python:3.12-slim with --network none and an empty writable working directory.
No host ports, administrative credentials or network privileges are needed.
Set CLIENTS to vary concurrency, PAUSE_BACKUP=1 to test an unresponsive
standby, and MAX_P95_MS to enforce a local recovery budget.
"""
import asyncio
import json
import os
from pathlib import Path
import signal
import subprocess
import time

BINARY = "/lab/marmot"
NAMES = ["entry", "primary", "backup"]
CLIENTS = int(os.getenv("CLIENTS", "96"))
DEADLINE = 4
PAYLOAD = 4096
TRANSPORTS = os.getenv("TRANSPORTS", "tcp,udp").split(",")
assert 1 <= len(TRANSPORTS) <= 8 and all(t in ("tcp", "udp", "tls", "ws", "grpc", "quic", "kcp") for t in TRANSPORTS)


def configure():
    keys = [subprocess.check_output([BINARY, "keygen", "-out", f"{i}.key"],
                                    text=True).strip() for i in range(3)]
    for i, name in enumerate(NAMES):
        s = f"""schema_version = 2
[node]
id = "{name}"
role = "hybrid"
identity_key_file = "{i}.key"
[api]
listen = "127.0.0.1:{19000+i}"
data_dir = "db{i}"
[panel_integration]
target_host = "127.0.0.{i+1}"
preserve_client_ip = "none"
[session]
version = 2
probe_interval = "500ms"
"""
        members = ""
        if i:
            for j, t in enumerate(TRANSPORTS):
                s += f'[[transport_listen]]\ntransport = "{t}"\nport = {24000+i*10+j}\n'
        for k in ([0] if i else [1, 2]):
            s += f'[[peers]]\nid = "{NAMES[k]}"\npublic_key = "{keys[k]}"\n'
            if not i:
                s += 'ipv4_pool = ["127.0.0.1"]\n'
                for j, t in enumerate(TRANSPORTS):
                    s += f'[[peers.endpoints]]\ntransport = "{t}"\nports = [{24000+k*10+j}]\n'
            members += f"""[[tunnels.members]]
peer_id = "{NAMES[k]}"
role = "{'entry' if i else 'exit'}"
priority = {k+1}
"""
        s += f"""[[tunnels]]
id = "ha"
mode = "relay"
[tunnels.policy]
routing = "standby"
target_active_lanes = 2
max_total_lanes = 2
{members}
[[tunnels.services]]
id = "echo"
kind = "port"
port = {25000+i}
target_port = 26000
protocols = ["tcp"]
"""
        Path(f"{i}.toml").write_text(s)


async def echo(reader, writer):
    try:
        writer.write(bytes([int(writer.get_extra_info("sockname")[0][-1])-1]))
        while data := await reader.read(65536):
            writer.write(data)
            await writer.drain()
    except OSError:
        pass
    finally:
        writer.close()


async def connect():
    r, w = await asyncio.open_connection("127.0.0.1", 25000)
    try:
        tag = await r.readexactly(1)
        return tag[0], r, w
    except BaseException:
        w.close()
        raise


async def run():
    servers = [await asyncio.start_server(echo, f"127.0.0.{i}", 26000, backlog=max(512, 2*CLIENTS)) for i in (2, 3)]
    await asyncio.sleep(2)
    counts = [0]*CLIENTS
    initial = [None]*CLIENTS
    backup = {}
    retries = [0]*CLIENTS
    fresh = []
    failed_at = None
    errors = (OSError, EOFError, TimeoutError)

    async def client(i):
        while True:
            try:
                tag, r, w = await asyncio.wait_for(connect(), DEADLINE)
                try:
                    if initial[i] is None:
                        initial[i] = tag
                    while True:
                        b = os.urandom(PAYLOAD)
                        w.write(b)
                        if await asyncio.wait_for(r.readexactly(len(b)), DEADLINE) != b:
                            raise AssertionError("payload mismatch")
                        counts[i] += 1
                        if tag == 2 and failed_at:
                            backup.setdefault(i, time.monotonic()-failed_at)
                        await asyncio.sleep(.035)
                finally:
                    w.close()
            except errors:
                retries[i] += 1
                await asyncio.sleep(.02)

    async def probe():
        try:
            tag, _, w = await asyncio.wait_for(connect(), 2)
            w.close()
            if tag == 2:
                fresh.append(time.monotonic()-failed_at)
        except errors:
            pass

    jobs = [asyncio.create_task(client(i)) for i in range(CLIENTS)]
    await asyncio.sleep(2)
    if min(counts) < 3 or any(retries) or any(t != 1 for t in initial):
        raise AssertionError(("unstable warmup", min(counts), sum(retries), initial.count(2)))
    before = counts.copy()
    primary = procs[1]
    primary.send_signal(signal.SIGSTOP)
    await asyncio.sleep(.4)
    primary.send_signal(signal.SIGCONT)
    await asyncio.sleep(1.5)
    survived = sum(c > b and not n for c, b, n in zip(counts, before, retries))
    if survived != CLIENTS:
        raise AssertionError(("transient stall lost streams", survived))
    if os.getenv("SILENT_PRIMARY") == "1":
        primary.send_signal(signal.SIGSTOP)
        failed_at = time.monotonic()
        checks = []
        while time.monotonic()-failed_at < 1.5 and not fresh:
            checks.append(asyncio.create_task(probe()))
            await asyncio.sleep(.02)
        before_resume = counts.copy()
        primary.send_signal(signal.SIGCONT)
        await asyncio.gather(*checks)
        await asyncio.sleep(1)
        if not fresh or any(retries) or any(c <= b for c, b in zip(counts, before_resume)):
            raise AssertionError("silent failover or in-place resume failed")
        print(json.dumps(dict(clients=CLIENTS, silent_fresh_ms=round(min(fresh)*1000),
                              resumed=CLIENTS)))
        return
    if os.getenv("PAUSE_BACKUP") == "1":
        procs[2].send_signal(signal.SIGSTOP)
        await asyncio.sleep(.2)
        primary.kill()
        await asyncio.sleep(1.5)
        if any(retries) or any(task.done() for task in jobs):
            raise AssertionError("stranded streams released without a usable backup")
        print(json.dumps(dict(clients=CLIENTS, withheld_without_standby=True)))
        return
    failed_at = time.monotonic()
    primary.kill()
    probes = []
    while time.monotonic()-failed_at < 8:
        if not fresh:
            probes.append(asyncio.create_task(probe()))
        if fresh and len(backup) == CLIENTS:
            break
        await asyncio.sleep(.02)
    for task in jobs + probes:
        task.cancel()
    await asyncio.gather(*jobs, *probes, return_exceptions=True)
    for task in jobs + probes:
        if not task.cancelled():
            task.result()
    for server in servers:
        server.close()
    if not fresh or len(backup) != CLIENTS:
        raise AssertionError(("incomplete failover", len(fresh), len(backup)))
    latencies = sorted(backup.values())
    p95 = round(latencies[int(CLIENTS*.95)]*1000)
    print(json.dumps(dict(clients=CLIENTS, survived_pause=survived,
                          fresh_ms=round(min(fresh)*1000),
                          reconnect_p50_ms=round(latencies[CLIENTS//2]*1000),
                          reconnect_p95_ms=p95,
                          reconnect_max_ms=round(max(latencies)*1000),
                          retries=sum(retries), verified_bytes=sum(counts)*PAYLOAD)))
    if p95 > int(os.getenv('MAX_P95_MS', '8000')):
        raise AssertionError('standby recovery exceeded configured budget')


if __name__ == "__main__":
    configure()
    procs = {}
    try:
        for index in (1, 2, 0):
            with open(f"{index}.log", "w") as log:
                procs[index] = subprocess.Popen([BINARY, "run", "-config", f"{index}.toml"],
                                               stdout=log, stderr=log)
        asyncio.run(run())
    finally:
        for p in procs.values():
            if p.poll() is None:
                p.kill()
            p.wait()
