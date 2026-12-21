"""Opt-in fleet capacity test. Only disposable container loopback is used."""
import asyncio
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
import os
import selectors
import socket
import time

from fleet_pressure import exchange


async def echo(reader, writer):
    try:
        while data := await reader.read(16384):
            writer.write(data)
            await writer.drain()
    except ConnectionError:
        pass
    finally:
        writer.close()


class DatagramEcho(asyncio.DatagramProtocol):
    def connection_made(self, transport):
        self.transport = transport

    def datagram_received(self, data, addr):
        self.transport.sendto(data, addr)


async def server():
    address = ("127.0.0.1", 26000)
    await asyncio.get_running_loop().create_datagram_endpoint(DatagramEcho, local_addr=address)
    async with await asyncio.start_server(echo, *address, backlog=1024) as listener:
        await listener.serve_forever()


class HeldTCP:
    """Open in paced batches, then challenge every socket without reconnects."""

    def __init__(self, count):
        if not 1 <= count <= 20000:
            raise ValueError("invalid connection count")
        self.clients = [None] * count

        def connect(i):
            c = socket.create_connection(("127.0.0.1", 25000), 12)
            self.clients[i] = c
            exchange(c, 128)

        start = time.monotonic()
        try:
            with ThreadPoolExecutor(max_workers=64) as pool:
                for _ in pool.map(connect, range(count)):
                    pass
        except BaseException:
            self.close()
            raise
        print("QA ESTABLISHED", count, round(time.monotonic() - start, 3), flush=True)

    def burst(self, phase):
        # Each stream gets a unique challenge. Read fragments without letting
        # a single slow socket block the other responses.
        payloads = [os.urandom(1024) for _ in self.clients]
        remaining = [1024] * len(self.clients)
        sent = [0.0] * len(self.clients)
        samples = []
        with selectors.DefaultSelector() as poll:
            for i, c in enumerate(self.clients):
                poll.register(c, selectors.EVENT_READ, i)
            start = time.monotonic()
            for i, c in enumerate(self.clients):
                sent[i] = time.monotonic()
                c.sendall(payloads[i])
            while len(samples) < len(self.clients):
                left = 20 - (time.monotonic() - start)
                if left <= 0:
                    raise TimeoutError((phase, "incomplete", len(samples)))
                for key, _ in poll.select(left):
                    i, c = key.data, key.fileobj
                    chunk = c.recv(remaining[i])
                    offset = 1024 - remaining[i]
                    if not chunk or chunk != payloads[i][offset:offset+len(chunk)]:
                        raise ConnectionError((phase, i, "closed or corrupted echo"))
                    remaining[i] -= len(chunk)
                    if not remaining[i]:
                        samples.append(round(1000 * (time.monotonic() - sent[i])))
                        poll.unregister(c)
        samples.sort()
        print("QA HELD TCP MS", phase, len(samples), "p95", samples[(95*len(samples)-1)//100],
              "max", samples[-1], flush=True)

    def close(self):
        for c in self.clients:
            if c is not None:
                c.close()


if __name__ == "__main__":
    if not Path("/qa/guest-only").exists():
        raise SystemExit("requires an isolated fleet container")
    asyncio.run(server())
