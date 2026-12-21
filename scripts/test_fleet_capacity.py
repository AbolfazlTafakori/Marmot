import contextlib
import io
import socket
import threading
import unittest

from fleet_capacity import HeldTCP
from fleet_vm import verified_batch


class CapacityTest(unittest.TestCase):
    def test_bounds(self):
        for count in (0, 20001):
            with self.assertRaises(ValueError):
                HeldTCP(count)

    def simulate(self, corrupt, emulated=False):
        held = HeldTCP.__new__(HeldTCP)
        client, peer = socket.socketpair()
        self.addCleanup(client.close)
        self.addCleanup(peer.close)
        client.settimeout(2)
        peer.settimeout(2)
        held.clients = [client]
        held.emulated = emulated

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
        label = "WINDOW 24" if emulated else "TCP"
        self.assertIn(f"QA HELD {label} MS test 1 p95", output.getvalue())

    def test_guest_payload(self):
        self.simulate(False, emulated=True)

    def test_guest_corruption(self):
        with self.assertRaises((ValueError, AssertionError, ConnectionError)):
            self.simulate(True, emulated=True)

    def test_payload(self):
        self.simulate(False)

    def test_corruption(self):
        with self.assertRaises(ConnectionError):
            self.simulate(True)

class GuestEvidenceTest(unittest.TestCase):
    def test_requires_matching_counts_and_challenges(self):
        lines = ["QA START fou-gre", "QA ESTABLISHED 20000 8",
                 "QA HELD WINDOW 24 MS before 20000 p95 11 max 22",
                 "QA HELD WINDOW 24 MS after 20000 p95 11 max 22",
                 "QA PASS fou-gre", "QA-DONE"]
        modes = ["fou-gre"]
        self.assertTrue(verified_batch(lines, modes, 20000))
        for index in range(len(lines)):
            self.assertFalse(verified_batch(lines[:index] + lines[index + 1:], modes, 20000))
        self.assertFalse(verified_batch(lines, modes, 1000))
        self.assertFalse(verified_batch(lines, modes * 2, 20000))
        self.assertFalse(verified_batch(lines + ["QA FLOW FAILURE"], modes, 20000))
        self.assertFalse(verified_batch(lines, ["gue-ipip"], 20000))

    def test_ordinary_runs_still_allow_repeated_modes(self):
        run = ["QA START tcp", "QA PASS tcp"]
        self.assertTrue(verified_batch(run * 2 + ["QA-DONE"], ["tcp", "tcp"], 0))
