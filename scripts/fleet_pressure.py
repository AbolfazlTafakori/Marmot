"""Bounded load for the private fleet lab. Never connects outside loopback."""
from collections import Counter
import os
import socket
import threading
import time
from concurrent.futures import ThreadPoolExecutor


def exchange(conn, size):
    payload = os.urandom(size)
    conn.sendall(payload)
    reply = bytearray()
    while len(reply) < size:
        chunk = conn.recv(size - len(reply))
        if not chunk:
            raise ConnectionError("echo stream closed")
        reply.extend(chunk)
    if reply != payload:
        raise ValueError("echo mismatch")


def report_latency(label, histograms):
    samples = Counter()
    for hist in histograms:
        samples.update(hist)
    if not samples:
        return
    total = sum(samples.values())
    covered = 0
    for ms in sorted(samples):
        covered += samples[ms]
        if covered * 100 >= 95 * total:
            print("QA", label, "MS", total, "p95", ms, "max", max(samples), flush=True)
            return


class Pressure:
    def __init__(self, clients):
        self.target = ("127.0.0.1", 25000)
        self.stop = threading.Event()
        self.pool = ThreadPoolExecutor(max_workers=clients)
        self.rounds = [0] * clients
        # One writer per histogram. Merge only after all clients stop.
        self.fresh_ms = [Counter() for _ in range(clients)]
        self.connect_ms = [Counter() for _ in range(clients)]
        self.echo_ms = [Counter() for _ in range(clients)]
        self.jobs = [self.pool.submit(self.client, i) for i in range(clients)]

    def client(self, i):
        peak = 0
        with socket.create_connection(self.target, 12) as held, socket.socket(type=socket.SOCK_DGRAM) as udp:
            udp.connect(self.target)
            udp.settimeout(12)
            while not self.stop.is_set():
                start = time.monotonic()
                phase = "held-tcp"
                try:
                    exchange(held, 8192)
                    phase = "held-udp"
                    exchange(udp, 512)
                    opened = time.monotonic()
                    phase = "new-connect"
                    with socket.create_connection(self.target, 12) as fresh:
                        connected = time.monotonic()
                        phase = "new-echo"
                        exchange(fresh, 1024)
                        finished = time.monotonic()
                        self.fresh_ms[i][round((finished - opened) * 1000)] += 1
                        self.connect_ms[i][round((connected - opened) * 1000)] += 1
                        self.echo_ms[i][round((finished - connected) * 1000)] += 1
                except (OSError, ValueError) as exc:
                    print("QA FLOW FAILURE", phase, i, self.rounds[i],
                          round((time.monotonic() - start) * 1000), type(exc).__name__,
                          time.time_ns(), flush=True)
                    raise
                peak = max(peak, time.monotonic() - start)
                self.rounds[i] += 1
                self.stop.wait(.02)
        return peak

    def progress(self):
        before = self.rounds.copy()
        for _ in range(260):
            for job in self.jobs:
                if job.done():
                    job.result()
                    raise RuntimeError("load stopped early")
            if all(a > b for a, b in zip(self.rounds, before)):
                return
            time.sleep(.05)
        raise TimeoutError("load stalled")

    def finish(self, report=True):
        self.stop.set()
        self.pool.shutdown()
        report_latency("NEW TCP", self.fresh_ms)
        report_latency("LOCAL CONNECT", self.connect_ms)
        report_latency("FIRST ECHO", self.echo_ms)
        if not report:
            return
        worst = max(job.result() for job in self.jobs)
        print("QA PRESSURE", len(self.jobs), sum(self.rounds), round(worst * 1000), flush=True)


if __name__ == "__main__":
    pressure = Pressure(16)
    try:
        pressure.progress()
        print("LOAD READY", flush=True)
        while not os.path.exists("/tmp/release"):
            time.sleep(.5)
            pressure.progress()
    except BaseException:
        pressure.finish(report=False)
        raise
    pressure.finish()
