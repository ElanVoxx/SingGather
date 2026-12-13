import hashlib
import json
import os
import re
import secrets
import socket
import sys
import threading
import time
from collections import Counter, deque
from functools import lru_cache
from http.client import HTTPConnection
from ipaddress import ip_address
from pathlib import Path
from urllib.parse import urlsplit
from urllib.request import Request, urlopen

from flask import Flask, abort, redirect, render_template, request, session
from werkzeug.security import check_password_hash, generate_password_hash

import agent
import hardware
from console_ui import Console
from contract import DEFAULT_STRATEGY, STRATEGIES, revision
from core import (
    build,
    config,
    edit_credentials,
    external,
    share_url,
    route_key,
    source_for,
    split_link,
)

app = Flask(__name__)
app.config.update(
    APP_VERSION="1.0.0",
    MAX_CONTENT_LENGTH=16384,
    SESSION_COOKIE_SAMESITE="Strict",
    PERMANENT_SESSION_LIFETIME=28800,
)
root = Path("data")
root.mkdir(exist_ok=True)
store = root / "nodes.json"
lock = threading.Lock()
local_changed = threading.Event()
status = {}
addresses = {}
cores = {}
latencies = {}
tickets = {}


events = deque(maxlen=300)
confirmed = {}
last_reports = {}
retries = {}
REASONS = {
    "port_busy": "监听端口已被占用，请核对节点端口及 Caddy 等服务。",
    "bad_ip": "监听地址不属于本机，请检查网卡实际 IP。",
    "permission": "权限不足，请检查监听端口及数据目录权限。",
    "unknown_field": "核心不支持配置字段，请检查 sing-box 版本。",
    "invalid_key": "密钥不符合协议要求。",
    "dns": "域名解析失败。",
    "refused": "目标拒绝连接。",
    "network": "网络不可达。",
    "check": "sing-box check 未通过，请查看容器日志。",
    "timeout": "配置检查超过 15 秒。",
    "io": "读写配置或启动核心失败。",
    "crash": "sing-box 进程意外退出。",
    "start": "sing-box 启动失败。",
    "apply": "配置未能应用，请查看容器日志。",
}


def log_event(id, name, message, level="info"):
    events.appendleft(
        dict(at=int(time.time()), server=id, name=name, message=message, level=level)
    )


def clear_runtime(id):
    for table in (
        status,
        cores,
        addresses,
        confirmed,
        last_reports,
        retries,
        latencies,
        intervals,
    ):
        table.pop(id, None)


def masked(value):
    if isinstance(value, dict):
        return {
            k: (
                "***"
                if k in {"password", "private_key", "uuid", "short_id", "username"}
                else masked(v)
            )
            for k, v in value.items()
        }
    if isinstance(value, list):
        return [masked(v) for v in value]
    return value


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
        'curl -fsSL https://github.com/ElanVoxx/SingboxGather/releases/download/v1.0.0/install.sh -o "$f"; '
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
                clear_runtime(id)
                log_event(id, nodes[id]["name"], "Agent 已兑换接入凭证，等待首次心跳")
                return token, 200, {"Content-Type": "text/plain; charset=utf-8"}
    abort(403)


def store_request(method, data=None):
    # The private Go control process owns the PostgreSQL connection.
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as sock:
        sock.settimeout(8)
        sock.connect(os.environ["SG_STORE_SOCKET"])
        conn = HTTPConnection("store")
        conn.sock = sock
        try:
            conn.request(method, "/", body=data)
            response = conn.getresponse()
            if response.status not in (200, 204):
                raise RuntimeError("PostgreSQL storage unavailable")
            return response.read()
        finally:
            conn.close()


def save(path, data):
    if path == store and os.environ.get("SG_STORE_SOCKET"):
        store_request("PUT", json.dumps(data).encode())
        _snapshot.cache_clear()
        local_changed.set()
        return
    tmp = path.with_suffix(".tmp")
    try:
        tmp.write_text(json.dumps(data), encoding="utf8")
        tmp.replace(path)
    finally:
        tmp.unlink(missing_ok=True)
    if path == store:
        _snapshot.cache_clear()


console = Console(root)
console.install(app, save)
intervals = {}


def offline_after(id):
    return max(45, intervals.get(id, 10) * 2 + 10)


def read():
    if os.environ.get("SG_STORE_SOCKET"):
        return json.loads(store_request("GET"))
    return json.loads(store.read_text()) if store.exists() else {}


class Snapshot(dict):
    """Read-only under lock. Writers always load a separate copy with read()."""

    def __init__(self, nodes):
        super().__init__(nodes)
        self.compiled = {}
        self.tokens = {
            n["hash"]: i
            for i, n in nodes.items()
            if n["role"] == "agent" and i != "local" and n.get("hash")
        }


@lru_cache(maxsize=1)
def _snapshot(path, stamp):
    return Snapshot(read())


def snapshot():
    if os.environ.get("SG_STORE_SOCKET"):
        return _snapshot(store, "postgres")
    try:
        st = store.stat()
        stamp = (st.st_ino, st.st_mtime_ns, st.st_size)
    except FileNotFoundError:
        stamp = None
    return _snapshot(store, stamp)


def desired_config(nodes, id, legacy=False, wildcard=True):
    cache = getattr(nodes, "compiled", None)
    cache_key = (id, legacy, wildcard)
    if cache is not None and cache_key in cache:
        return cache[cache_key]
    cfg = config(nodes, id, wildcard=wildcard)
    if legacy:
        # The older Agent contract rejects unknown direct outbound fields.
        cfg["outbounds"][0].pop("domain_resolver", None)
    result = (cfg, revision(cfg))
    if cache is not None:
        cache[cache_key] = result
    return result


def digest(key):
    return hashlib.sha256(key.encode()).hexdigest()


@app.after_request
def headers(r):
    if request.endpoint != "static":
        r.headers["Cache-Control"] = "no-store"
    r.headers["X-Frame-Options"] = "DENY"
    r.headers["Content-Security-Policy"] = (
        "base-uri 'none'; frame-ancestors 'none'; object-src 'none'; form-action 'self'"
    )
    r.headers["Permissions-Policy"] = "camera=(), microphone=(), geolocation=()"
    r.headers["X-Content-Type-Options"] = "nosniff"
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


def record_latency(id, cfg, report):
    if not report.get("probe_target") and not latencies.get(id):
        return
    # Accept only measurements of this agent's active, configured exits.
    endpoints = {
        o["tag"][5:]: (o["server"], o["server_port"])
        for o in cfg["outbounds"]
        if o["tag"].startswith("exit-")
    }
    history = latencies.setdefault(id, {})
    for target in list(history):
        if history[target][0] != endpoints.get(target):
            del history[target]
    target = report.get("probe_target")
    if target not in endpoints:
        return
    try:
        ms = int(report.get("probe_ms", ""))
    except (ValueError, TypeError):
        return
    if not -1 <= ms <= 10000:
        return
    now = int(time.time())
    points = history.setdefault(target, (endpoints[target], deque(maxlen=24)))[1]
    if not points or now - points[-1][0] >= 240:
        points.append((now, ms))


def heartbeat(nodes, id, rev, error, report=None):
    report = report or {}
    state = report.get("core_state")
    if state in ("paused", "running", "failed", "starting"):
        cores[id] = dict(
            state=state,
            agent_version=report.get("agent_version", "")[:24],
            probe=report.get("probe") == "1",
            version=report.get("version", "")[:48],
            runtime=(
                "内置"
                if id == "local"
                else "Go · WSS" if report.get("runtime") == "go" else "旧版 · HTTP"
            ),
        )
    else:
        cores.pop(id, None)
    legacy = id != "local" and report.get("direct_resolver") != "1"
    wildcard = id == "local" or report.get("wildcard_listen") == "1"
    if id in cores:
        cores[id]["legacy_resolver"] = legacy
        cores[id]["legacy_listen"] = not wildcard
    cfg, desired = desired_config(nodes, id, legacy, wildcard)
    applied = report.get("applied_generation")
    generation = nodes[id].get("generation", 0)
    paused = nodes[id].get("paused", False)
    matches = rev == desired and (applied is None or str(applied) == str(generation))
    if state in ("running", "paused") and (state == "paused") != paused:
        matches = False
    if state in ("starting", "failed"):
        matches = False
    if matches and state == "running" and not error:
        record_latency(id, cfg, report)
    stale_error = (
        error
        and report.get("failed_rev")
        and (
            report["failed_rev"] != desired
            or str(report.get("failed_generation")) != str(generation)
        )
    )
    if (
        id in retries
        and error
        and not report.get("failed_rev")
        and retries[id] == generation
    ):
        # Legacy Agents acknowledge on the next poll; ignore only the initial stale report.
        stale_error = True
        retries.pop(id, None)
    if id in retries and applied is None and report.get("core_state") and not error:
        matches = False
    if not error and applied is None and id in retries:
        retries.pop(id, None)
    if (
        rev
        and rev == desired
        and state in ("running", "paused", None)
        and (not error or state == "running")
    ):
        if confirmed.get(id, {}).get("rev") != rev:
            confirmed[id] = dict(rev=rev, config=masked(cfg))
    if error and not stale_error:
        state = "应用失败"
        reason = REASONS.get(report.get("reason") or error, REASONS["apply"])
        node = nodes.get(report.get("failed_tag"))
        if node and node.get("agent") == id:
            inbound = next(
                (i for i in cfg["inbounds"] if i["tag"] == report.get("failed_tag")),
                node["inbound"],
            )
            reason = f"{node['name']}（{inbound['listen']} 端口 {inbound['listen_port']}）· {reason}"
        if rev and rev != desired and report.get("core_state") == "running":
            reason += " 仍在运行之前的配置。"
        retries.pop(id, None)
    elif matches and not stale_error:
        state = "已同步"
        reason = "配置已保存，核心保持暂停。" if paused else "Agent 已确认配置。"
        if legacy:
            reason += " 当前为兼容配置，更新远程 Agent 后才能应用出口解析策略。"
        retries.pop(id, None)
    else:
        state = "等待应用"
        reason = "目标配置已下发，等待 Agent 确认。"
    if not wildcard:
        reason += " 请通过 SSH 更新 Agent 以启用通配监听。"
    changed_reason = last_reports.get(id, {}).get("reason") != reason
    last_reports[id] = dict(rev=rev, reason=reason)
    previous = status.get(id)
    if (
        not previous
        or time.time() - previous[0] > offline_after(id)
        or previous[1:] != (state, desired)
        or changed_reason
    ):
        log_event(
            id,
            nodes[id]["name"],
            f"{state} · {desired[:10]} · {reason}",
            "error" if state == "应用失败" else "info",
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
        nodes = snapshot()
        id = nodes.tokens.get(key)
        if not id:
            abort(403)
        f = request.form
        record_addresses(id, f)
        result = heartbeat(nodes, id, f.get("rev"), f.get("error"), f)
        # Older agents do not send the generation and always receive full JSON.
        if (
            not f.get("error")
            and f.get("rev") == result["rev"]
            and f.get("applied_generation") == str(result["generation"])
            and f.get("core_state") == ("paused" if result["paused"] else "running")
        ):
            if f.get("adaptive") == "1":
                intervals[id] = console.delay()
                return "", 204, {"X-SG-Next": str(intervals[id])}
            intervals.pop(id, None)
            return "", 204
        return result


def local_sync(rev, error, **report):
    with lock:
        nodes = snapshot()
        if "local" in nodes:
            record_addresses("local", agent.addresses())
            return heartbeat(nodes, "local", rev, error, report)


def supervise_local():
    while True:
        try:
            with lock:
                enabled = "local" in snapshot()
            if enabled:
                agent.main(
                    local_sync,
                    lambda: 3 if console.delay() == 5 else min(15, console.delay()),
                    local_changed,
                )
                for name in ("live.json", "new.json", "paused"):
                    (root / "local" / name).unlink(missing_ok=True)
        except Exception:
            with lock:
                log_event(
                    "local", "面板本机", "内置 Agent 异常退出，正在重新启动。", "error"
                )
            app.logger.exception("本机 Agent 异常")
        time.sleep(2)


def change(nodes, f):
    op = f["op"]
    id = secrets.token_hex(8)
    if op == "strategy":
        n = nodes[f["id"]]
        if n["role"] != "agent" or f["strategy"] not in STRATEGIES:
            raise ValueError("请选择有效的服务器和解析策略")
        n["strategy"] = f["strategy"]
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
        retries.pop(id, None)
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
    inherit = None
    new_source = ""
    via = None
    if op == "route":
        entry = nodes.get(f.get("id"))
        if not entry or "target" not in f or (f["target"] and f["target"] not in nodes):
            raise ValueError("入口或落地节点不存在，请刷新后重新选择")
        target = f["target"]
        if entry["role"] != "relay" or (
            target
            and (
                nodes[target]["role"] != "exit"
                or nodes[target].get("agent") == entry["agent"]
            )
        ):
            raise ValueError("请选择其他服务器上的落地节点")
        if target and ("exit_host" in f or "exit_port" in f):
            base = nodes[target]["outbound"]
            host = f.get("exit_host", "").strip()
            raw_port = f.get("exit_port", "").strip()
            if not raw_port.isdecimal() or not 1 <= int(raw_port) <= 65535:
                raise ValueError("请填写有效的落地端口")
            port = int(raw_port)
            if host != base["server"]:
                try:
                    address = ip_address(host)
                except ValueError:
                    raise ValueError("请填写有效的落地 IP") from None
                if (
                    address.is_unspecified
                    or address.is_multicast
                    or getattr(address, "ipv4_mapped", None)
                    or "%" in host
                ):
                    raise ValueError("请填写有效的落地 IP")
                if (
                    nodes[target].get("agent")
                    and address.version != ip_address(base["server"]).version
                ):
                    raise ValueError("落地 IP 必须与落地节点的监听地址族一致")
                host = str(address)
            if (host, port) != (base["server"], base["server_port"]):
                via = dict(server=host, server_port=port)
        source = f.get("source", "").strip()
        if target and nodes[target].get("agent"):
            dest = nodes[target]
            if not source:
                version = ip_address(dest["inbound"]["listen"]).version
                source = addresses.get(entry["agent"], {}).get("ipv" + str(version), "")
            if not source and "mode" in f:
                raise ValueError("请填写入口服务器实际出口 IP")
            source = source or entry["outbound"]["server"]
            try:
                ip_address(source)
            except ValueError:
                raise ValueError(
                    "入口实际出口 IP 格式错误，请填写单个 IP，不含端口"
                ) from None
            if not source_for(dict(entry, source=source), dest):
                raise ValueError("请填写与落地同地址族的入口服务器实际出口 IP")
        else:
            source = ""
        mode = f.get("mode", "replace")
        if mode == "replace":
            entry["via"] = via
            entry["source"] = source
            entry["target"] = target
            return
        if mode != "clone" or entry.get("target") or not target:
            raise ValueError("请从直连节点选择一个落地来新增中转")
        raw_port = str(f.get("clone_port", "")).strip()
        if not re.fullmatch(r"[0-9]{1,5}", raw_port) or not 1 <= int(raw_port) <= 65535:
            raise ValueError(
                "请填写新入口监听端口（1–65535），不要填写落地端口或 IP:端口"
            )
        if int(raw_port) == entry["inbound"]["listen_port"]:
            raise ValueError("新入口监听端口不能与原直连相同")
        if f.get("inherit") == "on":
            inherit = entry
        inbound = entry["inbound"]
        op = "line"
        new_source = source
        f = dict(
            op=op,
            name=f.get("clone_name", ""),
            port=raw_port,
            agent=entry["agent"],
            role="relay",
            target=target,
            ip=f.get(
                "clone_ip", entry.get("share_ip", entry["outbound"]["server"])
            ).strip(),
            family=str(ip_address(inbound["listen"]).version),
            kind=inbound["type"],
            method=inbound.get("method"),
            sni=inbound.get("tls", {}).get("server_name", ""),
        )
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
        clear_runtime(id)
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
    # Share links, transport endpoints and the listener family are separate.
    try:
        public = ip_address(f["ip"].strip())
    except ValueError:
        raise ValueError("节点 IP 格式错误，请填写单个 IP，不带方括号或端口") from None
    share_ip = str(public)
    if (
        public.is_unspecified
        or public.is_multicast
        or getattr(public, "ipv4_mapped", None)
        or "%" in share_ip
    ):
        raise ValueError("请填写有效的节点 IP")
    endpoint_ip = (previous or {}).get("outbound", {}).get("server", share_ip)
    if f.get("family", str(public.version)) != str(public.version):
        raise ValueError("节点 IP 与所选监听地址族不一致")
    if f["role"] == "exit":
        # Keep legacy split addresses when an unrelated field is edited.
        if not previous or share_ip != previous.get("share_ip", endpoint_ip):
            endpoint_ip = share_ip
    elif ip_address(endpoint_ip).version != public.version:
        endpoint_ip = share_ip
    i, o = build(dict(f, ip=endpoint_ip), previous or inherit)
    if previous:
        edit_credentials(i, o, f)
        if f["role"] == "exit" and any(
            n.get("target") == id and not source_for(n, dict(inbound=i))
            for n in nodes.values()
        ):
            raise ValueError("请先解除此落地的出口绑定再切换地址族")
    if agent == "local" and i["listen_port"] == int(os.getenv("PORT", "8090")):
        raise ValueError("该端口用于管理面板，请更换节点监听端口")
    if any(
        n is not previous
        and n.get("agent") == agent
        and n["inbound"]["listen_port"] == i["listen_port"]
        for n in nodes.values()
    ):
        raise ValueError("该服务器的端口已被其他节点使用")
    if not previous:
        # Preserve existing drag positions and the old order of unranked rows.
        siblings = [n for n in nodes.values() if n.get("agent") == agent]
        next_rank = (
            max(
                (n.get("rank", -1) for n in nodes.values() if n["role"] != "agent"),
                default=-1,
            )
            + 1
        )
        for sibling in reversed(siblings):
            if "rank" not in sibling:
                sibling["rank"] = next_rank
                next_rank += 1
    nodes[id] = dict(
        previous or {},
        note=note,
        name=name,
        role=f["role"],
        agent=agent,
        target=target,
        source=previous.get("source", "") if previous else new_source,
        via=previous.get("via") if previous else via,
        share_ip=share_ip,
        inbound=i,
        outbound=o,
        dual=f["role"] == "exit" and f.get("dual") == "on",
    )
    if not previous:
        nodes[id]["rank"] = next_rank


def server_states(nodes):
    states = {}
    for id, n in nodes.items():
        if n["role"] == "agent":
            t, s, r = status.get(id, (0, "", ""))
            states[id] = (
                "离线"
                if time.time() - t > offline_after(id)
                else (
                    s
                    if desired_config(
                        nodes,
                        id,
                        cores.get(id, {}).get("legacy_resolver", False),
                        not cores.get(id, {}).get("legacy_listen", False),
                    )[1]
                    == r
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
    if (
        not session.get("admin")
        or not session.get("csrf")
        or request.form.get("csrf") != session.get("csrf")
    ):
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
        headers={"User-Agent": "SingGather"},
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


@app.get("/healthz")
def health():
    # Check data loading, templates and assets without exposing any server details.
    with lock:
        snapshot()
    for template in ("index.html", "dialogs.html", "monitor.html", "console.html"):
        app.jinja_env.get_template(template)
    if not all(
        (Path(app.static_folder) / name).is_file()
        for name in ("app.js", "app.css", "icon.svg", "icon-192.png")
    ):
        abort(503)
    return "", 204


@app.get("/api/hardware")
def hardware_stats():
    if not session.get("admin"):
        abort(403)
    return hardware.snapshot()


@app.get("/api/logs")
def logs():
    if not session.get("admin"):
        abort(403)
    with lock:
        return dict(events=list(events))


@app.get("/api/config/<id>")
def view_config(id):
    if not session.get("admin"):
        abort(403)
    with lock:
        nodes = snapshot()
        if nodes.get(id, {}).get("role") != "agent":
            abort(404)
        cfg, rev = desired_config(nodes, id)
        states, seen = server_states(nodes)
        previous = confirmed.get(id)
        report = last_reports.get(id, {})
        return dict(
            name=nodes[id]["name"],
            state=states[id],
            seen=seen.get(id),
            core=cores.get(id, {}).get("state"),
            legacy=cores.get(id, {}).get("legacy_resolver", False),
            reason=report.get("reason"),
            reported=report.get("rev"),
            current=(
                previous if previous and previous["rev"] == report.get("rev") else None
            ),
            target=dict(config=masked(cfg), rev=rev),
        )


@app.post("/api/retry/<id>")
def retry(id):
    if (
        not session.get("admin")
        or not session.get("csrf")
        or request.form.get("csrf") != session.get("csrf")
    ):
        abort(403)
    with lock:
        nodes = read()
        if nodes.get(id, {}).get("role") != "agent":
            abort(404)
        n = nodes[id]
        if id in retries:
            return dict(queued=True)
        n["generation"] = n.get("generation", 0) + 1
        save(store, nodes)
        retries[id] = n["generation"]
        if id in status:
            status[id] = (status[id][0], "待下发", status[id][2])
        log_event(id, n["name"], "已请求重新下发，等待下一次心跳。")
        return dict(queued=True)


@app.get("/api/status")
def api_status():
    if not session.get("admin"):
        abort(403)
    with lock:
        states, seen = server_states(snapshot())
        return dict(
            states=states,
            seen=seen,
            addresses=addresses.copy(),
            cores=cores.copy(),
            latency=(
                {
                    host: {
                        target: list(points) for target, (_, points) in history.items()
                    }
                    for host, history in latencies.items()
                    if host in states
                }
                if request.args.get("latency")
                else {}
            ),
        )


@app.route("/", methods=["GET", "POST"])
def index():
    f = request.form
    csrf = session.setdefault("csrf", secrets.token_hex(24))
    if request.method == "POST" and f.get("csrf") != csrf:
        abort(403)
    if not session.get("admin"):
        if request.method == "POST" and not console.allow_login():
            return (
                render_template("index.html", error="登录尝试过多，请 60 秒后再试"),
                429,
            )
        if request.method == "POST" and check_password_hash(
            app.config["HASH"], f.get("password", "")
        ):
            session.clear()
            session.permanent = True
            with console.login_lock:
                console.attempts.clear()
            session["issued"] = int(time.time())
            session["admin"] = True
            return redirect("/")
        return render_template("index.html", error="密码错误" if f else "")
    if f.get("op") == "logout":
        session.clear()
        return redirect("/")
    with lock:
        page = request.args.get("page", "overview")
        if page not in ("overview", "servers", "nodes", "logs", "rules", "settings"):
            abort(404)
        command = error = None
        route_json = (
            f.get("op") == "route"
            and request.headers.get("Accept") == "application/json"
        )
        if request.method == "POST":
            try:
                nodes = read()
                key = change(nodes, f)
                save(store, nodes)
                if f.get("op") == "control":
                    ident = f["id"]
                    operation = {"pause": "暂停", "resume": "启动", "restart": "重启"}[
                        f["cmd"]
                    ]
                    log_event(
                        ident, nodes[ident]["name"], f"已请求{operation} sing-box。"
                    )
                    if ident in status:
                        status[ident] = (status[ident][0], "待下发", status[ident][2])
                if route_json:
                    return dict(saved=True)
                if not key:
                    return redirect("/?page=" + page)
                code = secrets.token_urlsafe(32)
                tickets[key] = (digest(code), time.time() + 600)
                url = nodes[key]["panel"]
                command = enrollment_command(url, code)
            except (ValueError, KeyError, UnicodeError) as e:
                error = (
                    str(e)
                    if type(e) is ValueError and not str(e).isascii()
                    else "参数错误，请检查链接、地址和选项"
                )
                if route_json:
                    return (
                        dict(
                            error=(
                                error
                                if not isinstance(e, KeyError)
                                else "节点或表单字段已变更，请刷新页面后重试"
                            )
                        ),
                        400,
                    )
        nodes = snapshot()
        states, seen = server_states(nodes)
        current_cores = cores.copy()
        current_addresses = addresses.copy()
    # Rendering and reading /proc must not block Agent syncs.
    order = display_order(nodes)
    return render_template(
        "index.html",
        nodes={i: nodes[i] for i in order},
        exit_ids=sorted(
            (i for i in order if nodes[i]["role"] == "exit"),
            key=lambda i: not nodes[i].get("agent"),
        ),
        states={i: states[i] for i in order if i in states},
        counts=Counter(n["agent"] for n in nodes.values() if n.get("agent")),
        strategy_labels={
            "ipv4_only": "仅 IPv4",
            "prefer_ipv4": "优先 IPv4",
            "prefer_ipv6": "优先 IPv6",
            "ipv6_only": "仅 IPv6",
        },
        default_strategy=DEFAULT_STRATEGY,
        share_url=share_url,
        route_key=route_key,
        prefs=console.options,
        rule_lists=console.listing() if page == "rules" else [],
        metrics=hardware.snapshot() if page == "overview" else None,
        bound={n["target"] for n in nodes.values() if n.get("target")},
        cores=current_cores,
        addresses=current_addresses,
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
        if os.environ.get("SG_WORKER_SOCKET"):
            serve(app, unix_socket=os.environ["SG_WORKER_SOCKET"])
        else:
            serve(app, host="127.0.0.1", port=int(os.getenv("PORT", "8090")))
