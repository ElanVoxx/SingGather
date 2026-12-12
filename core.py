from copy import deepcopy
import base64
import secrets
import uuid
import re
from ipaddress import ip_address
from urllib.parse import unquote, urlsplit, quote, urlencode
from cryptography.hazmat.primitives.asymmetric.x25519 import X25519PrivateKey

AES = "2022-blake3-aes-256-gcm"
METHODS = {AES: 32, "2022-blake3-aes-128-gcm": 16, "2022-blake3-chacha20-poly1305": 32}


def decode(s):
    return base64.b64decode(s + "=" * (-len(s) % 4), altchars=b"-_", validate=True)


def share_url(node):
    o = node["outbound"]
    host = o["server"]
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
        raise ValueError("请输入本机具体单播 IP")
    if role not in ("relay", "exit") or not 1 <= port <= 65535:
        raise ValueError("角色或端口无效")
    old = previous and previous["inbound"]["type"] == kind
    if role == "exit" and kind != "shadowsocks" and not old:
        raise ValueError("新建落地仅支持 SS2022")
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
        enc = lambda b: base64.urlsafe_b64encode(b).decode().rstrip("=")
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
                    private_key=enc(key.private_bytes_raw()),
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
                    public_key=enc(key.public_key().public_bytes_raw()),
                    short_id=sid,
                ),
            ),
        )
    else:
        raise ValueError("不支持的协议")
    return inbound, outbound


def config(nodes, agent):
    ins, outs, rules = [], [dict(type="direct", tag="direct")], []
    used = set()
    for tag, n in nodes.items():
        if n.get("agent") != agent:
            continue
        ins.append(dict(n["inbound"], tag=tag))
        target = n["target"]
        if target:
            dest = nodes[target]
            if (
                dest["role"] != "exit"
                or dest.get("agent") == agent
                or n["role"] != "relay"
            ):
                raise ValueError("无效的出口绑定")
            out_tag = "exit-" + target
            if target not in used:
                outs.append(dict(dest["outbound"], tag=out_tag))
                used.add(target)
            rules.append(dict(inbound=[tag], action="route", outbound=out_tag))
    return dict(
        dns=dict(servers=[dict(type="local", tag="system")]),
        inbounds=ins,
        outbounds=outs,
        route=dict(default_domain_resolver="system", final="direct", rules=rules),
    )
