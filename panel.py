import json, os, secrets, sys, threading, time, hashlib
from pathlib import Path
from flask import Flask, request, session, render_template, abort, redirect
from werkzeug.security import generate_password_hash, check_password_hash
from core import build, external, config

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


@app.post("/sync")
def sync():
    key = digest(request.headers.get("Authorization", ""))
    with lock:
        nodes = read()
        for id, n in nodes.items():
            if secrets.compare_digest(key, n.get("hash", "")):
                cfg = config(nodes, id)
                rev = digest(json.dumps(cfg, sort_keys=True))
                state = "已同步" if request.form.get("rev") == rev else "等待应用"
                if request.form.get("error"):
                    state = "应用失败，查看 Agent 日志"
                status[id] = (time.time(), state, rev)
                return dict(config=cfg, rev=rev)
    abort(403)


def change(nodes, f):
    op = f["op"]
    id = secrets.token_hex(8)
    if op == "delete":
        id = f["id"]
        if any(n.get("agent") == id or n.get("target") == id for n in nodes.values()):
            raise ValueError("请先删除引用它的线路")
        del nodes[id]
        return
    name = f["name"].strip()
    if not 0 < len(name) <= 60 or any(n["name"] == name for n in nodes.values()):
        raise ValueError("名称为空、过长或重复")
    if op == "agent":
        key = secrets.token_urlsafe(32)
        nodes[id] = dict(name=name, role="agent", hash=digest(key))
        return key
    if op == "url":
        nodes[id] = dict(name=name, role="exit", outbound=external(f["url"]))
        return
    agent, target = f["agent"], f.get("target", "")
    if op != "line" or nodes[agent]["role"] != "agent":
        raise ValueError("请选择 Agent")
    if target and (
        f["role"] != "relay"
        or nodes[target]["role"] != "exit"
        or nodes[target].get("agent") == agent
    ):
        raise ValueError("只能选择其他服务器的落地")
    i, o = build(f)
    if any(
        n.get("agent") == agent
        and n["inbound"]["listen_port"] == i["listen_port"]
        and n["inbound"]["listen"] == i["listen"]
        for n in nodes.values()
    ):
        raise ValueError("监听地址和端口重复")
    nodes[id] = dict(
        name=name, role=f["role"], agent=agent, target=target, inbound=i, outbound=o
    )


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
        key = error = None
        if request.method == "POST":
            try:
                key = change(nodes, f)
                save(store, nodes)
                if not key:
                    return redirect("/")
            except (ValueError, KeyError, UnicodeError) as e:
                error = (
                    str(e)
                    if type(e) == ValueError and str(e).isascii() is False
                    else "参数错误，请检查链接、地址和选项"
                )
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
        return render_template(
            "index.html", nodes=nodes, states=states, key=key, error=error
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
        serve(app, host="127.0.0.1", port=int(os.getenv("PORT", "8090")))
