import hashlib, json, os, subprocess, time
from pathlib import Path
from urllib.request import Request, HTTPRedirectHandler, build_opener
from urllib.parse import urlencode


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def start(path):
    if not json.loads(path.read_bytes())["inbounds"]:
        return None
    p = subprocess.Popen(["sing-box", "run", "-c", str(path)])
    time.sleep(1)
    if p.poll() is not None:
        raise RuntimeError("sing-box failed to start")
    return p


def stop(p):
    if p and p.poll() is None:
        p.terminate()
        try:
            p.wait(6)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()


def main():
    os.umask(0o077)
    url = os.environ["PANEL"].rstrip("/") + "/sync"
    if not url.startswith("https://"):
        raise SystemExit("HTTPS required")
    client = build_opener(NoRedirect)
    live, tmp = Path("data/live.json"), Path("data/new.json")
    proc = None
    rev = error = ""
    while True:
        try:
            if proc and proc.poll() is not None:
                proc = None
                rev, error = "", "crash"
            if not proc and live.exists() and not rev:
                try:
                    proc = start(live)
                    rev = hashlib.sha256(
                        json.dumps(
                            json.loads(live.read_bytes()), sort_keys=True
                        ).encode()
                    ).hexdigest()
                    error = ""
                except RuntimeError:
                    error = "start"
            req = Request(
                url,
                urlencode(dict(rev=rev, error=error)).encode(),
                headers={"Authorization": os.environ["TOKEN"]},
            )
            with client.open(req, timeout=10) as response:
                result = json.load(response)
            if rev != result["rev"]:
                error = "apply"
                tmp.write_text(json.dumps(result["config"]))
                subprocess.run(
                    ["sing-box", "check", "-c", str(tmp)], check=True, timeout=15
                )
                stop(proc)
                proc = None
                rev = ""
                try:
                    proc = start(tmp)
                    tmp.replace(live)
                except Exception:
                    stop(proc)
                    proc = start(live) if live.exists() else None
                    raise
                rev = result["rev"]
            error = ""
        except Exception as exc:
            print("Sync:", type(exc).__name__, str(exc), flush=True)
        time.sleep(10)


if __name__ == "__main__":
    main()
