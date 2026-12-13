import shutil
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import panel
from console_ui import Console, domains, compile_srs


class ConsoleTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.ui = panel.console
        for attr, value in [
            ("folder", self.root / "rulesets"),
            ("path", self.root / "preferences.json"),
            ("options", self.ui.options.copy()),
            ("active_until", 0),
        ]:
            p = patch.object(self.ui, attr, value)
            p.start()
            self.addCleanup(p.stop)
        panel.app.config.update(TESTING=True, SECRET_KEY="test")
        self.client = panel.app.test_client()
        self.guest = panel.app.test_client()
        with self.client.session_transaction() as s:
            s.update(admin=True, csrf="abc")

    def test_domains(self):
        self.assertEqual(
            domains("OKEmby.org.\nfeimu.tv,okemby.org"), ["okemby.org", "feimu.tv"]
        )
        for bad in [
            "127.0.0.1",
            "a/b.net",
            "https://example.org",
            "*.tv",
            "-a.com",
            "x.com:80",
            "",
        ]:
            with self.assertRaises(ValueError):
                domains(bad)

    def test_publish(self):
        url = "/share/emby.srs"
        api = "/api/rulesets"
        form = dict(
            slug="emby", domains="okemby.org\nfeimu.tv", csrf="abc", public="on"
        )
        self.assertEqual(self.guest.post(api, data=form).status_code, 403)
        self.assertEqual(
            self.client.post(api, data=form | {"csrf": "no"}).status_code, 403
        )
        self.assertEqual(
            self.client.post(api, data=form | {"slug": "../auth"}).status_code, 400
        )
        with patch("console_ui.compile_srs", return_value=b"SRSfirst"):
            self.assertTrue(self.client.post(api, data=form).json["saved"])
        self.ui.active_until = 0
        response = self.guest.get(url)
        self.assertEqual(response.data, b"SRSfirst")
        self.assertEqual(self.ui.active_until, 0)
        self.assertEqual(
            self.guest.get(
                url, headers={"If-None-Match": response.headers["ETag"]}
            ).status_code,
            304,
        )
        for path in [
            "/share/",
            "/share/emby.json",
            "/share/../auth.srs",
            "/share/%2e%2e%2fauth.srs",
        ]:
            self.assertEqual(self.guest.get(path).status_code, 404)
        self.assertEqual(self.client.post(api, data=form).status_code, 409)
        form["revision"] = self.ui.listing()[0]["revision"]
        with patch("console_ui.compile_srs", side_effect=ValueError("failed")):
            self.assertEqual(self.client.post(api, data=form).status_code, 400)
        self.assertEqual(self.guest.get(url).data, b"SRSfirst")
        with patch("console_ui.compile_srs", return_value=b"SRSnext"):
            self.client.post(api, data=form | {"domains": "feimu.tv"})
        self.assertEqual(self.guest.get(url).data, b"SRSnext")
        self.ui.options["sharing"] = False
        self.assertEqual(self.guest.get(url).status_code, 404)
        self.ui.options["sharing"] = True
        form["revision"] = self.ui.listing()[0]["revision"]
        form.pop("public")
        with patch("console_ui.compile_srs", return_value=b"SRSprivate"):
            self.client.post(api, data=form)
        self.assertEqual(self.guest.get(url).status_code, 404)
        form.update(delete="1", revision=self.ui.listing()[0]["revision"])
        self.assertTrue(self.client.post(api, data=form).json["saved"])
        self.assertFalse(self.ui.listing())

    def test_settings(self):
        form = dict(csrf="abc", hours=8, attempts=5, idle=45)
        self.assertEqual(
            self.guest.post("/api/preferences", data=form).status_code, 403
        )
        self.assertEqual(
            self.client.post("/api/preferences", data=form).status_code, 302
        )
        stored = Console(self.root)
        self.assertFalse(stored.options["sharing"])
        self.assertEqual(stored.delay(), 45)
        self.assertEqual(self.ui.delay(), 5)
        self.assertEqual([stored.allow_login() for _ in range(6)], [True] * 5 + [False])
        with self.client.session_transaction() as s:
            s["issued"] = 1
        self.assertEqual(self.client.get("/api/status").status_code, 403)

    @unittest.skipUnless(shutil.which("sing-box"), "requires sing-box")
    def test_compile(self):
        self.assertTrue(compile_srs(["okemby.org", "feimu.tv"]).startswith(b"SRS"))

    def test_heartbeat(self):
        nodes = panel.Snapshot(
            {"sample": dict(role="agent", name="A", hash=panel.digest("sample"))}
        )
        with patch.object(panel, "snapshot", return_value=nodes), patch.object(
            panel, "intervals", {}
        ), patch.object(panel, "status", {}):

            def post(**data):
                return self.guest.post(
                    "/sync", headers={"Authorization": "sample"}, data=data
                )

            rev = post().json["rev"]
            report = dict(
                core_state="running", rev=rev, applied_generation="0", adaptive="1"
            )
            self.assertEqual(post(**report).headers["X-SG-Next"], "30")
            self.assertEqual(panel.offline_after("sample"), 70)
            self.client.get("/?page=settings")
            self.assertEqual(post(**report).headers["X-SG-Next"], "5")
            self.assertNotIn("X-SG-Next", post(**(report | {"adaptive": "0"})).headers)
