import base64
import hmac
import hashlib
import re
import secrets
import uuid
from copy import deepcopy
from ipaddress import ip_address
from urllib.parse import quote, unquote, urlencode, urlsplit

from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey

from contract import DEFAULT_STRATEGY, STRATEGIES

AES = "2022-blake3-aes-256-gcm"
METHODS = {AES: 32, "2022-blake3-aes-128-gcm": 16, "2022-blake3-chacha20-poly1305": 32}


def encode_key(raw):
    return base64.urlsafe_b64encode(raw).decode().rstrip("=")


def decode(s):
    return base64.b64decode(s + "=" * (-len(s) % 4), altchars=b"-_", validate=True)


def share_url(node):
    o = node["outbound"]
    host = node.get("share_ip", o["server"])
    if ":" in host:
        host = f"[{host}]"
    dest = f"{host}:{o['server_port']}"
    label = quote(node["name"], safe="")
    if o["type"] == "vless":
        tls = o["tls"]
        reality = tls["reality"]
        params = urlencode(
            dict(
                encryption="none",
                flow=o["flow"],
                security="reality",
                pbk=reality["public_key"],
                sid=reality["short_id"],
                sni=tls["server_name"],
                fp="edge",
            )
        )
        return f"vless://{o['uuid']}@{dest}?{params}#{label}"
    if o["type"] == "shadowsocks":
        return f"ss://{o['method']}:{o['password']}@{dest}#{label}"
    auth = ""
    if o.get("username") or o.get("password"):
        auth = quote(o["username"], safe="") + ":" + quote(o["password"], safe="") + "@"
    return f"socks5://{auth}{dest}#{label}"


def split_link(raw):
    raw = raw.strip()
    if any(c in raw for c in "\r\n\t"):
        raise ValueError("请一次导入一条节点链接")
    raw, _, label = raw.partition("#")
    scheme, sep, body = raw.partition("://")
    scheme = scheme.lower()
    if not sep or scheme not in ("ss", "socks", "socks5"):
        raise ValueError("URL 落地仅支持 SS2022 和 SOCKS5")
    if "?" in body:
        raise ValueError("暂不支持插件或附加参数")
    if scheme == "ss" and "@" not in body:
        body, _, embedded = decode(body.rstrip("/")).decode().partition("#")
        label = label or embedded
    auth, at, host = body.rpartition("@")
    if at:
        auth = auth.replace("/", "%2F")
    return urlsplit(scheme + "://" + auth + at + host), unquote(label).strip()


def external(raw):
    u, _ = split_link(raw)
    if not u.hostname or not u.port or u.path not in ("", "/") or u.query:
        raise ValueError("需要单条无插件节点链接")
    if any(c.isspace() for c in u.hostname) or any(
        c in u.hostname for c in ("%", "/", "\\")
    ):
        raise ValueError("落地地址无效")
    dst = dict(server=u.hostname, server_port=u.port)
    user, pwd = unquote(u.username or ""), unquote(u.password or "")
    if user and u.password is None:
        user, pwd = decode(user).decode().split(":", 1)
    if u.scheme in ("socks5", "socks"):
        return dict(type="socks", version="5", username=user, password=pwd, **dst)
    if u.scheme != "ss" or user not in METHODS or len(decode(pwd)) != METHODS[user]:
        raise ValueError("SS2022 方法或密钥长度错误")
    return dict(
        type="shadowsocks",
        method=user,
        password=base64.b64encode(decode(pwd)).decode(),
        **dst,
    )


def build(form, previous=None):
    addr = ip_address(form["ip"])
    role, kind, port = form["role"], form["kind"], int(form["port"])
    if (
        addr.is_unspecified
        or addr.is_multicast
        or getattr(addr, "ipv4_mapped", None)
        or "%" in str(addr)
    ):
        raise ValueError("请输入节点对外访问的具体单播 IP")
    if role not in ("relay", "exit") or not 1 <= port <= 65535:
        raise ValueError("角色或端口无效")
    old = previous and previous["inbound"]["type"] == kind
    if role == "exit" and kind != "shadowsocks":
        raise ValueError("落地和落地（可直连）仅支持 SS2022")
    inbound = dict(type=kind, listen=str(addr), listen_port=port)
    outbound = dict(type=kind, server=str(addr), server_port=port)
    if kind == "shadowsocks":
        if role == "relay" and addr.version != 6:
            raise ValueError("SS2022 直连和中转只允许 IPv6")
        method = form.get("method") or (
            "2022-blake3-aes-128-gcm" if role == "exit" else AES
        )
        if old and previous["inbound"]["method"] == method:
            key = previous["inbound"]["password"]
        else:
            key = base64.b64encode(secrets.token_bytes(METHODS[method])).decode()
        for d in (inbound, outbound):
            d.update(method=method, password=key)
    elif kind == "vless":
        host = form["sni"].strip()
        if not re.fullmatch(r"[a-zA-Z0-9.-]{1,253}", host):
            raise ValueError("请填写握手域名")
        if old:
            i, o = deepcopy(previous["inbound"]), deepcopy(previous["outbound"])
            i.update(inbound)
            o.update(outbound)
            i["tls"]["server_name"] = o["tls"]["server_name"] = host
            i["tls"]["reality"]["handshake"]["server"] = host
            return i, o
        key = X25519PrivateKey.generate()
        sid = secrets.token_hex(8)
        user = dict(uuid=str(uuid.uuid4()), flow="xtls-rprx-vision")
        tls = dict(enabled=True, server_name=host)
        inbound.update(
            users=[user],
            tls=dict(
                **tls,
                reality=dict(
                    enabled=True,
                    handshake=dict(server=host, server_port=443),
                    private_key=encode_key(key.private_bytes_raw()),
                    short_id=[sid],
                ),
            ),
        )
        outbound.update(
            **user,
            tls=dict(
                **tls,
                utls=dict(enabled=True, fingerprint="chrome"),
                reality=dict(
                    enabled=True,
                    public_key=encode_key(key.public_key().public_bytes_raw()),
                    short_id=sid,
                ),
            ),
        )
    else:
        raise ValueError("不支持的协议")
    return inbound, outbound


def edit_credentials(inbound, outbound, form):
    def key(text, size):
        try:
            raw = decode(text.strip())
        except ValueError:
            raise ValueError("密钥必须为有效 Base64") from None
        if len(raw) != size:
            raise ValueError(f"密钥解码后必须为 {size} 字节")
        return raw

    rotate = form.get("rotate") == "on"
    if inbound["type"] == "shadowsocks":
        size = METHODS[inbound["method"]]
        if rotate or form.get("ss_key"):
            raw = secrets.token_bytes(size) if rotate else key(form["ss_key"], size)
            inbound["password"] = outbound["password"] = base64.b64encode(raw).decode()
        return
    ir = inbound["tls"]["reality"]
    out = outbound["tls"]["reality"]
    if rotate or form.get("user_uuid"):
        try:
            val = str(uuid.uuid4() if rotate else uuid.UUID(form["user_uuid"].strip()))
        except ValueError:
            raise ValueError("UUID 格式错误") from None
        inbound["users"][0]["uuid"] = outbound["uuid"] = val
    if rotate or form.get("short_id"):
        sid = secrets.token_hex(8) if rotate else form["short_id"].strip().lower()
        if not re.fullmatch(r"(?:[0-9a-f]{2}){1,8}", sid):
            raise ValueError("Short ID 需要 2 到 16 位偶数长度十六进制")
        ir["short_id"] = [sid]
        out["short_id"] = sid
    if rotate or form.get("private_key"):
        private = (
            X25519PrivateKey.generate()
            if rotate
            else X25519PrivateKey.from_private_bytes(key(form["private_key"], 32))
        )
        ir["private_key"] = encode_key(private.private_bytes_raw())
        out["public_key"] = encode_key(private.public_key().public_bytes_raw())


def exit_key(tag, inbound):
    # A previously distributed client credential must not work in transit mode.
    raw = decode(inbound["password"])
    return base64.b64encode(
        hmac.digest(raw, ("sg-exit:" + tag).encode(), "sha256")[: len(raw)]
    ).decode()


def source_for(entry, dest):
    ip = ip_address(entry.get("source") or entry["outbound"]["server"])
    if ip.version != ip_address(dest["inbound"]["listen"]).version:
        return None
    if (
        ip.is_unspecified
        or ip.is_multicast
        or ip.is_loopback
        or getattr(ip, "ipv4_mapped", None)
        or "%" in str(ip)
    ):
        return None
    return str(ip) + "/" + str(ip.max_prefixlen)


def route_key(node):
    key = node["target"]
    if node.get("via"):
        via = node["via"]
        key += (
            "-"
            + hashlib.sha256(
                f"{via['server']}:{via['server_port']}".encode()
            ).hexdigest()[:16]
        )
    return key


def config(nodes, agent, wildcard=True):
    strategy = nodes.get(agent, {}).get("strategy", DEFAULT_STRATEGY)
    if strategy not in STRATEGIES:
        raise ValueError("不支持的域名解析策略")
    direct = dict(
        type="direct",
        tag="direct",
        domain_resolver=dict(server="system", strategy=strategy),
    )
    ins, outs, rules = [], [direct], []
    used = set()
    bindings = {}
    for entry in nodes.values():
        if entry.get("target"):
            bindings.setdefault(entry["target"], []).append(entry)
    for tag, n in nodes.items():
        if n.get("agent") != agent:
            continue
        # Stored IPs are advertised addresses, not necessarily local interfaces.
        address = n["inbound"]["listen"]
        listen = ("::" if ":" in address else "0.0.0.0") if wildcard else address
        inbound = dict(n["inbound"], tag=tag, listen=listen)
        if listen == "::":
            # A dual-stack socket can also accept IPv4-mapped clients.
            rules.append(
                dict(
                    inbound=[tag],
                    action="reject",
                    source_ip_cidr=["0.0.0.0/0", "::ffff:0:0/96"],
                )
            )
        if n["role"] == "exit" and (not n.get("dual") or tag in bindings):
            if inbound["type"] == "shadowsocks":
                inbound["password"] = exit_key(tag, inbound)
            allowed = sorted(
                {
                    src
                    for entry in bindings.get(tag, [])
                    if (src := source_for(entry, n))
                }
            )
            if allowed:
                rules.append(
                    dict(
                        inbound=[tag],
                        source_ip_cidr=allowed,
                        action="route",
                        outbound="direct",
                    )
                )
            rules.append(dict(inbound=[tag], action="reject"))
        ins.append(inbound)
        target = n["target"]
        if target:
            dest = nodes[target]
            if (
                dest["role"] != "exit"
                or dest.get("agent") == agent
                or n["role"] != "relay"
            ):
                raise ValueError("无效的出口绑定")
            out_tag = "exit-" + route_key(n)
            if out_tag not in used:
                outbound = dict(dest["outbound"], tag=out_tag)
                if n.get("via"):
                    outbound.update(
                        server=n["via"]["server"], server_port=n["via"]["server_port"]
                    )
                if dest.get("agent") and outbound["type"] == "shadowsocks":
                    outbound["password"] = exit_key(target, dest["inbound"])
                outs.append(outbound)
                used.add(out_tag)
            rules.append(dict(inbound=[tag], action="route", outbound=out_tag))
    return dict(
        dns=dict(servers=[dict(type="local", tag="system")]),
        inbounds=ins,
        outbounds=outs,
        route=dict(default_domain_resolver="system", final="direct", rules=rules),
    )
