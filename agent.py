import socket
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


def addresses():
    # Ask the kernel for the default source address without sending any data.
    result = {}
    for key, family, dest in [
        ("ipv4", socket.AF_INET, "1.1.1.1"),
        ("ipv6", socket.AF_INET6, "2606:4700:4700::1111"),
    ]:
        try:
            with socket.socket(family, socket.SOCK_DGRAM) as sock:
                sock.connect((dest, 53))
                result[key] = sock.getsockname()[0]
        except OSError:
            pass
    return result


def remote_sync():
    url = os.environ["PANEL"].rstrip("/") + "/sync"
    if not url.startswith("https://"):
        raise SystemExit("HTTPS required")
    client = build_opener(NoRedirect)

    def fetch(rev, error):
        req = Request(
            url,
            urlencode(dict(rev=rev, error=error, **addresses())).encode(),
            headers={
                "Authorization": os.environ["TOKEN"],
                "User-Agent": "SingboxGather-Agent/1",
            },
        )
        with client.open(req, timeout=10) as response:
            result = json.load(response)
        if not isinstance(result.get("config"), dict) or not result.get("rev"):
            raise ValueError("面板响应格式无效，请检查 /sync 反代")
        return result

    return fetch


def main(local_sync=None):
    os.umask(0o077)
    fetch = local_sync or remote_sync()
    directory = Path("data/local" if local_sync else "data")
    directory.mkdir(parents=True, exist_ok=True)
    live, tmp = directory / "live.json", directory / "new.json"
    ready = Path("/tmp/sg-synced")
    if not local_sync:
        ready.unlink(missing_ok=True)
    proc = None
    rev = error = ""
    while True:
        try:
            if proc and proc.poll() is not None:
                proc = None
                rev, error = "", "crash"
            if not local_sync and not proc and live.exists() and not rev:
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
            result = fetch(rev, error)
            if result is None:
                stop(proc)
                return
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
                # Acknowledge the applied revision without waiting a polling cycle.
                error = ""
                continue
            if not local_sync and not ready.exists():
                ready.touch()
                print("Agent: 面板已确认心跳，配置已应用", flush=True)
            error = ""
        except Exception as exc:
            if not local_sync:
                ready.unlink(missing_ok=True)
                if getattr(exc, "code", None) == 403:
                    print(
                        "面板拒绝同步：检查服务器绑定、令牌或反代访问限制", flush=True
                    )
                elif isinstance(exc, json.JSONDecodeError):
                    print("同步未返回 JSON，请检查 /sync 是否被反代到面板", flush=True)
            print("Sync:", type(exc).__name__, str(exc), flush=True)
        time.sleep(3 if local_sync else 10)


if __name__ == "__main__":
    main()
