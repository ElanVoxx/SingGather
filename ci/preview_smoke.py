"""Isolated container test; no network outside the disposable CI stack."""

import json, time, urllib.request, urllib.parse, urllib.error, http.cookiejar

base = "http://127.0.0.1:8090"
client = urllib.request.build_opener(
    urllib.request.ProxyHandler({}),
    urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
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
    raise RuntimeError("preview not ready")


wait(lambda: request("/healthz") == b"")
assert request("/share/sample.srs").startswith(b"SRS")
assert b"SingGather" in request("/")
csrf = api("session")["csrf"]
key = api("login", dict(csrf=csrf, password="preview-password"))["csrf"]
state = api("panel")
assert any(n["name"] == "legacy" for n in state["nodes"])
wait(lambda: api("status")["states"]["local"] == "已同步")
for command, expected in [("pause", "paused"), ("resume", "running")]:
    api("change", dict(op="control", cmd=command, id="local", csrf=key))
    wait(lambda: api("status")["cores"]["local"]["state"] == expected)
assert api(
    "rulesets",
    dict(
        domains="example.org\n192.0.2.1",
        slug="sample",
        public="on",
        revision="imported",
        csrf=key,
    ),
)["saved"]
assert request("/share/sample.srs").startswith(b"SRS")
print("PASS v1 data import, old password, local agent control and stable SRS links")
