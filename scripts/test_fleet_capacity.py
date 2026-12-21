import contextlib
import io
import socket
import threading
import unittest

from fleet_capacity import HeldTCP


class CapacityTest(unittest.TestCase):
    def test_bounds(self):
        for count in (0, 20001):
            with self.assertRaises(ValueError):
                HeldTCP(count)

    def simulate(self, corrupt):
        held = HeldTCP.__new__(HeldTCP)
        client, peer = socket.socketpair()
        self.addCleanup(client.close)
        self.addCleanup(peer.close)
        client.settimeout(2)
        peer.settimeout(2)
        held.clients = [client]

        def serve():
            data = bytearray()
            while len(data) < 1024:
                block = peer.recv(1024)
                if not block:
                    return
                data.extend(block)
            if corrupt:
                data[-1] ^= 1
            peer.sendall(data[:128])
            peer.sendall(data[128:])

        worker = threading.Thread(target=serve)
        worker.start()
        self.addCleanup(worker.join)
        output = io.StringIO()
        with contextlib.redirect_stdout(output):
            held.burst("test")
        self.assertIn("QA HELD TCP MS test 1 p95", output.getvalue())

    def test_payload(self):
        self.simulate(False)

    def test_corruption(self):
        with self.assertRaises(ConnectionError):
            self.simulate(True)
