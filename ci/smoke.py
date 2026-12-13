"""Exercise the built image over loopback without a real VPS or external network."""

import http.cookiejar
import json
import os
import re
import socket
import subprocess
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
            "/api/change",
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
            current = json.loads(request("/api/config/" + remote)[1]).get("current")
            return current and current["config"]["inbounds"]

        wait_for(current_listeners)
        assert (
            time.monotonic() - start < 4.9
        ), "Agent did not wake on configuration change"
        assert current_listeners()[0]["listen"] == "0.0.0.0"
        for cmd, state in [("pause", "paused"), ("resume", "running")]:
            request("/api/change", dict(csrf=key, op="control", cmd=cmd, id=remote))
            wait_for(lambda expected=state: status()[remote]["state"] == expected)
        proc.terminate()
        proc.wait(timeout=10)
        assert Path("/tmp/native/live.json").exists()
        print("Native WSS enrollment, config, pause and resume passed.")
    finally:
        if proc.poll() is None:
            proc.kill()
        listener.close()


if __name__ == "__main__":
    assert os.getenv("SG_DISPOSABLE_TEST") == "yes"
    csrf = json.loads(request("/api/session")[1])["csrf"]
    key = json.loads(
        request("/api/login", dict(csrf=csrf, password="test-demo-only"))[1]
    )["csrf"]
    reply = json.loads(
        request(
            "/api/change",
            dict(csrf=key, op="agent", name="Remote", panel="https://sync.example.org"),
        )[1]
    )
    code = re.search(r"code=([a-zA-Z0-9_-]{43})", reply["command"])[1]
    _, token = request("/install", dict(code=code))
    test_native(token, key)
