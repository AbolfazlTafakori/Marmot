"""Expand only the disposable tcp+udp fixture. Keep identical targets to test dispatch."""
import socket
from fleet_pressure import exchange


def expand(path):
    head, sep, body = path.read_text().partition("[[tunnels]]")
    assert sep and 'id = "test"' in body and "port = 25000" in body
    tunnel, service, app = body.partition("[[tunnels.services]]")
    assert service and 'id = "app"' in app
    extra = app.replace('id = "app"', 'id = "extra"').replace("port = 25000", "port = 25001")
    quota = 'quota = "64MiB"\nrate_bps = "16MiB"\n'
    second = tunnel.replace('id = "test"', 'id = "second"')
    path.write_text(head + sep + body + service + extra + quota + sep + second + service +
                    app.replace("port = 25000", "port = 25002"))


def probe(pins):
    for port in (25001, 25002):
        client = socket.create_connection(("127.0.0.1", port), 8)
        pins.append(client)
        exchange(client, 1024)
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as udp:
            udp.settimeout(8)
            udp.connect(("127.0.0.1", port))
            exchange(udp, 512)
    for client in pins:
        exchange(client, 256)


def check(totals):
    ports = {p["Rule"]["Port"]: p for p in totals["Ports"]}
    assert set(ports) == {25000, 25001, 25002}
    assert ports[25001]["Rule"]["QuotaBytes"] == 64 << 20
    assert ports[25001]["Rule"]["RateBps"] == 16 << 20
    assert ports[25002]["Rule"]["TunnelID"] == "second"
    assert all(p["BytesIn"] and p["BytesOut"] and p["ActiveTCP"] for p in ports.values())
    sessions = totals["Peers"][0]["Sessions"]
    assert any(s["Streams"] and s["ID"].startswith("second:") for s in sessions)
    print("QA MULTI PASS", flush=True)
