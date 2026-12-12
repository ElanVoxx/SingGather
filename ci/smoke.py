"""Exercise the built image over loopback without a real VPS or external network."""

import http.cookiejar
import json
import os
import re
import secrets
import socket
import subprocess
import sys
import time
import urllib.parse
import urllib.request

base = "http://127.0.0.1:8090"
client = urllib.request.build_opener(
    urllib.request.ProxyHandler({}),
    urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
)


def request(path, data=None, token=None):
    headers = {"Authorization": token} if token else {}
    body = urllib.parse.urlencode(data).encode() if data is not None else None
    req = urllib.request.Request(base + path, body, headers)
    with client.open(req, timeout=4) as r:
        return r.status, r.read().decode()


def wait_for(condition):
    for _ in range(80):
        try:
            if condition():
                return
        except urllib.error.URLError:
            pass
        time.sleep(0.25)
    raise RuntimeError("panel or local Agent not ready")


def check():
    wait_for(lambda: request("/healthz")[0] == 204)
    for path in ("/static/app.js", "/static/app.css"):
        assert request(path)[0] == 200

    def csrf(html):
        return re.search(r'name=csrf value="([a-f0-9]+)"', html)[1]

    _, home = request("/", dict(csrf=csrf(request("/")[1]), password=password))
    key = csrf(home)
    request("/?page=servers", dict(csrf=key, op="local"))
    wait_for(
        lambda: json.loads(request("/api/status")[1])["states"]["local"] == "已同步"
    )
    assert json.loads(request("/api/config/local")[1])["current"]
    # A real bind conflict must restore the old core, then retry successfully.
    with socket.socket() as busy:
        busy.bind(("127.0.0.1", 0))
        busy.listen()
        port = busy.getsockname()[1]
        request(
            "/?page=nodes",
            dict(
                csrf=key,
                op="line",
                name="smoke-exit",
                agent="local",
                role="exit",
                kind="shadowsocks",
                ip="127.0.0.1",
                port=port,
            ),
        )
        wait_for(
            lambda: json.loads(request("/api/status")[1])["states"]["local"]
            == "应用失败"
        )
        diagnostic = json.loads(request("/api/config/local")[1])
        assert diagnostic["current"]["config"]["inbounds"] == []
        assert diagnostic["target"]["config"]["inbounds"][0]["password"] == "***"
        assert "端口已被占用" in diagnostic["reason"], diagnostic["reason"]
    request("/api/retry/local", dict(csrf=key))
    wait_for(
        lambda: json.loads(request("/api/status")[1])["states"]["local"] == "已同步"
    )
    assert (
        json.loads(request("/api/config/local")[1])["current"]["config"]["inbounds"][0][
            "listen_port"
        ]
        == port
    )
    assert any(
        "重新下发" in row["message"]
        for row in json.loads(request("/api/logs")[1])["events"]
    )
    _, page = request(
        "/?page=servers",
        dict(csrf=key, op="agent", name="smoke", panel="https://sync.example.org"),
    )
    code = re.search(r"code=([a-zA-Z0-9_-]{43})", page)[1]
    _, token = request("/install", dict(code=code))
    reply = json.loads(request("/sync", {}, token)[1])
    report = dict(
        rev=reply["rev"], core_state="running", applied_generation=reply["generation"]
    )
    assert request("/sync", report, token) == (204, "")
    print("Panel health, assets, login, local core, enrollment and sync passed.")


if __name__ == "__main__":
    if os.environ.get("SG_DISPOSABLE_TEST") != "yes":
        sys.exit("Run only in a disposable container")
    password = secrets.token_urlsafe(24)
    subprocess.run(
        [sys.executable, "panel.py", "password"],
        input=password + "\n",
        text=True,
        check=True,
    )
    with subprocess.Popen([sys.executable, "panel.py"]) as server:
        try:
            check()
        finally:
            server.terminate()
