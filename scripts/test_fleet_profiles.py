import copy
import unittest

from fleet_profiles import coordinate, validate


def pair(i):
    result = {}
    for role, local, peer, base, ip in [
        ("client", 1, 2, "hub", "192.0.2.1"),
        ("server", 2, 1, "edge" + str(i), "0.0.0.0"),
    ]:
        result[role] = dict(panel="https://" + base, unit=f"marmot-awg@pair{i}",
                            profile=dict(mode="awg", role=role, mtu=1400, device=f"mt{i}",
                                         addr=ip + ":1194", local=f"10.0.{i}.{local}", peer=f"10.0.{i}.{peer}"))
    return result


class Panel:
    def __init__(self, base):
        self.base = base
        self.records = {}
        self.reject = None
        self.writes = 0

    def request(self, method, path, body=None):
        if self.reject == method:
            raise RuntimeError("rejected")
        if method == "GET":
            return copy.deepcopy(self.records[path])
        if body["revision"] != self.records[path]["revision"]:
            raise RuntimeError("stale")
        if method == "POST":
            return body
        self.writes += 1
        self.records[path] = dict(revision=str(self.writes), profile=body["profile"])
        return self.records[path]


class Fleet(unittest.TestCase):
    def setUp(self):
        self.plan = [pair(1), pair(2)]
        self.panels = {}
        for link in self.plan:
            for item in link.values():
                base = item["panel"]
                panel = self.panels.setdefault(base, Panel(base))
                path = "system/units/" + item["unit"].replace("@", "%40") + "/profile"
                panel.records[path] = dict(revision="initial", profile=dict(item["profile"], mtu=1300))

    def test_preview_apply_idempotent(self):
        for apply, count in [(False, 0), (True, 4), (True, 0)]:
            self.assertEqual(coordinate(self.plan, self.panels, lambda: apply), count)
        self.assertEqual(self.panels["https://hub"].writes, 2)

    def test_reject_before_write(self):
        self.panels["https://edge2"].reject = "POST"
        with self.assertRaises(RuntimeError):
            coordinate(self.plan, self.panels, lambda: True)
        self.assertEqual(sum(p.writes for p in self.panels.values()), 0)

    def test_rollback(self):
        self.panels["https://edge2"].reject = "PUT"
        with self.assertRaises(RuntimeError):
            coordinate(self.plan, self.panels, lambda: True)
        for panel in self.panels.values():
            for record in panel.records.values():
                self.assertEqual(record["profile"]["mtu"], 1300)

    def test_concurrent_edit(self):
        def changed():
            record = next(iter(self.panels["https://hub"].records.values()))
            record.update(revision="other", profile={"mtu": 1200})
            return True
        with self.assertRaises(RuntimeError):
            coordinate(self.plan, self.panels, changed)
        record = next(iter(self.panels["https://hub"].records.values()))
        self.assertEqual(record["revision"], "other")

    def test_kernel_and_shabdiz(self):
        plan = pair(1)
        for role, src, dst in [("server", "192.0.2.1", "192.0.2.2"), ("client", "192.0.2.2", "192.0.2.1")]:
            plan[role]["unit"] = "marmot-kernel@link"
            plan[role]["profile"].update(mode="fou-gre", source=src, addr=dst, greKey=42, kernelPort=41234)
        validate([plan])
        plan["client"]["profile"]["greKey"] = 43
        with self.assertRaises(ValueError):
            validate([plan])
        for role in ["server", "client"]:
            plan[role]["unit"] = "marmot-shabdiz@lab"
            plan[role]["profile"] = dict(mode="shabdiz-udp", role=role, addr="192.0.2.2:4000", peer="127.0.0.1:8080")
        validate([plan])

    def test_invalid(self):
        for key, value in [("panel", "http://host"), ("panel", "https://a@b"), ("unit", "../etc")]:
            bad = pair(1)
            bad["server"][key] = value
            with self.assertRaises(ValueError):
                validate([bad])
        with self.assertRaises(ValueError):
            validate([pair(1), pair(1)])
        for key, value in [("peer", "10.0.1.3"), ("mtu", 1100), ("key", "invalid")]:
            bad = pair(1)
            bad["server"]["profile"][key] = value
            with self.assertRaises(ValueError):
                validate([bad])


if __name__ == "__main__":
    unittest.main()
