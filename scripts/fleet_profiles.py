"""Coordinate existing point-to-point profiles through the owner HTTPS API."""
import argparse
import getpass
import http.cookiejar
import ipaddress
import json
import re
import sys
import urllib.parse
import urllib.request
from contextlib import ExitStack
from pathlib import Path


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


class Panel:
    def __init__(self, base, *, context=None):
        self.base = base
        self.client = urllib.request.build_opener(
            NoRedirect(), urllib.request.HTTPSHandler(context=context),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
        self.csrf = ""

    def request(self, method, path, body=None):
        headers = {"Content-Type": "application/json", "X-CSRF-Token": self.csrf}
        req = urllib.request.Request(self.base + "/api/v1/" + path,
                                     None if body is None else json.dumps(body).encode(),
                                     headers, method=method)
        with self.client.open(req, timeout=12) as res:
            data = res.read(65537)
            if len(data) > 65536:
                raise ValueError("oversized response")
            return json.loads(data) if data else None

    def login(self):
        print("Owner login", self.base)
        user = input("Username: ")
        password = getpass.getpass()
        otp = getpass.getpass("TOTP if enabled: ")
        me = self.request("POST", "auth/login", dict(username=user, password=password, totp=otp))
        self.csrf = me["csrfToken"]

    def logout(self):
        try:
            self.request("POST", "auth/logout", {})
        except Exception as exc:
            print("Logout unconfirmed", self.base, type(exc).__name__, file=sys.stderr)


def validate(pairs):
    if not isinstance(pairs, list) or not 1 <= len(pairs) <= 64:
        raise ValueError("expected 1..64 pairs")
    units, interfaces, addresses, binds = set(), set(), set(), set()
    for pair in pairs:
        if set(pair) != {"server", "client"}:
            raise ValueError("pair requires server and client")
        for role in ["server", "client"]:
            item = pair[role]
            if set(item) != {"panel", "unit", "profile"}:
                raise ValueError("expected panel, unit and profile")
            base, name, p = item["panel"], item["unit"], item["profile"]
            url = urllib.parse.urlsplit(base)
            if (url.scheme != "https" or not url.hostname or url.username is not None
                    or url.query or url.fragment or base.endswith("/") or not base.isascii()
                    or not re.fullmatch(r"https://[A-Za-z0-9.\[\]:_-]+(/[A-Za-z0-9_-]+)*", base)):
                raise ValueError("invalid HTTPS panel URL")
            if not re.fullmatch(r"marmot-(tun|awg|openvpn|kernel|shabdiz)@[a-zA-Z0-9][a-zA-Z0-9_-]{0,47}", name):
                raise ValueError("unsupported service")
            if p["role"] != role or set(p) - {"mode", "role", "addr", "device", "mtu", "local", "peer", "near", "far", "source", "keepalive", "tlsCrypt", "psk", "greKey", "kernelPort"}:
                raise ValueError("unexpected role or fields")
            host = (url.hostname, url.port or 443, url.path)
            datagram = name.startswith("marmot-shabdiz@")
            kernel = name.startswith("marmot-kernel@")
            resources = [(units, name)]
            if not datagram:
                resources.extend([(interfaces, p["device"]), (addresses, ipaddress.ip_address(p["local"]))])
            for seen, value in resources:
                key = (host, value)
                if key in seen:
                    raise ValueError("duplicate unit, device or local address")
                seen.add(key)
            listeners = []
            if kernel:
                if p.get("kernelPort"):
                    listeners.append(("udp", "0.0.0.0:" + str(p["kernelPort"])))
            elif role == "server":
                protocol = "udp" if p["mode"] in ("awg", "openvpn-udp", "direct-masque", "shabdiz-udp") else "tcp"
                listeners.append((protocol, p["addr"]))
                if datagram:
                    listeners.append(("udp", p["peer"]))
            for protocol, endpoint in listeners:
                addr, port = endpoint.rsplit(":", 1)
                bind = (host, protocol, int(port))
                ip = ipaddress.ip_address(addr.strip("[]"))
                for previous, other in binds:
                    if bind == previous and (ip == other or ip.is_unspecified or other.is_unspecified):
                        raise ValueError("conflicting listener")
                binds.add((bind, ip))
        a, b = (pair[r]["profile"] for r in ["server", "client"])
        if pair["server"]["panel"] == pair["client"]["panel"]:
            raise ValueError("expected distinct panels")
        if (pair["server"]["unit"].split("@")[0] != pair["client"]["unit"].split("@")[0]
                or a["mode"] != b["mode"]):
            raise ValueError("mixed unit families or modes")
        if datagram:
            continue
        if kernel and (a["source"] != b["addr"] or b["source"] != a["addr"]
                       or a.get("kernelPort") != b.get("kernelPort") or a.get("greKey") != b.get("greKey")):
            raise ValueError("inconsistent kernel link")
        if (a.get("psk", False) != b.get("psk", False) or a.get("tlsCrypt",False) != b.get("tlsCrypt",False) or a["mode"] != b["mode"] or a["mtu"] != b["mtu"] or a["local"] != b["peer"]
                or a["peer"] != b["local"] or a.get("near", "") != b.get("far", "")
                or a.get("far", "") != b.get("near", "")):
            raise ValueError("inconsistent link endpoints")


def coordinate(pairs, panels, apply):
    validate(pairs)
    changes = []
    for pair in pairs:
        for role in ["server", "client"]:
            item = pair[role]
            panel = panels[item["panel"]]
            path = "system/units/" + urllib.parse.quote(item["unit"]) + "/profile"
            old = panel.request("GET", path)
            if not old["revision"]:
                raise ValueError("create the initial profile on each panel before group editing")
            body = dict(revision=old["revision"], profile=item["profile"])
            preview = panel.request("POST", path, body)
            if preview["revision"] != old["revision"] or preview["profile"] != item["profile"]:
                raise ValueError("preview mismatch, omit empty optional fields")
            if old != preview:
                print(item["panel"], item["unit"], json.dumps(old), "=>", json.dumps(preview["profile"]))
                changes.append((panel, path, old, body))
    if not changes or not apply():
        return 0
    saved = []
    try:
        for panel, path, old, body in changes:
            try:
                result = panel.request("PUT", path, body)
                rev = result["revision"]
                if not rev or result["profile"] != body["profile"]:
                    raise ValueError("unexpected save response")
            except Exception:
                print("Save unconfirmed, check", panel.base, path, file=sys.stderr)
                raise
            saved.append((panel, path, old, rev))
        for panel, path, _, rev in saved:
            if panel.request("GET", path)["revision"] != rev:
                raise ValueError("profile changed during verification")
    except Exception:
        for panel, path, old, rev in reversed(saved):
            try:
                panel.request("PUT", path, dict(revision=rev, profile=old["profile"]))
                print("Restored", panel.base, path, file=sys.stderr)
            except Exception:
                print("Rollback unconfirmed, check", panel.base, path, file=sys.stderr)
        raise
    return len(saved)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("plan", type=Path)
    parser.add_argument("--apply", action="store_true")
    args = parser.parse_args()
    pairs = json.loads(args.plan.read_text(encoding="utf-8-sig"))
    validate(pairs)
    with ExitStack() as stack:
        panels = {}
        for pair in pairs:
            for endpoint in pair.values():
                base = endpoint["panel"]
                if base not in panels:
                    panel = Panel(base)
                    panel.login()
                    stack.callback(panel.logout)
                    panels[base] = panel
        count = coordinate(pairs, panels, lambda: args.apply and input("Type APPLY to save: ") == "APPLY")
        print(count, "profiles saved and verified. Services were not restarted.")


if __name__ == "__main__":
    main()
