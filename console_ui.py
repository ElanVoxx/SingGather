"""Panel-only preferences and compiled, explicitly published rule sets."""

import base64
import hashlib
import json
import os
import re
import subprocess
import tempfile
import threading
import time
from collections import deque
from pathlib import Path
from ipaddress import ip_network

from flask import Response, abort, redirect, request, session

DEFAULTS = dict(hours=8, attempts=5, idle=30, sharing=True, secure=False)
NAME = re.compile(r"[a-z0-9][a-z0-9_-]{0,47}")
LABEL = re.compile(r"[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?")


def parse_items(text):
    result = {}
    for raw in re.split(r"[\s,，]+", text.strip()):
        if not raw:
            continue
        if ":" in raw or "/" in raw or re.fullmatch(r"[0-9.]+", raw):
            try:
                _, slash, prefix = raw.partition("/")
                if "%" in raw or (slash and not re.fullmatch(r"[0-9]{1,3}", prefix)):
                    raise ValueError
                network = ip_network(raw, strict=True)
            except ValueError:
                raise ValueError(
                    "IP 或 CIDR 格式错误，请检查网络起始地址和前缀：" + raw[:80]
                ) from None
            key = (
                str(network.network_address)
                if network.prefixlen == network.max_prefixlen
                else str(network)
            )
            result[key] = None
            continue
        try:
            host = raw.removesuffix(".").encode("idna").decode().lower()
        except UnicodeError:
            raise ValueError("域名编码无效") from None
        if (
            len(host) > 253
            or "." not in host
            or host.split(".")[-1].isnumeric()
            or not all(LABEL.fullmatch(part) for part in host.split("."))
        ):
            raise ValueError("请填写域名，不含协议、端口、通配符或路径：" + raw[:80])
        result[host] = None
    if not 1 <= len(result) <= 500:
        raise ValueError("每组需填写 1–500 条规则")
    return list(result)


def rule_source(items):
    suffixes, networks = [], []
    for item in items:
        try:
            network = ip_network(item)
        except ValueError:
            suffixes.append(item)
        else:
            networks.append(str(network))
    rules = []
    if suffixes:
        rules.append({"domain_suffix": suffixes})
    if networks:
        rules.append({"ip_cidr": networks})
    return {"version": 1, "rules": rules}


def compile_srs(items):
    # Keep compilation intermediates off the persistent data mount.
    ram = (
        "/dev/shm"
        if os.path.isdir("/dev/shm") and os.access("/dev/shm", os.W_OK)
        else None
    )
    with tempfile.TemporaryDirectory(dir=ram, prefix="sg-srs-") as d:
        src = Path(d) / "source.json"
        out = Path(d) / "rules.srs"
        src.write_text(json.dumps(rule_source(items)))
        try:
            subprocess.run(
                ["sing-box", "rule-set", "compile", "--output", str(out), str(src)],
                timeout=10,
                check=True,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            data = out.read_bytes()
            if not data.startswith(b"SRS"):
                raise ValueError("核心未生成有效 SRS")
            return data
        except (OSError, subprocess.SubprocessError):
            raise ValueError("sing-box 编译失败，原规则未更改") from None


class Console:
    def __init__(self, root):
        self.path = root / "preferences.json"
        self.folder = root / "rulesets"
        # Interrupted atomic replacements may leave staging files, never versions.
        if self.folder.is_dir() and not self.folder.is_symlink():
            for tmp in self.folder.glob("*.tmp"):
                if NAME.fullmatch(tmp.stem) and tmp.is_file() and not tmp.is_symlink():
                    tmp.unlink(missing_ok=True)
        self.options = DEFAULTS.copy()
        if self.path.exists():
            self.options.update(json.loads(self.path.read_text()))
        self.mutex = threading.Lock()
        self.login_lock = threading.Lock()
        self.attempts = deque(maxlen=20)
        self.active_until = 0

    def allow_login(self):
        with self.login_lock:
            now = time.monotonic()
            while self.attempts and now - self.attempts[0] >= 60:
                self.attempts.popleft()
            if len(self.attempts) >= self.options["attempts"]:
                return False
            self.attempts.append(now)
            return True

    def delay(self):
        return 5 if time.monotonic() < self.active_until else self.options["idle"]

    def listing(self):
        result = []
        for path in sorted(self.folder.glob("*.json")):
            if NAME.fullmatch(path.stem) and not path.is_symlink():
                try:
                    row = json.loads(path.read_text())
                except FileNotFoundError:
                    continue
                row.pop("binary")
                result.append(row)
        return result

    def install(self, app, save):
        app.config.update(
            SESSION_REFRESH_EACH_REQUEST=False,
            SESSION_COOKIE_SECURE=self.options["secure"],
            PERMANENT_SESSION_LIFETIME=self.options["hours"] * 3600,
        )

        @app.before_request
        def activity():
            if request.endpoint in (
                "download_srs",
                "static",
                "sync",
                "install",
                "health",
            ):
                return
            if session.get("admin"):
                if (
                    time.time() - session.get("issued", time.time())
                    >= self.options["hours"] * 3600
                ):
                    session.clear()
                    if request.endpoint == "index":
                        return redirect("/")
                    abort(403)
                if request.endpoint == "index" or request.method == "POST":
                    self.active_until = time.monotonic() + 120

        def admin():
            if (
                not session.get("admin")
                or not session.get("csrf")
                or request.form.get("csrf") != session["csrf"]
            ):
                abort(403)

        @app.post("/api/preferences")
        def preferences():
            admin()
            f = request.form
            opts = {}
            for key, choices in {
                "hours": (1, 4, 8, 24),
                "attempts": (5, 10, 20),
                "idle": (5, 15, 30, 45),
            }.items():
                if f.get(key) not in map(str, choices):
                    abort(400)
                opts[key] = int(f[key])
            opts.update(
                secure=f.get("secure") == "on", sharing=f.get("sharing") == "on"
            )
            with self.mutex:
                save(self.path, opts)
                self.options = opts
                app.config.update(
                    SESSION_COOKIE_SECURE=opts["secure"],
                    PERMANENT_SESSION_LIFETIME=opts["hours"] * 3600,
                )
                session.modified = True
            return redirect("/?page=settings&saved=1")

        @app.post("/api/rulesets")
        def rulesets():
            admin()
            f = request.form
            name = f.get("slug", "").strip().lower()
            if not NAME.fullmatch(name):
                return (
                    dict(
                        error="名称限 1–48 位小写字母、数字、短横线和下划线，首位为字母或数字"
                    ),
                    400,
                )
            path = self.folder / (name + ".json")
            with self.mutex:
                if path.is_symlink():
                    abort(400)
                current = json.loads(path.read_text()) if path.exists() else None
                if f.get("revision", "") != (current["revision"] if current else ""):
                    return dict(error="名称已存在或规则已被修改，请刷新后重试"), 409
                if f.get("delete") == "1":
                    if not current:
                        abort(404)
                    path.with_suffix(".tmp").unlink(missing_ok=True)
                    path.unlink()
                    return dict(saved=True)
                if not current and len(list(self.folder.glob("*.json"))) >= 100:
                    return dict(error="最多 100 个规则集"), 400
                try:
                    items = parse_items(f.get("domains", ""))
                    data = compile_srs(items)
                except ValueError as exc:
                    return dict(error=str(exc)), 400
                self.folder.mkdir(mode=0o700, exist_ok=True)
                save(
                    path,
                    dict(
                        name=name,
                        domains=items,
                        public=f.get("public") == "on",
                        revision=hashlib.sha256(
                            data + str(time.time_ns()).encode()
                        ).hexdigest(),
                        binary=base64.b64encode(data).decode(),
                    ),
                )
            return dict(saved=True)

        @app.get("/share/<name>.srs")
        def download_srs(name):
            if not self.options["sharing"] or not NAME.fullmatch(name):
                abort(404)
            path = self.folder / (name + ".json")
            if path.is_symlink():
                abort(404)
            try:
                row = json.loads(path.read_text())
            except FileNotFoundError:
                abort(404)
            if not row["public"]:
                abort(404)
            response = Response(
                base64.b64decode(row["binary"]), mimetype="application/octet-stream"
            )
            response.headers["Content-Disposition"] = (
                f'attachment; filename="{name}.srs"'
            )
            response.headers["X-Robots-Tag"] = "noindex, nofollow"
            response.set_etag(row["revision"])
            return response.make_conditional(request)
