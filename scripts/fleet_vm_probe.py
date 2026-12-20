"""Run in the offline guest, on opposite sides of its network namespaces."""
import secrets
import socket
import sys
import time

if sys.argv[1] == "server":
    with socket.create_server(("127.0.0.1", 26000)) as server:
        while True:
            conn, _ = server.accept()
            with conn:
                conn.settimeout(4)
                try:
                    while data := conn.recv(4096):
                        conn.sendall(data)
                except OSError:
                    pass
else:
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        try:
            with socket.create_connection(("127.0.0.1", 25000), timeout=4) as client:
                data = secrets.token_bytes(8192)
                client.sendall(data)
                with client.makefile("rb") as stream:
                    received = stream.read(len(data))
                if received == data:
                    sys.exit(0)
        except OSError:
            pass
        time.sleep(0.5)
    sys.exit(1)
