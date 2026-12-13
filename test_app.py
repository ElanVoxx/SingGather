import base64
import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import panel
from core import AES, build, config, external


def line(**kwargs):
    return dict(
        dict(
            op="line",
            agent="a",
            role="relay",
            ip="192.0.2.1",
            port="443",
            kind="vless",
            sni="example.org",
            name="entry",
            method=AES,
        ),
        **kwargs,
    )


class Cases(unittest.TestCase):
    def test_nat_and_parallel_relay(self):
        from contract import validate_config

        nodes = {k: dict(name=k, role="agent") for k in ("a", "b")}
        panel.change(nodes, line())
        original = list(nodes)[-1]
        before = json.dumps(nodes[original])
        panel.change(
            nodes,
            line(
                agent="b", ip="192.0.2.8", name="exit", role="exit", kind="shadowsocks"
            ),
        )
        target = list(nodes)[-1]
        form = dict(
            op="route",
            id=original,
            target=target,
            mode="clone",
            clone_name="via b",
            clone_port="443",
        )
        with self.assertRaises(ValueError):
            panel.change(nodes, form)
        panel.change(nodes, dict(form, clone_port="444", source="192.0.2.5"))
        clone = list(nodes)[-1]
        self.assertEqual(json.dumps(nodes[original]), before)
        self.assertNotEqual(
            nodes[original]["outbound"]["uuid"], nodes[clone]["outbound"]["uuid"]
        )
        cfg = config(nodes, "a")
        self.assertEqual([i["listen"] for i in cfg["inbounds"]], ["0.0.0.0"] * 2)
        self.assertEqual(cfg["route"]["rules"][0]["inbound"], [clone])
        self.assertEqual(cfg["outbounds"][1]["server"], "192.0.2.8")
        self.assertEqual(
            config(nodes, "b")["route"]["rules"][0]["source_ip_cidr"], ["192.0.2.5/32"]
        )
        with patch.object(panel, "cores", {}), patch.object(panel, "status", {}):
            for cap, expected in [("0", "192.0.2.1"), ("1", "0.0.0.0")]:
                reply = panel.heartbeat(
                    nodes, "a", "", "", dict(core_state="running", wildcard_listen=cap)
                )
                self.assertEqual(reply["config"]["inbounds"][0]["listen"], expected)
        panel.change(
            nodes, line(name="v6", kind="shadowsocks", ip="2001:db8::1", port=445)
        )
        cfg = config(nodes, "a")
        validate_config(cfg)
        self.assertEqual(cfg["inbounds"][-1]["listen"], "::")
        self.assertEqual(cfg["route"]["rules"][-1]["action"], "reject")

    def test_two_reality_ports_over_http(self):
        from contract import validate_config

        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        client = panel.app.test_client()
        with client.session_transaction() as session:
            session.update(admin=True, csrf="test")
        with tempfile.TemporaryDirectory() as d, patch.object(
            panel, "store", Path(d) / "nodes.json"
        ):
            nodes = {"a": dict(role="agent", name="A")}
            panel.change(nodes, line(ip="2001:db8::1", port=35101, sni="example.org"))
            entry = list(nodes)[-1]
            panel.change(
                nodes,
                dict(
                    op="url",
                    url=f"ss://2022-blake3-aes-256-gcm:{base64.b64encode(bytes(32)).decode()}@192.0.2.9:35101#exit",
                ),
            )
            target = list(nodes)[-1]
            panel.save(panel.store, nodes)
            html = client.get("/?page=nodes").text
            self.assertIn("新增中转", html)
            self.assertIn("name=clone_port type=number", html)
            self.assertNotIn("id=cloneFields hidden", html)

            def submit(**changes):
                data = dict(
                    csrf="test",
                    op="route",
                    mode="clone",
                    id=entry,
                    target=target,
                    clone_name="second",
                    clone_ip="2001:db8::1",
                    inherit="on",
                    exit_host="192.0.2.9",
                    exit_port="35101",
                )
                return client.post(
                    "/?page=nodes",
                    data=data | changes,
                    headers={"Accept": "application/json"},
                )

            self.assertIn("新入口监听端口", submit().json["error"])
            self.assertIn(
                "节点 IP", submit(clone_port=35102, clone_ip="bad").json["error"]
            )
            self.assertEqual(submit(clone_port=35102).json, {"saved": True})
            saved = panel.read()
            self.assertEqual(saved[entry], nodes[entry])
            cfg = config(saved, "a")
            validate_config(cfg)
            a, b = cfg["inbounds"]
            self.assertEqual(
                [(i["listen"], i["listen_port"]) for i in (a, b)],
                [("::", 35101), ("::", 35102)],
            )
            self.assertEqual(a["users"], b["users"])
            self.assertEqual(a["tls"], b["tls"])
            self.assertNotEqual(a["tag"], b["tag"])
            self.assertEqual(cfg["route"]["final"], "direct")
            self.assertEqual(
                [r["inbound"] for r in cfg["route"]["rules"] if r["action"] == "route"],
                [[b["tag"]]],
            )
            self.assertEqual(cfg["outbounds"][1]["server_port"], 35101)
            if shutil.which("sing-box"):
                path = Path(d) / "two-ports.json"
                path.write_text(json.dumps(cfg))
                subprocess.run(["sing-box", "check", "-c", str(path)], check=True)

    def test_parallel_exit_mapping(self):
        from core import share_url
        from contract import validate_config

        nodes = {k: dict(name=k, role="agent") for k in "ab"}
        panel.change(nodes, line())
        entry = list(nodes)[-1]
        panel.change(
            nodes,
            line(
                name="dest", role="exit", agent="b", kind="shadowsocks", ip="192.0.2.2"
            ),
        )
        target = list(nodes)[-1]
        form = dict(
            op="route",
            mode="clone",
            id=entry,
            target=target,
            clone_name="mapped",
            clone_ip="192.0.2.9",
            clone_port="6112",
            source="192.0.2.10",
            exit_host="192.0.2.99",
            exit_port="8888",
        )
        for bad in [
            dict(exit_port="65536"),
            dict(exit_host="::"),
            dict(clone_ip="2001:db8::1"),
            dict(clone_port="443"),
        ]:
            with self.assertRaises(ValueError):
                panel.change(nodes, form | bad)
        panel.change(nodes, form)
        clone = list(nodes)[-1]
        panel.change(
            nodes,
            form
            | dict(
                clone_name="default",
                clone_port="6113",
                exit_host="192.0.2.2",
                exit_port="443",
            ),
        )
        cfg = config(nodes, "a")
        validate_config(cfg)
        self.assertEqual(
            [(o["server"], o["server_port"]) for o in cfg["outbounds"][1:]],
            [("192.0.2.99", 8888), ("192.0.2.2", 443)],
        )
        self.assertIn("192.0.2.9:6112", share_url(nodes[clone]))
        self.assertFalse(nodes[entry]["target"])
        self.assertEqual(cfg["inbounds"][1]["listen"], "0.0.0.0")
        self.assertNotEqual(
            cfg["route"]["rules"][0]["outbound"], cfg["route"]["rules"][1]["outbound"]
        )
        for inbound in cfg["inbounds"]:
            self.assertEqual(inbound["users"][0]["flow"], "xtls-rprx-vision")
            self.assertTrue(inbound["users"][0]["uuid"])
            tls = inbound["tls"]
            reality = tls["reality"]
            self.assertTrue(
                tls["enabled"]
                and reality["enabled"]
                and reality["private_key"]
                and reality["short_id"]
            )
            self.assertEqual(
                reality["handshake"], dict(server=tls["server_name"], server_port=443)
            )

    def test_share_ip_and_samples(self):
        from core import share_url

        nodes = {k: dict(name=k, role="agent") for k in "ab"}
        dest = line(
            name="exit",
            kind="shadowsocks",
            role="exit",
            agent="b",
            ip="192.0.2.2",
            family="4",
        )
        panel.change(nodes, dest)
        target = list(nodes)[-1]
        panel.change(nodes, line(target=target))
        entry = list(nodes)[-1]
        before = [config(nodes, k) for k in "ab"]
        panel.change(nodes, line(op="edit", id=entry, ip="192.0.2.12"))
        self.assertEqual(before, [config(nodes, k) for k in "ab"])
        self.assertEqual(before[0]["outbounds"][1]["server"], "192.0.2.2")
        panel.change(nodes, dict(dest, op="edit", id=target, ip="192.0.2.13"))
        self.assertIn("192.0.2.12", share_url(nodes[entry]))
        self.assertEqual(config(nodes, "a")["outbounds"][1]["server"], "192.0.2.13")
        self.assertEqual(before[1], config(nodes, "b"))
        nodes[target]["share_ip"] = "192.0.2.10"
        panel.change(
            nodes, dict(dest, op="edit", id=target, ip="192.0.2.10", note="legacy")
        )
        self.assertEqual(config(nodes, "a")["outbounds"][1]["server"], "192.0.2.13")
        with patch.object(panel, "latencies", {}):
            for i in range(26):
                with patch("panel.time.time", return_value=300 * i):
                    for t in [target, target, "other"]:
                        panel.record_latency(
                            "a", before[0], dict(probe_target=t, probe_ms=i)
                        )
            self.assertEqual(list(panel.latencies["a"]), [target])
            self.assertEqual(len(panel.latencies["a"][target][1]), 24)
            panel.record_latency("a", before[1], {})
            self.assertFalse(panel.latencies["a"])

    def test_sampler(self):
        import agent, socket

        with tempfile.TemporaryDirectory() as d, socket.socket() as server:
            server.bind(("127.0.0.1", 0))
            server.listen()
            live = Path(d) / "live.json"
            live.write_text(
                json.dumps(
                    dict(
                        outbounds=[
                            dict(tag="direct"),
                            dict(
                                tag="exit-a",
                                server="127.0.0.1",
                                server_port=server.getsockname()[1],
                            ),
                        ]
                    )
                )
            )
            sampler = agent.Sampler()
            report = {}
            sampler.report(report, "rev", live)
            first = sampler.worker
            first.join(4)
            sampler.report(report, "rev", live)
            self.assertEqual(report["probe_target"], "a")
            self.assertGreaterEqual(report["probe_ms"], 1)
            self.assertIs(first, sampler.worker)

    def test_policy(self):
        for ip in ("192.0.2.1", "::ffff:192.0.2.1", "::", "example.org"):
            with self.assertRaises(ValueError):
                build(line(kind="shadowsocks", ip=ip))
        build(line(kind="shadowsocks", ip="2001:db8::1"))
        build(line(role="exit", kind="shadowsocks"))

    def test_exit_protocol_create_and_edit(self):
        nodes = {"a": dict(role="agent", name="A")}
        for role in ("exit", "dual"):
            with self.assertRaises(ValueError):
                panel.change(nodes, line(role=role))
        panel.change(nodes, line(role="exit", kind="shadowsocks", method=""))
        node_id = list(nodes)[-1]
        self.assertEqual(nodes[node_id]["inbound"]["method"], "2022-blake3-aes-128-gcm")
        for role in ("exit", "dual"):
            with self.assertRaises(ValueError):
                panel.change(nodes, line(op="edit", id=node_id, role=role))
        previous = dict(inbound=build(line())[0])
        with self.assertRaises(ValueError):
            build(line(role="exit"), previous)

    def test_routing_and_addresses(self):
        with self.assertRaises(ValueError):
            build(line(role="exit"))
        nodes = {
            "a": dict(name="first", role="agent"),
            "b": dict(name="second", role="agent"),
        }
        panel.change(nodes, line())
        entry = list(nodes)[-1]
        original = nodes[entry]["outbound"].copy()
        panel.change(
            nodes,
            line(name="exit", agent="b", role="exit", kind="shadowsocks", method=""),
        )
        target = list(nodes)[-1]
        self.assertEqual(nodes[target]["outbound"]["method"], "2022-blake3-aes-128-gcm")
        panel.change(nodes, dict(op="route", id=entry, target=target))
        self.assertEqual(len(config(nodes, "a")["route"]["rules"]), 1)
        panel.change(nodes, dict(op="route", id=entry, target=""))
        self.assertEqual(config(nodes, "a")["route"]["rules"], [])
        self.assertEqual(nodes[entry]["outbound"], original)
        with self.assertRaises(ValueError):
            panel.change(nodes, dict(op="route", id=entry, target=entry))
        with patch.object(panel, "addresses", {}):
            panel.record_addresses("a", dict(ipv4="192.0.2.1", ipv6="::ffff:192.0.2.1"))
            self.assertEqual(panel.addresses["a"], dict(ipv4="192.0.2.1"))

    def test_share_urls(self):
        from urllib.parse import parse_qs, unquote, urlsplit

        from core import share_url

        _, out = build(line())
        v = urlsplit(share_url(dict(name="香港 #1", outbound=out)))
        self.assertEqual(
            (v.scheme, v.hostname, v.username, unquote(v.fragment)),
            ("vless", "192.0.2.1", out["uuid"], "香港 #1"),
        )
        q = parse_qs(v.query)
        self.assertEqual(q["pbk"], [out["tls"]["reality"]["public_key"]])
        self.assertEqual(q["fp"], ["edge"])
        _, out = build(
            line(
                kind="shadowsocks",
                role="exit",
                ip="2001:db8::1",
                method="2022-blake3-aes-128-gcm",
            )
        )
        out["password"] = base64.b64encode(bytes([255]) * 16).decode()
        url = share_url(dict(name="HK-Xz", outbound=out))
        self.assertEqual(
            url,
            "ss://2022-blake3-aes-128-gcm:"
            + out["password"]
            + "@[2001:db8::1]:443#HK-Xz",
        )
        self.assertEqual(external(url), out)

    def test_display_order(self):
        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        c = panel.app.test_client()
        nodes = {"a": dict(role="agent", name="a")}
        for i in range(3):
            panel.change(nodes, line(name=str(i), port=9000 + i))
        first, middle, last = list(nodes)[1:]
        with tempfile.TemporaryDirectory() as d, patch.object(
            panel, "store", Path(d) / "nodes.json"
        ):
            panel.save(panel.store, nodes)
            data = dict(group="nodes", csrf="test", id=[first, last])
            self.assertEqual(c.post("/api/order", data=data).status_code, 403)
            with c.session_transaction() as session:
                session.update(admin=True, csrf="test")
            self.assertEqual(c.post("/api/order", data=data).status_code, 204)
            updated = panel.read()
            self.assertEqual(panel.display_order(updated)[:3], [first, middle, last])
            self.assertEqual(config(nodes, "a"), config(updated, "a"))
            data.update(id=["a"])
            self.assertEqual(c.post("/api/order", data=data).status_code, 409)

    def test_new_nodes_append_after_manual_sort(self):
        nodes = {"a": dict(role="agent", name="A")}
        for i in range(3):
            panel.change(nodes, line(name=str(i), port=9000 + i))
        first, middle, last = list(nodes)[1:]
        nodes[last]["rank"], nodes[first]["rank"] = 0, 2
        panel.change(nodes, dict(op="url", url="socks5://example.org:1080#test"))
        target = list(nodes)[-1]
        panel.change(nodes, line(name="new", port=9100))
        normal = list(nodes)[-1]
        panel.change(
            nodes,
            dict(
                op="route",
                mode="clone",
                id=first,
                target=target,
                clone_port="9101",
                clone_name="via exit",
            ),
        )
        relay = list(nodes)[-1]
        self.assertEqual(
            [k for k in panel.display_order(nodes) if nodes[k].get("agent") == "a"],
            [last, middle, first, normal, relay],
        )

    def test_links(self):
        key = base64.b64encode(bytes(32)).decode()
        auth = base64.urlsafe_b64encode((AES + ":" + key).encode()).decode().rstrip("=")
        self.assertEqual(
            external("ss://" + auth + "@[2001:db8::1]:443#test")["password"], key
        )
        self.assertEqual(
            external("socks5://u:p%40ss@localhost:1080")["password"], "p@ss"
        )
        with self.assertRaises(ValueError):
            external("ss://aes-128-gcm:abc@test:80")

    def test_url_routing_and_edits(self):
        nodes = {"a": dict(role="agent", name="Host")}
        panel.change(
            nodes, dict(op="url", url="socks5://u:p%2525@proxy.example:1080#HK%20Exit")
        )
        exit_id = list(nodes)[-1]
        self.assertEqual(nodes[exit_id]["name"], "HK Exit")
        self.assertEqual(nodes[exit_id]["outbound"]["password"], "p%25")
        self.assertFalse(config(nodes, "a")["inbounds"])
        for port in (8001, 8002):
            panel.change(nodes, line(name=str(port), port=port, target=exit_id))
        entry = list(nodes)[-1]
        previous = nodes[entry]["inbound"]
        panel.change(
            nodes,
            line(op="edit", id=entry, name="edited", port=9000, sni="www.example.org"),
        )
        self.assertEqual(previous["users"], nodes[entry]["inbound"]["users"])
        self.assertEqual(
            previous["tls"]["reality"]["private_key"],
            nodes[entry]["inbound"]["tls"]["reality"]["private_key"],
        )
        self.assertEqual(nodes[entry]["target"], exit_id)
        panel.change(
            nodes, dict(op="edit_url", id=exit_id, url="socks://[2001:db8::2]:1081#New")
        )
        cfg = config(nodes, "a")
        self.assertEqual(len(cfg["outbounds"]), 2)
        self.assertEqual(cfg["outbounds"][1]["server_port"], 1081)
        self.assertEqual([i["listen_port"] for i in cfg["inbounds"]], [8001, 9000])
        self.assertEqual(
            [r["outbound"] for r in cfg["route"]["rules"]], ["exit-" + exit_id] * 2
        )
        with self.assertRaises(ValueError):
            panel.change(nodes, dict(op="route", id=exit_id, target=entry))
        with self.assertRaises(ValueError):
            panel.change(nodes, line(op="edit", id=entry, role="exit"))
        with self.assertRaises(ValueError):
            panel.change(nodes, line(op="edit", id=entry, port=8001))
        if shutil.which("sing-box"):
            with tempfile.TemporaryDirectory() as d:
                path = Path(d) / "cfg.json"
                path.write_text(json.dumps(cfg))
                subprocess.run(["sing-box", "check", "-c", str(path)], check=True)

    def test_check_is_manual(self):
        from io import BytesIO

        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        client = panel.app.test_client()
        with patch(
            "panel.urlopen", return_value=BytesIO(b'{"tag_name":"v1.2.3"}')
        ) as urlopen:
            self.assertEqual(client.post("/api/check-core").status_code, 403)
            with client.session_transaction() as session:
                session.update(admin=True, csrf="test")
            client.get("/api/status")
            urlopen.assert_not_called()
            self.assertEqual(
                client.post("/api/check-core", data={"csrf": "test"}).json["version"],
                "1.2.3",
            )
            urlopen.assert_called_once()

    def test_locked_exit(self):
        from contract import validate_response

        nodes = {"a": dict(role="agent", name="A"), "b": dict(role="agent", name="B")}
        panel.change(
            nodes,
            line(
                name="dual",
                role="dual",
                agent="b",
                kind="shadowsocks",
                note="do not export",
            ),
        )
        target = list(nodes)[-1]
        old = config(nodes, "b")["inbounds"][0]["password"]
        self.assertEqual(config(nodes, "b")["route"]["rules"], [])
        panel.change(nodes, line())
        entry = list(nodes)[-1]
        panel.change(
            nodes, dict(op="route", id=entry, target=target, source="192.0.2.33")
        )
        b = config(nodes, "b")
        self.assertNotEqual(old, b["inbounds"][0]["password"])
        self.assertEqual(
            config(nodes, "a")["outbounds"][1]["password"], b["inbounds"][0]["password"]
        )
        self.assertEqual(b["route"]["rules"][0]["source_ip_cidr"], ["192.0.2.33/32"])
        self.assertEqual(b["route"]["rules"][-1]["action"], "reject")
        self.assertNotIn("do not export", json.dumps(b))
        for host in ("a", "b"):
            reply = panel.heartbeat(nodes, host, "", "")
            validate_response(reply)
            with self.assertRaises(ValueError):
                validate_response(dict(reply, update="forbidden"))
            reply["config"]["inbounds"][0]["unexpected_option"] = True
            with self.assertRaises(ValueError):
                validate_response(reply)
        panel.change(nodes, dict(op="route", id=entry, target=""))
        self.assertEqual(config(nodes, "b")["inbounds"][0]["password"], old)
        panel.change(
            nodes,
            line(
                op="edit",
                id=target,
                agent="b",
                name="locked",
                kind="shadowsocks",
                role="exit",
            ),
        )
        self.assertEqual(config(nodes, "b")["route"]["rules"][0]["action"], "reject")

    def test_key_edits(self):
        nodes = {"a": dict(role="agent", name="A")}
        panel.change(nodes, line())
        entry = list(nodes)[-1]
        old = nodes[entry]["outbound"]
        panel.change(nodes, line(op="edit", id=entry, note="test", short_id="ab12"))
        current = nodes[entry]["outbound"]
        self.assertEqual(current["uuid"], old["uuid"])
        self.assertEqual(current["tls"]["reality"]["short_id"], "ab12")
        with self.assertRaises(ValueError):
            panel.change(nodes, line(op="edit", id=entry, private_key="bad"))
        self.assertEqual(nodes[entry]["outbound"], current)
        panel.change(nodes, line(op="edit", id=entry, rotate="on"))
        self.assertNotEqual(nodes[entry]["outbound"]["uuid"], old["uuid"])

    def test_hardware(self):
        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        client = panel.app.test_client()
        self.assertEqual(client.get("/api/hardware").status_code, 403)
        with client.session_transaction() as s:
            s.update(admin=True, csrf="test")
        self.assertGreater(client.get("/api/hardware").json["disk"], 0)
        html = client.get("/").text
        self.assertNotIn("<table>", html)
        self.assertIn("本机资源", html)

    def test_resolver_strategies(self):
        from contract import STRATEGIES, validate_config

        nodes = {"a": dict(name="A", role="agent"), "b": dict(name="B", role="agent")}
        panel.change(nodes, line(role="exit", kind="shadowsocks"))
        entry = list(nodes)[-1]
        original = config(nodes, "a")
        self.assertEqual(
            original["outbounds"][0]["domain_resolver"],
            dict(server="system", strategy="ipv4_only"),
        )
        self.assertEqual(
            original["route"]["rules"], [dict(inbound=[entry], action="reject")]
        )
        with tempfile.TemporaryDirectory() as d:
            for strategy in STRATEGIES:
                panel.change(nodes, dict(op="strategy", id="a", strategy=strategy))
                cfg = config(nodes, "a")
                validate_config(cfg)
                self.assertEqual(
                    cfg["outbounds"][0]["domain_resolver"]["strategy"], strategy
                )
                self.assertEqual(
                    config(nodes, "b")["outbounds"][0]["domain_resolver"]["strategy"],
                    "ipv4_only",
                )
                self.assertEqual(cfg["route"], original["route"])
                if shutil.which("sing-box"):
                    path = Path(d) / "config.json"
                    path.write_text(json.dumps(cfg))
                    subprocess.run(["sing-box", "check", "-c", str(path)], check=True)
        with self.assertRaises(ValueError):
            panel.change(nodes, dict(op="strategy", id="a", strategy="bogus"))
        cfg["outbounds"][0]["domain_resolver"]["strategy"] = "bogus"
        with self.assertRaises(ValueError):
            validate_config(cfg)
        with patch.object(panel, "cores", {}), patch.object(panel, "status", {}):
            old = panel.heartbeat(nodes, "a", "", "", dict(core_state="running"))
            self.assertNotIn("domain_resolver", old["config"]["outbounds"][0])
            validate_config(old["config"])
            updated = panel.heartbeat(
                nodes,
                "a",
                old["rev"],
                "",
                dict(core_state="running", direct_resolver="1"),
            )
            self.assertNotEqual(updated["rev"], old["rev"])
            self.assertEqual(
                updated["config"]["outbounds"][0]["domain_resolver"]["strategy"],
                "ipv6_only",
            )

    def test_routes(self):
        nodes = {"a": dict(role="agent", name="a"), "b": dict(role="agent", name="b")}
        for idx, kind in enumerate(("vless", "shadowsocks")):
            panel.change(
                nodes,
                line(
                    name="exit" + kind,
                    agent="b",
                    role="exit",
                    kind="shadowsocks",
                    port=5000 + idx,
                    ip="2001:db8::2",
                ),
            )
            target = list(nodes)[-1]
            panel.change(
                nodes,
                line(
                    name="relay" + kind,
                    kind=kind,
                    ip="2001:db8::1",
                    port=6000 + idx,
                    target=target,
                ),
            )
            with self.assertRaises(ValueError):
                panel.change(nodes, dict(op="delete", id=target))
            with self.assertRaises(ValueError):
                panel.change(nodes, line(name="bad", agent=target))
        rules = config(nodes, "a")["route"]["rules"]
        self.assertEqual([r["action"] for r in rules], ["reject", "route"] * 2)
        if shutil.which("sing-box"):
            with tempfile.TemporaryDirectory() as d:
                p = Path(d) / "test.json"
                for agent in ("a", "b"):
                    p.write_text(json.dumps(config(nodes, agent)))
                    subprocess.run(["sing-box", "check", "-c", str(p)], check=True)

    @unittest.skipUnless(shutil.which("sing-box"), "requires sing-box")
    def test_local_apply(self):
        from contextlib import chdir

        import agent

        with tempfile.TemporaryDirectory() as d, chdir(d):
            replies = []

            def fetch(rev, error, **report):
                replies.append((rev, error, report["core_state"]))
                if len(replies) == 1:
                    return dict(rev="test", config=config({}, "local"))

            agent.main(fetch)
            self.assertEqual(replies, [("", "", "starting"), ("test", "", "running")])
            self.assertTrue(Path("data/local/live.json").exists())

    def test_server_operations(self):
        nodes = {}
        panel.change(nodes, dict(op="local"))
        panel.change(nodes, dict(op="rename", id="local", name="Primary"))
        self.assertEqual(nodes["local"]["name"], "Primary")
        with patch.dict("os.environ", PORT="18090"), self.assertRaisesRegex(
            ValueError, "管理面板"
        ):
            panel.change(nodes, line(agent="local", port=18090))
        panel.change(
            nodes, line(agent="local", role="exit", kind="shadowsocks", dual="on")
        )
        entry = list(nodes)[-1]
        self.assertTrue(nodes[entry]["dual"])
        before = config(nodes, "local")
        panel.change(
            nodes,
            line(op="edit", id=entry, agent="local", role="exit", kind="shadowsocks"),
        )
        self.assertFalse(nodes[entry]["dual"])
        with patch.object(panel, "cores", {}), patch.object(panel, "status", {}):
            for cmd, hold, generation in [
                ("pause", True, 0),
                ("resume", False, 0),
                ("restart", False, 1),
            ]:
                panel.heartbeat(
                    nodes, "local", "", "", dict(core_state="running", version="1.14.9")
                )
                panel.change(nodes, dict(op="control", id="local", cmd=cmd))
                r = panel.heartbeat(
                    nodes, "local", "", "", dict(core_state="running", version="1.14.9")
                )
                self.assertEqual((r["paused"], r["generation"]), (hold, generation))
                self.assertNotEqual(before, r["config"])

    def test_agent_lifecycle(self):
        from contextlib import chdir
        from unittest.mock import Mock

        import agent

        events = []
        process = Mock()
        process.poll.return_value = None

        def fetch(rev, error, **report):
            events.append(report["core_state"])
            i = len(events)
            if i > 6:
                return None
            return dict(
                rev="a" if i < 4 else "b",
                config=config({}, "local"),
                paused=i in (3, 4),
                generation=int(i >= 6),
            )

        with tempfile.TemporaryDirectory() as d, chdir(d), patch.object(
            agent.time, "sleep"
        ), patch.object(
            agent.subprocess, "check_output", return_value="sing-box version 1.14.9"
        ), patch.object(
            agent.subprocess, "run"
        ), patch.object(
            agent, "start", return_value=process
        ) as start:
            agent.main(fetch)
            self.assertEqual(
                events,
                [
                    "starting",
                    "running",
                    "running",
                    "paused",
                    "paused",
                    "running",
                    "running",
                ],
            )
            self.assertEqual(start.call_count, 3)
            self.assertEqual(process.terminate.call_count, 3)

    def test_local_agent(self):
        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        c = panel.app.test_client()
        self.assertEqual(c.get("/api/status").status_code, 403)
        with tempfile.TemporaryDirectory() as d, patch.object(
            panel, "store", Path(d) / "nodes.json"
        ), patch.object(panel, "status", {}):
            with c.session_transaction() as session:
                session.update(admin=True, csrf="test")
            r = c.post(
                "/?page=servers",
                data=dict(op="local", csrf="test"),
                follow_redirects=True,
            )
            self.assertIn("内置 Agent", r.text)
            self.assertNotIn("安装命令</button><form", r.text)
            result = panel.local_sync("", "")
            panel.local_sync(result["rev"], "")
            self.assertEqual(c.get("/api/status").json["states"]["local"], "已同步")
            self.assertEqual(c.post("/sync").status_code, 403)
            with patch("panel.time.time", return_value=panel.status["local"][0] + 46):
                self.assertEqual(c.get("/api/status").json["states"]["local"], "离线")
            c.post(
                "/",
                data=dict(
                    op="line",
                    agent="local",
                    csrf="test",
                    name="test",
                    kind="vless",
                    role="relay",
                    ip="192.0.2.1",
                    port="443",
                    sni="example.org",
                ),
            )
            self.assertEqual(len(panel.local_sync("", "")["config"]["inbounds"]), 1)

    def test_sync_cache_and_legacy_client(self):
        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        c = panel.app.test_client()
        with tempfile.TemporaryDirectory() as d, patch.object(
            panel, "store", Path(d) / "nodes.json"
        ), patch.object(panel, "status", {}), patch.object(
            panel, "cores", {}
        ), patch.object(
            panel, "config", wraps=config
        ) as compile_config:
            nodes = {"a": dict(name="A", role="agent", hash=panel.digest("sample"))}
            panel.save(panel.store, nodes)

            def sync(**fields):
                return c.post("/sync", headers={"Authorization": "sample"}, data=fields)

            first = sync().json
            report = dict(rev=first["rev"], core_state="running", applied_generation=0)
            self.assertEqual(sync(**report).status_code, 204)
            self.assertEqual(sync(rev=first["rev"]).json, first)
            self.assertEqual(sync(**report, error="apply").status_code, 200)
            with c.session_transaction() as session:
                session.update(admin=True, csrf="test")
            self.assertEqual(c.get("/api/status").status_code, 200)
            self.assertEqual(compile_config.call_count, 1)
            nodes["a"]["paused"] = True
            panel.save(panel.store, nodes)
            self.assertTrue(sync(**report).json["paused"])
            nodes["a"].update(paused=False, generation=1)
            panel.save(panel.store, nodes)
            self.assertEqual(sync(**report).json["generation"], 1)
            panel.change(nodes, line())
            panel.save(panel.store, nodes)
            self.assertNotEqual(sync(**report).json["rev"], first["rev"])
            self.assertEqual(compile_config.call_count, 4)

    def test_failed_revision_does_not_restart_healthy_fallback(self):
        from contextlib import chdir
        from unittest.mock import Mock

        import agent
        from contract import revision

        live = config({}, "local")
        good = revision(live)
        proc = Mock()
        proc.poll.return_value = None
        events = []

        def fetch(rev, error, **report):
            events.append((rev, error))
            i = len(events)
            if i > 5:
                return None
            return dict(
                config=live, rev=good if i == 1 else "bad", generation=int(i >= 5)
            )

        with tempfile.TemporaryDirectory() as d, chdir(d), patch.object(
            agent.time, "sleep"
        ), patch.object(
            agent.subprocess, "check_output", return_value="sing-box version 1.14.9"
        ), patch.object(
            agent.subprocess, "run"
        ), patch.object(
            agent, "start", side_effect=[proc, RuntimeError("port busy"), proc, proc]
        ) as start:
            agent.main(fetch)
            self.assertEqual(events[2:5], [(good, "apply")] * 3)
            self.assertEqual(start.call_count, 4)
            self.assertEqual(events[-1], ("bad", ""))

    def test_config_logs_and_retry(self):
        from collections import deque

        import agent

        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        c = panel.app.test_client()
        with tempfile.TemporaryDirectory() as d, patch.object(
            panel, "store", Path(d) / "nodes.json"
        ), patch.multiple(
            panel,
            events=deque(maxlen=300),
            confirmed={},
            retries={},
            status={},
            cores={},
            last_reports={},
        ):
            nodes = {"a": dict(name="VPS", role="agent", hash=panel.digest("secret"))}
            panel.change(nodes, line())
            tag = list(nodes)[-1]
            panel.save(panel.store, nodes)
            for path in ("/api/logs", "/api/config/a"):
                self.assertEqual(c.get(path).status_code, 403)
            with c.session_transaction() as sess:
                sess.update(admin=True, csrf="test")
            self.assertEqual(c.post("/api/retry/a").status_code, 403)
            self.assertIn("面板日志", c.get("/?page=logs").text)
            self.assertIsNone(c.get("/api/config/a").json["current"])

            def sync(**report):
                return c.post(
                    "/sync",
                    data=dict(core_state="running", **report),
                    headers={"Authorization": "secret"},
                )

            old = sync().json["rev"]
            sync(rev=old, applied_generation=0)
            panel.change(nodes, line(op="edit", id=tag, port="8443"))
            panel.save(panel.store, nodes)
            cfg = panel.config(nodes, "a")
            msg = "listen tcp 0.0.0.0:8443: bind: address already in use"
            self.assertEqual(agent.affected_tag(msg, cfg), tag)
            new = sync(rev=old).json["rev"]
            bad = dict(
                rev=old,
                error="apply",
                failed_rev=new,
                failed_generation=0,
                reason=agent.failure_reason(msg, "start"),
                failed_tag=tag,
            )
            sync(**bad)
            sync(**bad)
            data = c.get("/api/config/a").json
            self.assertEqual(
                data["current"]["config"]["inbounds"][0]["listen_port"], 443
            )
            self.assertEqual(
                data["target"]["config"]["inbounds"][0]["listen_port"], 8443
            )
            self.assertNotIn(
                nodes[tag]["inbound"]["tls"]["reality"]["private_key"], json.dumps(data)
            )
            errors = [
                e for e in c.get("/api/logs").json["events"] if e["level"] == "error"
            ]
            self.assertEqual(len(errors), 1)
            self.assertIn("端口已被占用", errors[0]["message"])
            self.assertIn("8443", errors[0]["message"])
            for _ in range(2):
                self.assertTrue(
                    c.post("/api/retry/a", data={"csrf": "test"}).json["queued"]
                )
            self.assertEqual(c.get("/api/status").json["states"]["a"], "待下发")
            self.assertEqual(sync(**bad).json["generation"], 1)
            self.assertEqual(c.get("/api/status").json["states"]["a"], "等待应用")
            self.assertEqual(sync(rev=new, applied_generation=1).status_code, 204)
            self.assertEqual(c.get("/api/config/a").json["current"]["rev"], new)
            nodes = panel.read()
            nodes["a"]["paused"] = True
            panel.save(panel.store, nodes)
            c.post("/api/retry/a", data={"csrf": "test"})
            self.assertTrue(sync(rev=new, applied_generation=1).json["paused"])

    def test_release_assets(self):
        client = panel.app.test_client()
        self.assertEqual(client.get("/healthz").status_code, 204)
        for path in (
            "/static/app.js",
            "/static/app.css",
            "/static/icon.svg",
            "/static/icon-192.png",
        ):
            with client.get(path) as r:
                self.assertEqual(r.status_code, 200)
                self.assertTrue(r.headers.get("ETag"))
        self.assertEqual(client.get("/").headers["Cache-Control"], "no-store")

    def test_panel(self):
        panel.app.config.update(
            TESTING=True, SECRET_KEY="test", HASH=panel.generate_password_hash("test")
        )
        c = panel.app.test_client()
        with tempfile.TemporaryDirectory() as d, patch.object(
            panel, "store", Path(d) / "nodes.json"
        ):
            self.assertEqual(c.get("/").status_code, 200)
            with c.session_transaction() as s:
                csrf = s["csrf"]
            self.assertEqual(
                c.post("/", data=dict(password="test", csrf=csrf)).status_code, 302
            )
            c.get("/")
            with c.session_transaction() as s:
                csrf = s["csrf"]
            self.assertEqual(
                c.post("/", data=dict(op="agent", name="demo")).status_code, 403
            )
            form = dict(
                op="agent", name="demo", csrf=csrf, panel="https://sync.example.org"
            )
            r = c.post("/?page=servers", data=form)
            import re

            code = re.search(r"code=([a-zA-Z0-9_-]{43})", r.text)[1]
            self.assertEqual(c.post("/sync").status_code, 403)
            self.assertEqual(c.post("/install", data={"code": "bad"}).status_code, 403)
            script = c.post("/install", data={"code": code})
            self.assertEqual(script.status_code, 200)
            token = script.text
            self.assertRegex(token, r"^[A-Za-z0-9_-]{43}$")
            self.assertNotIn(token, r.text)
            self.assertEqual(c.post("/install", data={"code": code}).status_code, 403)
            a = next(iter(panel.read()))
            self.assertEqual(
                c.post(
                    "/", data=line(agent=a, csrf=csrf), follow_redirects=True
                ).status_code,
                200,
            )
            r = c.post("/sync", headers={"Authorization": token})
            self.assertEqual(len(r.json["config"]["inbounds"]), 1)

            for page in ("overview", "nodes", "servers"):
                self.assertEqual(c.get("/?page=" + page).status_code, 200)
            form.update(op="reissue", id=a)
            r = c.post("/?page=servers", data=form)
            code = re.search(r"code=([a-zA-Z0-9_-]{43})", r.text)[1]
            with patch("panel.time.time", return_value=9999999999):
                self.assertEqual(
                    c.post("/install", data={"code": code}).status_code, 403
                )
            self.assertEqual(
                c.post("/sync", headers={"Authorization": token}).status_code, 200
            )
            for bad in ("http://x", "https://x/abc", "https://x';echo test"):
                with self.assertRaises(ValueError):
                    panel.endpoint(bad)
