import json
import os
import re
import socket
import subprocess
import sys
import threading
import time
from collections import deque
from pathlib import Path
from urllib.parse import urlencode
from urllib.request import HTTPRedirectHandler, Request, build_opener

from contract import revision, validate_config, validate_response


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class CoreFailure(RuntimeError):
    def __init__(self, output):
        super().__init__(failure_reason(output, "start"))
        self.output = output


def affected_tag(output, config):
    for inbound in config["inbounds"]:
        host = inbound["listen"]
        port = inbound["listen_port"]
        address = f"[{host}]:{port}" if ":" in host else f"{host}:{port}"
        if (
            re.search(re.escape(address) + r"(?!\d)", output)
            or f"[{inbound['tag']}]" in output
        ):
            return inbound["tag"]
    return ""


def failure_reason(output, default):
    # Only diagnostic codes cross the wire; stderr can contain private key material.
    text = output.lower()
    for pattern, code in [
        ("address already in use", "port_busy"),
        ("cannot assign requested address", "bad_ip"),
        ("permission denied", "permission"),
        ("unknown field", "unknown_field"),
        ("invalid key", "invalid_key"),
        ("no such host", "dns"),
        ("connection refused", "refused"),
        ("network is unreachable", "network"),
    ]:
        if pattern in text:
            return code
    return default


def capture_errors(pipe, tail):
    with pipe:
        for line in pipe:
            tail.append(line[-1500:])
            print(line, end="", file=sys.stderr, flush=True)


def start(path):
    validate_config(json.loads(path.read_bytes()))
    p = subprocess.Popen(
        ["sing-box", "run", "-c", str(path)],
        stderr=subprocess.PIPE,
        text=True,
        encoding="utf-8",
        errors="replace",
    )
    tail = deque(maxlen=12)
    reader = threading.Thread(target=capture_errors, args=(p.stderr, tail), daemon=True)
    reader.start()
    time.sleep(1)
    if p.poll() is not None:
        reader.join(timeout=1)
        raise CoreFailure("".join(list(tail)))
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

    def fetch(rev, error, **report):
        req = Request(
            url,
            urlencode(dict(rev=rev, error=error, **report, **addresses())).encode(),
            headers={
                "Authorization": os.environ["TOKEN"],
                "User-Agent": "SingGather-Agent/1",
            },
        )
        with client.open(req, timeout=10) as response:
            if (
                response.status == 204
                and rev
                and "applied_generation" in report
                and not error
                and report.get("core_state") in ("running", "paused")
            ):
                return dict(
                    rev=rev,
                    paused=report["core_state"] == "paused",
                    generation=report["applied_generation"],
                )
            body = response.read(4 * 1024 * 1024 + 1)
            if len(body) > 4 * 1024 * 1024:
                raise ValueError("面板响应过大")
            result = json.loads(body)
        validate_response(result)
        return result

    return fetch


class Sampler:
    """One background TCP connect at a time, only to live exit outbounds."""

    def __init__(self):
        self.rev = None
        self.due = {}
        self.worker = None
        self.result = None

    def measure(self, rev, endpoint):
        start = time.monotonic()
        try:
            with socket.create_connection(
                (endpoint["server"], endpoint["server_port"]), timeout=3
            ):
                ms = max(1, int((time.monotonic() - start) * 1000))
        except (OSError, UnicodeError, ValueError):
            ms = -1
        self.result = (rev, endpoint["tag"][5:], ms)

    def report(self, report, rev, live):
        if not rev or (self.worker and self.worker.is_alive()):
            return
        if self.result:
            old, target, ms = self.result
            self.result = None
            if old == rev:
                report.update(probe_target=target, probe_ms=ms)
        if self.rev != rev:
            try:
                cfg = json.loads(live.read_bytes())
            except (OSError, ValueError):
                return
            self.exits = {
                o["tag"]: o for o in cfg["outbounds"] if o["tag"].startswith("exit-")
            }
            self.due = {tag: self.due.get(tag, 0) for tag in self.exits}
            self.rev = rev
        if not self.due:
            return
        tag = min(self.due, key=self.due.get)
        now = time.monotonic()
        if self.due[tag] > now:
            return
        self.due[tag] = now + 300
        self.worker = threading.Thread(
            target=self.measure, args=(rev, self.exits[tag]), daemon=True
        )
        self.worker.start()


def main(local_sync=None, local_delay=None, wake=None):
    os.umask(0o077)
    fetch = local_sync or remote_sync()
    sampler = Sampler()
    directory = Path("data/local" if local_sync else "data")
    directory.mkdir(parents=True, exist_ok=True)
    live, tmp = directory / "live.json", directory / "new.json"
    ready = Path("/tmp/sg-synced")
    if not local_sync:
        ready.unlink(missing_ok=True)
    paused = directory / "paused"
    version = (
        subprocess.check_output(["sing-box", "version"], text=True, timeout=10)
        .splitlines()[0]
        .split()[-1]
    )
    proc = None
    rev = error = ""
    generation = None
    failed = None
    reason = failed_tag = ""
    while True:
        try:
            if proc and proc.poll() is not None:
                proc = None
                rev, error = "", "crash"
            if (
                not local_sync
                and not paused.exists()
                and not proc
                and live.exists()
                and not rev
            ):
                try:
                    proc = start(live)
                    rev = revision(json.loads(live.read_bytes()))
                except (RuntimeError, ValueError, KeyError, TypeError):
                    error = "start"
            state = (
                "paused"
                if paused.exists()
                else "running" if proc else "failed" if error else "starting"
            )
            report = dict(
                core_state=state,
                version=version,
                direct_resolver="1",
                wildcard_listen="1",
            )
            report["probe"] = "1"
            if state == "running" and not error:
                sampler.report(report, rev, live)
            if error == "apply" and reason:
                report["reason"] = reason
                if failed_tag:
                    report["failed_tag"] = failed_tag
            if failed:
                report["failed_generation"] = failed[1]
                report["failed_rev"] = failed[0]
            if generation is not None:
                report["applied_generation"] = generation
            result = fetch(rev, error, **report)
            if result is None:
                stop(proc)
                return
            hold = result.get("paused", False)
            requested = result.get("generation", 0)
            request_id = (result["rev"], requested, hold)
            if failed == request_id and (proc or paused.exists()):
                # Do not repeatedly stop a healthy rolled-back process. A new
                # revision or explicit restart (generation change) retries it.
                time.sleep(3 if local_sync else 10)
                continue
            failed = None
            if hold and not paused.exists():
                paused.touch()
                stop(proc)
                proc = None
                error = ""
                continue
            restart = (generation is not None and requested != generation) or (
                not hold and (not proc or paused.exists())
            )
            if rev != result["rev"] or restart:
                failed = request_id
                error = "apply"
                reason = failed_tag = ""
                tmp.write_text(json.dumps(result["config"]))
                subprocess.run(
                    ["sing-box", "check", "-c", str(tmp)],
                    check=True,
                    timeout=15,
                    capture_output=True,
                    text=True,
                    encoding="utf-8",
                    errors="replace",
                )
                previous = bool(proc)
                stop(proc)
                proc = None
                try:
                    if not hold:
                        proc = start(tmp)
                    tmp.replace(live)
                except Exception:
                    stop(proc)
                    proc = None
                    if previous and live.exists():
                        rev = ""
                        proc = start(live)
                        rev = revision(json.loads(live.read_bytes()))
                    raise
                if not hold:
                    paused.unlink(missing_ok=True)
                failed = None
                rev = result["rev"]
                generation = requested
                error = ""
                print(
                    (
                        "sing-box: 配置已保存，保持暂停"
                        if hold
                        else "sing-box: 已启动并应用配置"
                    ),
                    flush=True,
                )
                continue
            generation = requested
            if not local_sync and not ready.exists():
                ready.touch()
                print("Agent: 面板已确认心跳，配置已应用", flush=True)
            error = ""
        except Exception as exc:
            if error == "apply" and not reason:
                if isinstance(exc, CoreFailure):
                    reason = str(exc)
                    failed_tag = affected_tag(exc.output, result["config"])
                elif isinstance(exc, subprocess.CalledProcessError):
                    output = (exc.stderr or "") + (exc.stdout or "")
                    reason = failure_reason(output, "check")
                    failed_tag = affected_tag(output, result["config"])
                    print(exc.stderr or exc.stdout, file=sys.stderr, flush=True)
                elif isinstance(exc, subprocess.TimeoutExpired):
                    reason = "timeout"
                elif isinstance(exc, OSError):
                    reason = "io"
                elif failed and not reason:
                    reason = "apply"
            if not local_sync:
                ready.unlink(missing_ok=True)
                if getattr(exc, "code", None) == 403:
                    print(
                        "面板拒绝同步：检查服务器绑定、令牌或反代访问限制", flush=True
                    )
                elif isinstance(exc, json.JSONDecodeError):
                    print("同步未返回 JSON，请检查 /sync 是否被反代到面板", flush=True)
            print("Sync:", type(exc).__name__, str(exc), flush=True)
        if local_delay and not error:
            for tick in range(local_delay()):
                if wake is not None:
                    if wake.wait(1):
                        wake.clear()
                        break
                else:
                    time.sleep(1)
                if tick + 1 >= local_delay() or (proc and proc.poll() is not None):
                    break
        else:
            time.sleep(3 if local_sync else 10)


if __name__ == "__main__":
    main()
