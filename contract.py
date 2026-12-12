"""Agent-side wire contract. Only the panel's sing-box subset is accepted."""

import json, hashlib


def check(value, schema):
    if isinstance(schema, dict):
        if type(value) != dict or value.keys() != schema.keys():
            raise ValueError("不支持的配置字段")
        for k, v in value.items():
            check(v, schema[k])
    elif isinstance(schema, list):
        if type(value) != list:
            raise ValueError("需要列表")
        for item in value:
            check(item, schema[0])
    elif isinstance(schema, type):
        if type(value) != schema:
            raise ValueError("配置类型错误")
    elif value != schema or type(value) != type(schema):
        raise ValueError("不支持的配置值")


def validate_config(c):
    if type(c) != dict or set(c) != {"dns", "inbounds", "outbounds", "route"}:
        raise ValueError("配置结构不支持")
    check(c["dns"], {"servers": [{"type": "local", "tag": "system"}]})
    for inbound, items in [(True, c["inbounds"]), (False, c["outbounds"])]:
        for item in items:
            kind = item["type"]
            shape = dict(tag=str, type=kind)
            if kind == "direct" and not inbound:
                check(item, dict(tag="direct", type="direct"))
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
        if rule["action"] == "route":
            shape.update(action="route", outbound=str)
            if "source_ip_cidr" in rule:
                shape.update(source_ip_cidr=[str])
        check(rule, shape)


def validate_response(result):
    check(result, dict(config=dict, paused=bool, generation=int, rev=str))
    validate_config(result["config"])
    if (
        result["rev"]
        != hashlib.sha256(
            json.dumps(result["config"], sort_keys=True).encode()
        ).hexdigest()
    ):
        raise ValueError("配置版本不匹配")
