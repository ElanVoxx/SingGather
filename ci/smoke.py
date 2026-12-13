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


def test_native(token, key):
    import datetime
    import ipaddress
    import shutil
    import ssl
    import threading
    from pathlib import Path

    from cryptography import x509
    from cryptography.hazmat.primitives import hashes, serialization
    from cryptography.hazmat.primitives.asymmetric import rsa

    # Test-only TLS terminator in the isolated CI container; mirrors host Caddy.
    private = rsa.generate_private_key(public_exponent=65537, key_size=2048)
    name = x509.Name([x509.NameAttribute(x509.oid.NameOID.COMMON_NAME, "localhost")])
    now = datetime.datetime.now(datetime.timezone.utc)
    cert = (
        x509.CertificateBuilder()
        .subject_name(name)
        .issuer_name(name)
        .public_key(private.public_key())
        .serial_number(1)
        .not_valid_before(now - datetime.timedelta(minutes=5))
        .not_valid_after(now + datetime.timedelta(hours=1))
        .add_extension(
            x509.SubjectAlternativeName(
                [x509.IPAddress(ipaddress.ip_address("127.0.0.1"))]
            ),
            False,
        )
        .sign(private, hashes.SHA256())
    )
    Path("/tmp/sg.crt").write_bytes(cert.public_bytes(serialization.Encoding.PEM))
    Path("/tmp/sg.key").write_bytes(
        private.private_bytes(
            serialization.Encoding.PEM,
            serialization.PrivateFormat.PKCS8,
            serialization.NoEncryption(),
        )
    )
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain("/tmp/sg.crt", "/tmp/sg.key")
    listener = socket.socket()
    listener.bind(("127.0.0.1", 0))
    listener.listen()

    def copy(a, b):
        try:
            while data := a.recv(65536):
                b.sendall(data)
        except OSError:
            pass
        finally:
            a.close()
            b.close()

    def bridge():
        tls = context.wrap_socket(listener.accept()[0], server_side=True)
        upstream = socket.create_connection(("127.0.0.1", 8090))
        threading.Thread(target=copy, args=(tls, upstream), daemon=True).start()
        copy(upstream, tls)

    threading.Thread(target=bridge, daemon=True).start()
    Path("/run/sg-agent").mkdir(parents=True, exist_ok=True)
    binary = Path("/opt/singgather/native/bin/sing-box")
    binary.parent.mkdir(parents=True, exist_ok=True)
    binary.symlink_to(shutil.which("sing-box"))
    env = dict(
        os.environ,
        SSL_CERT_FILE="/tmp/sg.crt",
        PANEL=f"https://127.0.0.1:{listener.getsockname()[1]}",
        TOKEN=token,
    )
    Path("/tmp/native").mkdir()
    proc = subprocess.Popen(["/tests/sg-agent-linux-amd64"], cwd="/tmp/native", env=env)
    try:
        wait_for(lambda: Path("/run/sg-agent/ready").exists())

        def status():
            return json.loads(request("/api/status")[1])["cores"]

        remote = next(k for k, v in status().items() if v["runtime"] == "Go · WSS")
        start = time.monotonic()
        # A non-local advertised IP must not be passed to bind(2).
        request(
            "/?page=nodes",
            dict(
                csrf=key,
                op="line",
                name="nat-test",
                agent=remote,
                role="exit",
                kind="shadowsocks",
                ip="192.0.2.33",
                port=24123,
            ),
        )

        def current_listeners():
            current = json.loads(request("/api/config/" + remote)[1])["current"]
            return current and current["config"]["inbounds"]

        wait_for(current_listeners)
        assert (
            time.monotonic() - start < 4.9
        ), "Agent did not wake on configuration change"
        assert current_listeners()[0]["listen"] == "0.0.0.0"
        for cmd, state in [("pause", "paused"), ("resume", "running")]:
            request("/?page=servers", dict(csrf=key, op="control", cmd=cmd, id=remote))
            wait_for(lambda expected=state: status()[remote]["state"] == expected)
        proc.terminate()
        proc.wait(timeout=10)
        assert Path("/tmp/native/live.json").exists()
        print("Native WSS enrollment, config, pause and resume passed.")
    finally:
        if proc.poll() is None:
            proc.kill()
        listener.close()


def check():
    wait_for(lambda: request("/healthz")[0] == 204)
    for path in ("/static/app.js", "/static/app.css"):
        assert request(path)[0] == 200

    def csrf(html):
        return re.search(r'name=csrf value="([a-f0-9]+)"', html)[1]

    _, home = request("/", dict(csrf=csrf(request("/")[1]), password=password))
    key = csrf(home)
    assert "ruleForm" in request("/?page=rules")[1]
    assert "preferences" in request("/?page=settings")[1]
    assert json.loads(
        request(
            "/api/rulesets",
            dict(
                csrf=key,
                slug="sample",
                domains="example.org\n192.0.2.8\n198.51.100.0/24\n2001:db8::/48",
                public="on",
            ),
        )[1]
    )["saved"]
    with urllib.request.build_opener(urllib.request.ProxyHandler({})).open(
        base + "/share/sample.srs", timeout=5
    ) as download:
        first = download.read()
        assert first.startswith(b"SRS")
        assert "Set-Cookie" not in download.headers

    def update_share(public):
        html = request("/?page=rules")[1]
        rev = re.search(r'"revision":\s*"([a-f0-9]+)"', html)[1]
        result = request(
            "/api/rulesets",
            dict(
                csrf=key,
                slug="sample",
                domains="example.net",
                revision=rev,
                public=public,
            ),
        )
        assert json.loads(result[1])["saved"]

    anonymous = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    update_share("on")
    with anonymous.open(base + "/share/sample.srs", timeout=5) as download:
        second = download.read()
        assert second.startswith(b"SRS") and second != first
    update_share("off")
    try:
        anonymous.open(base + "/share/sample.srs", timeout=5)
    except urllib.error.HTTPError as exc:
        assert exc.code == 404
    else:
        raise AssertionError("private SRS is accessible")
    print("SRS compilation, anonymous download, replacement and unpublish passed.")
    if os.environ.get("DATABASE_URL"):
        assert "old" in json.loads(request("/api/status")[1])["states"]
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
    if os.path.exists("/tests/sg-agent-linux-amd64"):
        test_native(token, key)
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
    if os.environ.get("DATABASE_URL"):
        with open("data/nodes.json", "w") as f:
            json.dump({"old": dict(role="agent", name="legacy")}, f)
    with subprocess.Popen(["sg-server"]) as server:
        try:
            check()
        finally:
            server.terminate()
