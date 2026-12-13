"""Exercise the installed helper with synthetic UFW output, never the host firewall."""

import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import Mock

script = (Path(__file__).resolve().parents[1] / "install.sh").read_text(encoding="utf8")
assert script.count("<<'PYUFW'") == 1
fw = {"__name__": "sg_ufw"}
exec(script.split("<<'PYUFW'\n")[1].split("\nPYUFW")[0], fw)
owned = "51231                     ALLOW       Anywhere                   # SingboxGather-auto\n51231 (v6)                ALLOW       Anywhere (v6)              # SingboxGather-auto\n"


class Firewall(unittest.TestCase):
    def test_other_firewall(self):
        fw["standalone"] = lambda: False
        fw["run"] = Mock()
        fw["main"]()
        fw["run"].assert_not_called()

    def test_plan(self):
        plan = fw["plan"]
        self.assertEqual(plan(owned, {51231}, {51231}, set()), ([], [], []))
        self.assertEqual(plan(owned, {51232}, {51232}, set()), ([51232], [51231], []))
        self.assertEqual(plan(owned, set(), set(), set()), ([], [51231], []))
        self.assertEqual(
            plan(owned + "51231 ALLOW Anywhere # admin\n", set(), set(), set()),
            ([], [], []),
        )
        self.assertEqual(
            plan(
                "51231/tcp ALLOW Anywhere\n5000:5020/udp DENY Anywhere\n",
                {51231, 5005},
                {51231, 5005},
                set(),
            ),
            ([], [], [5005, 51231]),
        )
        self.assertEqual(plan("", {1234}, set(), set()), ([], [], []))

    def test_sockets(self):
        fw["managed_pid"] = lambda pid, port, cfg: pid in ("1", "12")
        active, blocked = fw["listeners"](
            """tcp LISTEN 0 4096 *:51231 *:* users:(("sing-box",pid=12,fd=5))
udp UNCONN 0 0 0.0.0.0:51231 0.0.0.0:* users:(("sing-box",pid=12,fd=6))
tcp LISTEN 0 128 [::]:2222 [::]:* users:(("sshd",pid=9,fd=3))
udp UNCONN 0 0 *:4444 *:* users:(("other",pid=15,fd=3))
tcp LISTEN 0 64 *:5555 *:* users:(("sing-box",pid=99,fd=6))""",
            {},
        )
        self.assertEqual(active, {51231})
        self.assertEqual(blocked, {22, 8090, 2222, 4444, 5555})

    @unittest.skipUnless(hasattr(os, "O_NOFOLLOW"), "Linux only")
    def test_live_only(self):
        with tempfile.TemporaryDirectory() as d:
            folder = Path(d).resolve()
            fw["standalone"] = lambda: True
            fw["managed_pid"] = lambda pid, port, cfg: port in cfg["agent"]
            fw["ROOT"] = folder
            fw["SOURCES"] = {"agent": folder}
            (folder / "agent").touch()

            def save(name, port):
                (folder / name).write_text(
                    json.dumps(
                        {
                            "inbounds": [{"type": "vless", "listen_port": port}],
                            "outbounds": [{"server_port": 443}],
                        }
                    )
                )

            save("live.json", 51231)
            save("new.json", 59999)
            sock = 'tcp LISTEN 0 32 *:51231 *:* users:(("sing-box",pid=1,fd=2))'
            fw["run"] = Mock(side_effect=["Status: active\n", sock, "ok"])
            fw["main"]()
            fw["run"].assert_called_with(
                "/usr/sbin/ufw", "allow", "51231", "comment", fw["TAG"]
            )
            (folder / "paused").touch()
            fw["run"] = Mock(side_effect=["Status: active\n" + owned, sock, "ok"])
            fw["main"]()
            fw["run"].assert_called_with("/usr/sbin/ufw", "delete", "allow", "51231")
            (folder / "paused").unlink()
            fw["run"] = Mock(return_value="Status: inactive")
            fw["main"]()
            self.assertEqual(fw["run"].call_count, 1)
            for value in (True, 0, 65536, "22", -5):
                save("live.json", value)
                with self.assertRaises(ValueError):
                    fw["read_ports"](folder)
            (folder / "live.json").unlink()
            (folder / "live.json").symlink_to(folder / "new.json")
            with self.assertRaises(OSError):
                fw["read_ports"](folder)


if __name__ == "__main__":
    unittest.main()
