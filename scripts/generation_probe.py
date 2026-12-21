"""Run in the existing isolated SSH installation lab."""
import os
import socket
import sys
import threading
import time
from pathlib import Path


def echo(c):
    with c:
        while data := c.recv(4096):
            c.sendall(data)


def udp_echo():
    with socket.socket(type=socket.SOCK_DGRAM) as sock:
        sock.bind(("127.0.0.1", 26000))
        while True:
            data, addr = sock.recvfrom(4096)
            sock.sendto(data, addr)


def exchange(c):
    data = os.urandom(256)
    c.sendall(data)
    received = bytearray()
    while len(received) < len(data):
        chunk = c.recv(len(data) - len(received))
        assert chunk, "lost connection"
        received.extend(chunk)
    assert received == data


if sys.argv[1] == "server":
    threading.Thread(target=udp_echo, daemon=True).start()
    with socket.create_server(("127.0.0.1", 26000)) as server:
        while True:
            conn, _ = server.accept()
            threading.Thread(target=echo, args=(conn,), daemon=True).start()
else:
    target = (sys.argv[1], int(os.getenv("PROBE_PORT", "25000")))
    timeout = int(os.getenv("PROBE_TIMEOUT","4"))
    if len(sys.argv) > 2:
        with socket.create_connection(target, timeout=4) as fresh:
            exchange(fresh)
        sys.exit(0)
    with socket.create_connection(target, timeout=timeout) as held, socket.socket(type=socket.SOCK_DGRAM) as udp:
        udp.connect(target)
        udp.settimeout(timeout)
        count = 0
        while not Path(os.getenv("RELEASE", "/tmp/release")).exists():
            exchange(held)
            exchange(udp)
            with socket.create_connection((os.getenv("FRESH_HOST", target[0]), target[1]), timeout=timeout) as fresh:
                exchange(fresh)
            count += 1
            if count == 1 or count % 10 == 0:
                print(count, flush=True)
            time.sleep(.1)
        print("PASS", count, flush=True)
