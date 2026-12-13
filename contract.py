"""Agent-side wire contract. Only the panel's sing-box subset is accepted."""

import hashlib
import json

STRATEGIES = ("ipv4_only", "prefer_ipv4", "prefer_ipv6", "ipv6_only")
DEFAULT_STRATEGY = "ipv4_only"


def check(value, schema):
    if isinstance(schema, dict):
        if type(value) is not dict or value.keys() != schema.keys():
            raise ValueError("不支持的配置字段")
        for k, v in value.items():
            check(v, schema[k])
    elif isinstance(schema, list):
        if type(value) is not list:
            raise ValueError("需要列表")
        for item in value:
            check(item, schema[0])
    elif isinstance(schema, type):
        if type(value) is not schema:
            raise ValueError("配置类型错误")
    elif value != schema or type(value) is not type(schema):
        raise ValueError("不支持的配置值")


def validate_config(c):
    if type(c) is not dict or set(c) != {"dns", "inbounds", "outbounds", "route"}:
        raise ValueError("配置结构不支持")
    check(c["dns"], {"servers": [{"type": "local", "tag": "system"}]})
    for inbound, items in [(True, c["inbounds"]), (False, c["outbounds"])]:
        check(items, [dict])
        for item in items:
            kind = item.get("type")
            shape = dict(tag=str, type=kind)
            if kind == "direct" and not inbound:
                direct = dict(tag="direct", type="direct")
                if "domain_resolver" in item:
                    direct["domain_resolver"] = dict(server="system", strategy=str)
                check(item, direct)
                if (
                    item.get("domain_resolver", {}).get("strategy", DEFAULT_STRATEGY)
                    not in STRATEGIES
                ):
                    raise ValueError("不支持的域名解析策略")
                continue
            shape.update(
                dict(listen=str, listen_port=int)
                if inbound
                else dict(server=str, server_port=int)
            )
            if kind == "shadowsocks":
                shape.update(method=str, password=str)
            elif kind == "socks" and not inbound:
                shape.update(version="5", username=str, password=str)
            elif kind == "vless":
                tls = dict(enabled=True, server_name=str)
                user = dict(uuid=str, flow="xtls-rprx-vision")
                if inbound:
                    tls.update(
                        reality=dict(
                            enabled=True,
                            handshake=dict(server=str, server_port=443),
                            private_key=str,
                            short_id=[str],
                        )
                    )
                    shape.update(users=[user], tls=tls)
                else:
                    tls.update(
                        reality=dict(enabled=True, public_key=str, short_id=str),
                        utls=dict(enabled=True, fingerprint="chrome"),
                    )
                    shape.update(user, tls=tls)
            else:
                raise ValueError("不支持的协议")
            check(item, shape)
    route = c["route"]
    check(route, dict(default_domain_resolver="system", final="direct", rules=[dict]))
    for rule in route["rules"]:
        shape = dict(inbound=[str], action="reject")
        if rule["action"] == "reject" and rule.get("source_ip_cidr") == [
            "0.0.0.0/0",
            "::ffff:0:0/96",
        ]:
            shape.update(source_ip_cidr=[str])
        if rule["action"] == "route":
            shape.update(action="route", outbound=str)
            if "source_ip_cidr" in rule:
                shape.update(source_ip_cidr=[str])
        check(rule, shape)


def revision(config):
    """Same canonical digest on panel, Agent, and disk recovery."""
    return hashlib.sha256(json.dumps(config, sort_keys=True).encode()).hexdigest()


def validate_response(result):
    check(result, dict(config=dict, paused=bool, generation=int, rev=str))
    validate_config(result["config"])
    if result["rev"] != revision(result["config"]):
        raise ValueError("配置版本不匹配")
