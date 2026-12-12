import hardware
import re
from ipaddress import ip_address
import agent
from urllib.parse import urlsplit
from urllib.request import Request, urlopen
import json, os, secrets, sys, threading, time, hashlib
from pathlib import Path
from flask import Flask, request, session, render_template, abort, redirect
from werkzeug.security import generate_password_hash, check_password_hash
from core import (
    build,
    external,
    config,
    share_url,
    split_link,
    edit_credentials,
    source_for,
)

app = Flask(__name__)
app.config.update(
    MAX_CONTENT_LENGTH=16384,
    SESSION_COOKIE_SAMESITE="Strict",
    PERMANENT_SESSION_LIFETIME=28800,
)
root = Path("data")
root.mkdir(exist_ok=True)
store = root / "nodes.json"
lock = threading.Lock()
status = {}
addresses = {}
cores = {}
tickets = {}


def endpoint(value):
    value = value.strip().rstrip("/")
    if (
        not re.fullmatch(r"https://[a-zA-Z0-9.-]+(?::[0-9]{1,5})?", value)
        or urlsplit(value).port == 0
    ):
        raise ValueError("请输入 Agent 可访问的 HTTPS 域名，可带端口，不含路径")
    return value


def enrollment_command(url, code):
    # The panel supplies only a ticket; the operator obtains the installer from the repository.
    return (
        "(set -e; umask 077; f=$(mktemp); trap 'rm -f -- \"$f\"' EXIT; "
        'curl -fsS https://raw.githubusercontent.com/ElanVoxx/SingboxGather/main/install.sh -o "$f"; '
        'set -- bash; if [ "$(id -u)" != 0 ]; then set -- sudo bash; fi; '
        f'"$@" "$f" --enroll {endpoint(url)} code={code})'
    )


@app.post("/install")
def install():
    code = digest(request.form.get("code", ""))
    with lock:
        nodes = read()
        for id, (hashed, expiry) in list(tickets.items()):
            if expiry <= time.time() or id not in nodes:
                tickets.pop(id)
            elif secrets.compare_digest(code, hashed):
                token = secrets.token_urlsafe(32)
                nodes[id]["hash"] = digest(token)
                save(store, nodes)
                tickets.pop(id)
                status.pop(id, None)
                return token, 200, {"Content-Type": "text/plain; charset=utf-8"}
    abort(403)


def save(path, data):
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(data), encoding="utf8")
    tmp.replace(path)


def read():
    return json.loads(store.read_text()) if store.exists() else {}


def digest(key):
    return hashlib.sha256(key.encode()).hexdigest()


@app.after_request
def headers(r):
    r.headers["Cache-Control"] = "no-store"
    r.headers["X-Frame-Options"] = "DENY"
    r.headers["Referrer-Policy"] = "no-referrer"
    return r


def record_addresses(id, report):
    valid = {}
    for key, version in [("ipv4", 4), ("ipv6", 6)]:
        try:
            addr = ip_address(report.get(key, ""))
        except ValueError:
            continue
        if addr.version == version and not (
            addr.is_loopback
            or addr.is_unspecified
            or addr.is_multicast
            or addr.is_link_local
            or getattr(addr, "ipv4_mapped", None)
            or "%" in str(addr)
        ):
            valid[key] = str(addr)
    addresses[id] = valid


def heartbeat(nodes, id, rev, error, report=None):
    report = report or {}
    state = report.get("core_state")
    if state in ("paused", "running", "failed", "starting"):
        cores[id] = dict(state=state, version=report.get("version", "")[:48])
    else:
        cores.pop(id, None)
    cfg = config(nodes, id)
    desired = digest(json.dumps(cfg, sort_keys=True))
    state = "已同步" if rev == desired else "等待应用"
    if error:
        state = (
            "应用失败，查看面板日志" if id == "local" else "应用失败，查看 Agent 日志"
        )
    status[id] = (time.time(), state, desired)
    return dict(
        config=cfg,
        rev=desired,
        paused=nodes[id].get("paused", False),
        generation=nodes[id].get("generation", 0),
    )


@app.post("/sync")
def sync():
    key = digest(request.headers.get("Authorization", ""))
    with lock:
        nodes = read()
        for id, n in nodes.items():
            if id != "local" and secrets.compare_digest(key, n.get("hash", "")):
                record_addresses(id, request.form)
                return heartbeat(
                    nodes,
                    id,
                    request.form.get("rev"),
                    request.form.get("error"),
                    request.form,
                )
    abort(403)


def local_sync(rev, error, **report):
    with lock:
        nodes = read()
        if "local" in nodes:
            record_addresses("local", agent.addresses())
            return heartbeat(nodes, "local", rev, error, report)


def supervise_local():
    while True:
        try:
            with lock:
                enabled = "local" in read()
            if enabled:
                agent.main(local_sync)
                for name in ("live.json", "new.json", "paused"):
                    (root / "local" / name).unlink(missing_ok=True)
        except Exception:
            app.logger.exception("本机 Agent 异常")
        time.sleep(2)


def change(nodes, f):
    op = f["op"]
    id = secrets.token_hex(8)
    if op == "dual":
        n = nodes[f["id"]]
        if n["role"] != "exit" or not n.get("agent"):
            raise ValueError("仅自建落地可标记")
        n["dual"] = not n.get("dual", False)
        return
    if op == "control":
        id = f["id"]
        n = nodes[id]
        cmd = f["cmd"]
        if (
            n["role"] != "agent"
            or cmd not in ("pause", "resume", "restart")
            or id not in cores
        ):
            raise ValueError("请先更新 Agent 并等待心跳")
        n["paused"] = cmd == "pause"
        if cmd == "restart":
            n["generation"] = n.get("generation", 0) + 1
        return
    if op == "rename":
        id = f["id"]
        name = f["name"].strip()
        if (
            nodes[id]["role"] != "agent"
            or not 0 < len(name) <= 60
            or (id != "local" and name == "面板本机")
            or any(i != id and n["name"] == name for i, n in nodes.items())
        ):
            raise ValueError("服务器名称为空、过长或重复")
        nodes[id]["name"] = name
        return
    if op == "route":
        entry = nodes[f["id"]]
        target = f["target"]
        if entry["role"] != "relay" or (
            target
            and (
                nodes[target]["role"] != "exit"
                or nodes[target].get("agent") == entry["agent"]
            )
        ):
            raise ValueError("请选择其他服务器上的落地节点")
        source = f.get("source", "").strip()
        if target and nodes[target].get("agent"):
            dest = nodes[target]
            if not source:
                version = ip_address(dest["inbound"]["listen"]).version
                source = addresses.get(entry["agent"], {}).get("ipv" + str(version), "")
            if not source_for(dict(entry, source=source), dest):
                raise ValueError("请填写与落地同地址族的入口服务器实际出口 IP")
        else:
            source = ""
        entry["source"] = source
        entry["target"] = target
        return
    if op == "local":
        if "local" in nodes:
            raise ValueError("本机已启用")
        nodes["local"] = dict(name="面板本机", role="agent", local=True)
        return
    if op == "delete":
        id = f["id"]
        if any(n.get("agent") == id or n.get("target") == id for n in nodes.values()):
            raise ValueError("请先删除引用它的线路")
        tickets.pop(id, None)
        status.pop(id, None)
        addresses.pop(id, None)
        cores.pop(id, None)
        del nodes[id]
        return
    if op in ("agent", "reissue"):
        address = endpoint(f["panel"])
        if op == "reissue":
            id = f["id"]
            if id == "local" or nodes[id]["role"] != "agent":
                raise ValueError("请选择服务器")
            nodes[id]["panel"] = address
            return id
    if op in ("line", "edit") and f.get("role") == "dual":
        f = dict(f, role="exit", dual="on")
    editing = op in ("edit", "edit_url")
    previous = None
    if editing:
        id = f["id"]
        previous = nodes[id]
        if previous["role"] == "agent" or bool(previous.get("agent")) != (op == "edit"):
            raise ValueError("节点类型不匹配")
    note = f.get("note", (previous or {}).get("note", "")).strip()
    if len(note) > 200:
        raise ValueError("备注最多 200 个字符")
    name = f.get("name", "").strip()
    if op in ("url", "edit_url"):
        if previous and not f.get("url", "").strip():
            out = previous["outbound"]
            name = name or previous["name"]
        else:
            out = external(f["url"])
        name = (
            name or split_link(f["url"])[1] or f"{out['server']}:{out['server_port']}"
        )
    if (
        name == "面板本机"
        or not 0 < len(name) <= 60
        or any(k != id and n["name"] == name for k, n in nodes.items())
    ):
        raise ValueError("名称为空、过长或重复")
    if op == "agent":
        nodes[id] = dict(name=name, role="agent", panel=address)
        return id
    if op in ("url", "edit_url"):
        nodes[id] = dict(
            previous or {}, name=name, note=note, role="exit", outbound=out
        )
        return
    agent, target = f["agent"], f.get("target", "")
    if previous:
        if agent != previous["agent"] or f["role"] != previous["role"]:
            raise ValueError("编辑时不能更换服务器或角色")
        target = previous["target"]
    if op not in ("line", "edit") or nodes[agent]["role"] != "agent":
        raise ValueError("请选择 Agent")
    if target and (
        f["role"] != "relay"
        or nodes[target]["role"] != "exit"
        or nodes[target].get("agent") == agent
    ):
        raise ValueError("只能选择其他服务器的落地")
    i, o = build(f, previous)
    if previous:
        edit_credentials(i, o, f)
        if f["role"] == "exit" and any(
            n.get("target") == id and not source_for(n, dict(inbound=i))
            for n in nodes.values()
        ):
            raise ValueError("请先解除此落地的出口绑定再切换地址族")
    if any(
        n is not previous
        and n.get("agent") == agent
        and n["inbound"]["listen_port"] == i["listen_port"]
        and n["inbound"]["listen"] == i["listen"]
        for n in nodes.values()
    ):
        raise ValueError("监听地址和端口重复")
    nodes[id] = dict(
        previous or {},
        note=note,
        name=name,
        role=f["role"],
        agent=agent,
        target=target,
        inbound=i,
        outbound=o,
        dual=f["role"] == "exit" and f.get("dual") == "on",
    )


def server_states(nodes):
    states = {}
    for id, n in nodes.items():
        if n["role"] == "agent":
            t, s, r = status.get(id, (0, "", ""))
            states[id] = (
                "离线"
                if time.time() - t > 45
                else (
                    s
                    if digest(json.dumps(config(nodes, id), sort_keys=True)) == r
                    else "待下发"
                )
            )
    seen = {id: int(time.time() - status[id][0]) for id in states if id in status}
    return states, seen


def display_order(nodes):
    # Presentation order only. Config generation must retain insertion order.
    return sorted(reversed(nodes), key=lambda i: nodes[i].get("rank", float("inf")))


@app.post("/api/order")
def reorder():
    if not session.get("admin") or request.form.get("csrf") != session.get("csrf"):
        abort(403)
    ids = request.form.getlist("id")
    group = request.form.get("group")
    if group not in ("servers", "nodes") or len(ids) != len(set(ids)) or not ids:
        abort(400)
    with lock:
        nodes = read()
        order = [
            i
            for i in display_order(nodes)
            if (nodes[i]["role"] == "agent") == (group == "servers")
        ]
        chosen = set(ids)
        if not chosen.issubset(order):
            abort(409)
        replacement = iter(ids)
        for rank, i in enumerate(order):
            item = next(replacement) if i in chosen else i
            nodes[item]["rank"] = rank
        save(store, nodes)
    return "", 204


@app.post("/api/check-core")
def check_core():
    if (
        not session.get("admin")
        or not session.get("csrf")
        or request.form.get("csrf") != session.get("csrf")
    ):
        abort(403)
    req = Request(
        "https://api.github.com/repos/SagerNet/sing-box/releases/latest",
        headers={"User-Agent": "SingboxGather"},
    )
    try:
        with urlopen(req, timeout=8) as response:
            release = json.load(response)
        tag = release["tag_name"]
        if (
            not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+", tag)
            or release.get("prerelease")
            or release.get("draft")
        ):
            raise ValueError()
        return dict(version=tag[1:])
    except (OSError, KeyError, TypeError, ValueError):
        return dict(error="无法获取官方稳定版，请检查面板服务器网络或稍后再试"), 502


@app.get("/api/hardware")
def hardware_stats():
    if not session.get("admin"):
        abort(403)
    return hardware.snapshot()


@app.get("/api/status")
def api_status():
    if not session.get("admin"):
        abort(403)
    with lock:
        states, seen = server_states(read())
        return dict(states=states, seen=seen, addresses=addresses, cores=cores)


@app.route("/", methods=["GET", "POST"])
def index():
    f = request.form
    csrf = session.setdefault("csrf", secrets.token_hex(24))
    if request.method == "POST" and f.get("csrf") != csrf:
        abort(403)
    if not session.get("admin"):
        if request.method == "POST" and check_password_hash(
            app.config["HASH"], f.get("password", "")
        ):
            session.clear()
            session.permanent = True
            session["admin"] = True
            return redirect("/")
        return render_template("index.html", error="密码错误" if f else "")
    if f.get("op") == "logout":
        session.clear()
        return redirect("/")
    with lock:
        nodes = read()
        page = request.args.get("page", "overview")
        if page not in ("overview", "servers", "nodes"):
            abort(404)
        command = error = None
        if request.method == "POST":
            try:
                key = change(nodes, f)
                save(store, nodes)
                if not key:
                    return redirect("/?page=" + page)
                code = secrets.token_urlsafe(32)
                tickets[key] = (digest(code), time.time() + 600)
                url = nodes[key]["panel"]
                command = enrollment_command(url, code)
            except (ValueError, KeyError, UnicodeError) as e:
                error = (
                    str(e)
                    if type(e) == ValueError and str(e).isascii() is False
                    else "参数错误，请检查链接、地址和选项"
                )
        states, seen = server_states(nodes)
        return render_template(
            "index.html",
            nodes={i: nodes[i] for i in display_order(nodes)},
            states={i: states[i] for i in display_order(nodes) if i in states},
            share_url=share_url,
            metrics=hardware.snapshot() if page == "overview" else None,
            bound={n.get("target") for n in nodes.values() if n.get("target")},
            cores=cores,
            addresses=addresses,
            command=command,
            error=error,
            page=page,
            default_url=next(
                (n["panel"] for n in reversed(nodes.values()) if "panel" in n), ""
            ),
            seen=seen,
        )


if __name__ == "__main__":
    os.umask(0o077)
    auth = root / "auth.json"
    if "password" in sys.argv:
        pwd = input()
        if len(pwd) < 12:
            sys.exit("密码至少 12 位")
        save(
            auth,
            dict(HASH=generate_password_hash(pwd), SECRET_KEY=secrets.token_hex(32)),
        )
    else:
        from waitress import serve

        app.config.update(json.loads(auth.read_text()))
        threading.Thread(target=supervise_local, daemon=True).start()
        serve(app, host="127.0.0.1", port=int(os.getenv("PORT", "8090")))
