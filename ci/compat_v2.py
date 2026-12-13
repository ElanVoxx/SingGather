"""Exercise v1 -> v2 with disposable records, never a production directory."""

import json, os, secrets, subprocess, tempfile, sys
from pathlib import Path

sys.path.insert(0, os.getenv("SG_V1_SOURCE", str(Path(__file__).resolve().parents[1])))
import panel, core
from test_app import line


def fixture(root):
    nodes = {
        k: dict(name=k, role="agent", hash=panel.digest(secrets.token_urlsafe(32)))
        for k in ["one", "two", "three"]
    }
    nodes["two"]["strategy"] = "prefer_ipv6"
    panel.change(
        nodes,
        line(name="出口", agent="two", kind="shadowsocks", role="dual", ip="192.0.2.8"),
    )
    dest = list(nodes)[-1]
    panel.change(nodes, line(name="direct", agent="one", port=10001))
    direct = list(nodes)[-1]
    panel.change(
        nodes,
        dict(
            op="route",
            id=direct,
            mode="clone",
            target=dest,
            clone_name="via",
            clone_port="10002",
            source="192.0.2.7",
            inherit="on",
            exit_host="192.0.2.33",
            exit_port="10101",
        ),
    )
    panel.change(
        nodes, dict(op="url", url="socks5://user:demo@example.org:1080#Sample")
    )
    panel.change(
        nodes,
        line(
            name="IPv6",
            agent="three",
            kind="shadowsocks",
            port=10003,
            ip="2001:db8::2",
            target=list(nodes)[-1],
        ),
    )
    expected = {
        id: panel.revision(core.config(nodes, id)) for id in ("one", "two", "three")
    }
    (root / "nodes.json").write_text(json.dumps(nodes))
    (root / "auth.json").write_text(
        json.dumps({"HASH": panel.generate_password_hash("preview-password")})
    )
    (root / "preferences.json").write_text(
        json.dumps(dict(hours=8, attempts=5, idle=30, sharing=True, secure=False))
    )
    return nodes, expected


def check(binary):
    with tempfile.TemporaryDirectory() as folder:
        root = Path(folder)
        nodes, expected = fixture(root)
        env = {**os.environ, "SG_DATA": str(root / "next")}
        env.pop("DATABASE_URL", None)
        subprocess.run([binary, "import-v1", folder], env=env, check=True)
        assert (
            subprocess.run(
                [binary, "import-v1", folder], env=env, stderr=subprocess.DEVNULL
            ).returncode
            != 0
        )
        actual = subprocess.check_output([binary, "verify"], env=env, text=True)
        assert (
            dict(row.split() for row in actual.splitlines()) == expected
        ), "config revision mismatch"
        assert json.loads((root / "nodes.json").read_text()) == nodes
        print(
            "V1/V2 identical configuration digests: direct, parallel mapped relay, locked exit, IPv6, external SOCKS."
        )


if __name__ == "__main__":
    check(sys.argv[1])
