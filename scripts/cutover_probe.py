"""Private SSH lab. Distinguish the old echo service from a new inverted echo."""
import os
import socket
import sys
import threading
import time
from contextlib import ExitStack
from pathlib import Path

INVERT = bytes(reversed(range(256)))


def respond(conn):
    with conn:
        while data := conn.recv(4096):
            conn.sendall(data.translate(INVERT))


def server():
    def datagrams():
        with socket.socket(type=socket.SOCK_DGRAM) as sock:
            sock.bind(('127.0.0.1', 26001))
            while True:
                data, peer = sock.recvfrom(4096)
                sock.sendto(data.translate(INVERT), peer)
    threading.Thread(target=datagrams, daemon=True).start()
    with socket.create_server(('127.0.0.1', 26001)) as listener:
        while True:
            conn, _ = listener.accept()
            threading.Thread(target=respond, args=(conn,), daemon=True).start()


def connect(stack, port, kind):
    sock = stack.enter_context(socket.socket(type=kind))
    sock.settimeout(4)
    sock.connect((sys.argv[1], port))
    return sock


def verify(sock, inverted=False):
    data = os.urandom(256)
    sock.sendall(data)
    response = sock.recv(len(data), socket.MSG_WAITALL)
    assert response == (data.translate(INVERT) if inverted else data), "unexpected destination"


if sys.argv[1] == 'server':
    server()
elif sys.argv[2] == 'hold':
    with ExitStack() as stack:
        held = [connect(stack, port, kind) for port in (25001, 25002)
                for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM)]
        rounds = 0
        while True:
            done = Path('/tmp/cutover-done').exists()
            for sock in held:
                verify(sock)
            rounds += 1
            if rounds == 1:
                print('HELD', flush=True)
            if done:
                print('PRESERVED', rounds, flush=True)
                break
            time.sleep(.05)
else:
    with ExitStack() as stack:
        for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
            verify(connect(stack, 25001, kind), True)
        try:
            connect(stack, 25002, socket.SOCK_STREAM)
        except ConnectionRefusedError:
            pass
        else:
            raise AssertionError('removed TCP listener still accepting')
        udp = connect(stack, 25002, socket.SOCK_DGRAM)
        udp.settimeout(1)
        udp.sendall(b'closed')
        try:
            udp.recv(512)
        except (TimeoutError, ConnectionRefusedError):
            pass
        else:
            raise AssertionError('removed UDP listener created new flow')
    print('verified fresh destinations and rejected retired listeners')
