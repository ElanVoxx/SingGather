"""Isolated container test; no network outside the disposable CI stack."""

import os, json, time, urllib.request, urllib.parse, urllib.error, http.cookiejar

base = "http://127.0.0.1:8090"
# This Docker test has only an isolated loopback socket, without the HTTPS proxy.
# Accept Secure cookies over this test transport only. The Go tests check the flag.
client = urllib.request.build_opener(
    urllib.request.ProxyHandler({}),
    urllib.request.HTTPCookieProcessor(
        http.cookiejar.CookieJar(
            policy=http.cookiejar.DefaultCookiePolicy(
                secure_protocols=("https", "http")
            )
        )
    ),
)


def request(path, data=None):
    with client.open(
        base + path,
        None if data is None else urllib.parse.urlencode(data).encode(),
        timeout=5,
    ) as response:
        return response.read()


def api(path, data=None):
    return json.loads(request("/api/" + path, data))


def wait(condition):
    for _ in range(80):
        try:
            if condition():
                return
        except urllib.error.URLError:
            pass
        time.sleep(0.25)
    raise RuntimeError("panel not ready")


wait(lambda: request("/healthz") == b"")
assert b"SingGather" in request("/")
csrf = api("session")["csrf"]
key = api("login", dict(csrf=csrf, password="test-demo-only"))["csrf"]
state = api("panel")
if os.getenv("SG_RESTARTED"):
    assert len(api("hardware")["history"]) >= 2
    assert any(n["id"] == "local" for n in state["nodes"])
    print("PASS saved chart history after restart")
    raise SystemExit(0)
assert not state["nodes"]
assert state["prefs"]["secure"]
wait(lambda: len(api("hardware").get("history") or []) >= 2)
api("change", dict(op="local", csrf=key))
wait(lambda: api("status")["states"]["local"] == "已同步")
for command, expected in [("pause", "paused"), ("resume", "running")]:
    api("change", dict(op="control", cmd=command, id="local", csrf=key))
    wait(lambda desired=expected: api("status")["cores"]["local"]["state"] == desired)
assert api(
    "rulesets",
    dict(
        domains="example.org\n192.0.2.1",
        slug="sample",
        public="on",
        revision="",
        csrf=key,
    ),
)["saved"]
guest = urllib.request.build_opener(urllib.request.ProxyHandler({}))
with guest.open(base + "/share/sample.srs", timeout=5) as response:
    assert response.read().startswith(b"SRS")
    assert "Set-Cookie" not in response.headers
print("PASS login, local agent control and SRS publication")
