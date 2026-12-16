package main

import (
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/ElanVoxx/SingGather/internal/engine"
	"github.com/google/uuid"
	"maps"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type M = map[string]any
type Node struct {
	DirectURL    bool   `json:"direct_url,omitempty"`
	ID           string `json:"id"`
	Role         string `json:"role"`
	Name         string `json:"name"`
	Note         string `json:"note,omitempty"`
	Panel        string `json:"panel,omitempty"`
	Hash         string `json:"hash,omitempty"`
	PendingHash  string `json:"pending_hash,omitempty"`
	PendingUntil int64  `json:"pending_until,omitempty"`
	Agent        string `json:"agent,omitempty"`
	Target       string `json:"target,omitempty"`
	In           M      `json:"inbound,omitempty"`
	Out          M      `json:"outbound,omitempty"`
	Via          M      `json:"via,omitempty"`
	Source       string `json:"source,omitempty"`
	IP           string `json:"share_ip,omitempty"`
	Strategy     string `json:"strategy,omitempty"`
	Dual         bool   `json:"dual,omitempty"`
	Paused       bool   `json:"paused,omitempty"`
	Gen          int    `json:"generation,omitempty"`
	Rank         *int   `json:"rank,omitempty"`
}
type Nodes []*Node

func (ns Nodes) get(id string) *Node {
	for _, n := range ns {
		if n.ID == id {
			return n
		}
	}
	return nil
}
func (ns Nodes) ordered() Nodes {
	out := slices.Clone(ns)
	slices.Reverse(out)
	slices.SortStableFunc(out, func(a, b *Node) int {
		if a.Rank == nil {
			if b.Rank == nil {
				return 0
			}
			return 1
		}
		if b.Rank == nil {
			return -1
		}
		return *a.Rank - *b.Rank
	})
	return out
}
func (ns Nodes) clone() Nodes {
	out := make(Nodes, len(ns))
	for i, n := range ns {
		c := *n
		out[i] = &c
	}
	return out
}
func ptr(i int) *int           { return &i }
func str(m M, k string) string { v, _ := m[k].(string); return v }
func sub(m M, k string) M      { v, _ := m[k].(M); return v }
func number(m M, k string) int { v, _ := strconv.Atoi(fmt.Sprint(m[k])); return v }
func token(n int) string       { raw := make([]byte, n); rand.Read(raw); return hex.EncodeToString(raw) }
func hash(s string) string     { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
func decode(s string) []byte {
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimRight(strings.NewReplacer("-", "+", "_", "/").Replace(s), "="))
	if err != nil {
		return nil
	}
	return raw
}
func (n *Node) ip() string {
	if n.IP != "" {
		return n.IP
	}
	return str(n.Out, "server")
}
func (n *Node) key() string {
	if n.Via == nil {
		return n.Target
	}
	return n.Target + "-" + hash(fmt.Sprintf("%s:%d", str(n.Via, "server"), number(n.Via, "server_port")))[:16]
}
func (n *Node) exitKey() string {
	raw := decode(str(n.In, "password"))
	if len(raw) != 16 && len(raw) != 32 {
		return ""
	}
	h := hmac.New(sha256.New, raw)
	h.Write([]byte("sg-exit:" + n.ID))
	return base64.StdEncoding.EncodeToString(h.Sum(nil)[:len(raw)])
}
func (n *Node) share() string {
	o := n.Out
	host := net.JoinHostPort(n.ip(), fmt.Sprint(o["server_port"]))
	label := "#" + strings.ReplaceAll(url.QueryEscape(n.Name), "+", "%20")
	if o["type"] == "socks" {
		auth := ""
		if user, pwd := str(o, "username"), str(o, "password"); user != "" || pwd != "" {
			auth = url.UserPassword(user, pwd).String() + "@"
		}
		return "socks5://" + auth + host + label
	}
	if o["type"] == "shadowsocks" {
		return fmt.Sprintf("ss://%s:%s@%s%s", o["method"], o["password"], host, label)
	}
	tls := sub(o, "tls")
	r := sub(tls, "reality")
	return fmt.Sprintf("vless://%s@%s?encryption=none&flow=xtls-rprx-vision&security=reality&pbk=%s&sid=%s&sni=%s&fp=edge%s", o["uuid"], host, r["public_key"], r["short_id"], tls["server_name"], label)
}
func address(s string) netip.Addr {
	a, e := netip.ParseAddr(s)
	if e != nil || a.Is4In6() || a.IsUnspecified() || a.IsMulticast() || a.Zone() != "" {
		return netip.Addr{}
	}
	return a
}
func source(n, d *Node) string {
	s := n.Source
	if s == "" {
		s = str(n.Out, "server")
	}
	a := address(s)
	if !a.IsValid() || a.IsLoopback() || a.BitLen() != address(str(d.In, "listen")).BitLen() {
		return ""
	}
	return netip.PrefixFrom(a, a.BitLen()).String()
}
func (ns Nodes) bindings(id string) Nodes {
	if id == "" {
		return nil
	}
	var b Nodes
	for _, n := range ns {
		if n.Target == id {
			b = append(b, n)
		}
	}
	return b
}

type Desired struct {
	Config     M      `json:"config"`
	Rev        string `json:"rev"`
	Paused     bool   `json:"paused"`
	Generation int    `json:"generation"`
}

func (ns Nodes) config(a *Node, wildcard, resolver bool) (Desired, error) {
	strategy := a.Strategy
	if strategy == "" {
		strategy = "ipv4_only"
	}
	direct := M{"type": "direct", "tag": "direct"}
	if resolver {
		direct["domain_resolver"] = M{"server": "system", "strategy": strategy}
	}
	ins, outs, rules := []M{}, []M{direct}, []M{}
	used := map[string]bool{}
	for _, n := range ns {
		if n.Agent != a.ID {
			continue
		}
		i := maps.Clone(n.In)
		if i == nil {
			return Desired{}, errors.New("缺少入站")
		}
		i["tag"] = n.ID
		tags := []string{n.ID}
		if wildcard {
			if strings.Contains(str(i, "listen"), ":") {
				i["listen"] = "::"
				rules = append(rules, M{"action": "reject", "inbound": tags, "source_ip_cidr": []string{"0.0.0.0/0", "::ffff:0:0/96"}})
			} else {
				i["listen"] = "0.0.0.0"
			}
		}
		if n.Role == "exit" {
			b := ns.bindings(n.ID)
			if !n.Dual || len(b) > 0 {
				if i["type"] == "shadowsocks" {
					i["password"] = n.exitKey()
				}
				var allowed []string
				for _, entry := range b {
					if ip := source(entry, n); ip != "" {
						allowed = append(allowed, ip)
					}
				}
				slices.Sort(allowed)
				if len(allowed) > 0 {
					rules = append(rules, M{"inbound": tags, "action": "route", "outbound": "direct", "source_ip_cidr": slices.Compact(allowed)})
				}
				rules = append(rules, M{"inbound": tags, "action": "reject"})
			}
		}
		ins = append(ins, i)
		if n.Target == "" {
			continue
		}
		d := ns.get(n.Target)
		if d == nil || d.DirectURL || d.Role != "exit" || d.Agent == a.ID || n.Role != "relay" || d.Out == nil {
			return Desired{}, errors.New("无效出口")
		}
		key := "exit-" + n.key()
		if !used[key] {
			o := maps.Clone(d.Out)
			o["tag"] = key
			if n.Via != nil {
				if host := str(n.Via, "server"); host != "" {
					o["server"] = host
				}
				if port := number(n.Via, "server_port"); port > 0 {
					o["server_port"] = port
				}
			}
			if d.Agent != "" && o["type"] == "shadowsocks" {
				o["password"] = d.exitKey()
			}
			outs = append(outs, o)
			used[key] = true
		}
		rules = append(rules, M{"inbound": tags, "action": "route", "outbound": key})
	}
	cfg := M{"dns": M{"servers": []M{{"type": "local", "tag": "system"}}}, "inbounds": ins, "outbounds": outs, "route": M{"default_domain_resolver": "system", "final": "direct", "rules": rules}}
	rev, err := engine.Revision(cfg)
	return Desired{cfg, rev, a.Paused, a.Gen}, err
}

const ss = "shadowsocks"
const aes = "2022-blake3-aes-128-gcm"

var sizes = map[string]int{aes: 16, "2022-blake3-aes-256-gcm": 32, "2022-blake3-chacha20-poly1305": 32}

func external(raw string) (M, string, error) {
	invalid := errors.New("请输入单条 SS2022 或 SOCKS5 链接")
	raw = strings.TrimSpace(raw)
	s, label, _ := strings.Cut(raw, "#")
	scheme, body, ok := strings.Cut(s, "://")
	if !ok || strings.ContainsAny(body, "?\r\n\t ") {
		return nil, "", invalid
	}
	if scheme == "ss" && !strings.Contains(body, "@") {
		body, label2, _ := strings.Cut(string(decode(strings.TrimSuffix(body, "/"))), "#")
		if label == "" {
			label = label2
		}
		s = "ss://" + body
	}
	if pos := strings.LastIndex(s, "@"); pos > len(scheme)+3 {
		s = s[:len(scheme)+3] + strings.ReplaceAll(s[len(scheme)+3:pos], "/", "%2F") + s[pos:]
	}
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || (u.Path != "" && u.Path != "/") || strings.ContainsAny(u.Hostname(), "%\\/") {
		return nil, "", invalid
	}
	port, _ := strconv.Atoi(u.Port())
	if port < 1 || port > 65535 {
		return nil, "", invalid
	}
	user := u.User.Username()
	pwd, present := u.User.Password()
	if user != "" && !present {
		user, pwd, ok = strings.Cut(string(decode(user)), ":")
		if !ok {
			return nil, "", invalid
		}
	}
	label, _ = url.PathUnescape(label)
	o := M{"server": u.Hostname(), "server_port": port, "username": user, "password": pwd, "type": "socks", "version": "5"}
	if scheme == "ss" {
		if sizes[user] == 0 || len(decode(pwd)) != sizes[user] {
			return nil, "", invalid
		}
		delete(o, "username")
		delete(o, "version")
		o["type"], o["method"], o["password"] = ss, user, base64.StdEncoding.EncodeToString(decode(pwd))
	} else if scheme != "socks5" && scheme != "socks" {
		return nil, "", invalid
	}
	return o, label, nil
}

var sniPattern = regexp.MustCompile(`^[a-zA-Z0-9.-]{1,253}$`)

func (n *Node) build(f url.Values, old *Node) error {
	ip := address(f.Get("ip"))
	port, _ := strconv.Atoi(f.Get("port"))
	kind := f.Get("kind")
	if !ip.IsValid() || port < 1 || port > 65535 {
		return errors.New("节点 IP 或端口无效")
	}
	if n.Role != "relay" && n.Role != "exit" || n.Role == "exit" && kind != ss || n.Role == "relay" && kind == ss && !ip.Is6() {
		return errors.New("落地仅支持 SS2022，直连 SS2022 仅支持 IPv6")
	}
	endpoint := ip.String()
	n.IP = endpoint
	if old != nil && (old.ip() == endpoint || n.Role == "relay" && address(str(old.Out, "server")).BitLen() == ip.BitLen()) {
		endpoint = str(old.Out, "server")
	}
	i, o := M{"type": kind, "listen": endpoint, "listen_port": port}, M{"type": kind, "server": endpoint, "server_port": port}
	keep := old != nil && old.In["type"] == kind && f.Get("rotate") != "on"
	switch kind {
	case ss:
		method := f.Get("method")
		if method == "" {
			method = aes
		}
		size := sizes[method]
		if size == 0 {
			return errors.New("不支持的加密方式")
		}
		raw := make([]byte, size)
		rand.Read(raw)
		if keep && old.In["method"] == method {
			raw = decode(str(old.In, "password"))
		}
		if key := f.Get("ss_key"); key != "" && f.Get("rotate") != "on" {
			raw = decode(key)
		}
		if len(raw) != size {
			return errors.New("密钥长度不匹配")
		}
		for _, m := range []M{i, o} {
			m["password"] = base64.StdEncoding.EncodeToString(raw)
			m["method"] = method
		}
	case "vless":
		host := f.Get("sni")
		if !sniPattern.MatchString(host) {
			return errors.New("握手域名无效")
		}
		id, sid, key := uuid.NewString(), token(8), ""
		if keep {
			id = str(old.Out, "uuid")
			sid = str(sub(sub(old.Out, "tls"), "reality"), "short_id")
			key = str(sub(sub(old.In, "tls"), "reality"), "private_key")
		}
		if f.Get("rotate") != "on" {
			if x := f.Get("user_uuid"); x != "" {
				id = x
			}
			if x := f.Get("short_id"); x != "" {
				sid = x
			}
			if x := f.Get("private_key"); x != "" {
				key = x
			}
		}
		if uuid.Validate(id) != nil || len(sid) < 2 || len(sid) > 16 {
			return errors.New("UUID 或 Short ID 无效")
		}
		if _, e := hex.DecodeString(sid); e != nil {
			return errors.New("Short ID 格式错误")
		}
		curve := ecdh.X25519()
		priv, e := curve.GenerateKey(rand.Reader)
		if key != "" {
			priv, e = curve.NewPrivateKey(decode(key))
		}
		if e != nil {
			return errors.New("私钥格式错误")
		}
		enc := base64.RawURLEncoding.EncodeToString
		flow := "xtls-rprx-vision"
		i["users"] = []M{{"uuid": id, "flow": flow}}
		i["tls"] = M{"enabled": true, "server_name": host, "reality": M{"enabled": true, "handshake": M{"server": host, "server_port": 443}, "private_key": enc(priv.Bytes()), "short_id": []string{sid}}}
		o["uuid"], o["flow"] = id, flow
		o["tls"] = M{"enabled": true, "server_name": host, "utls": M{"enabled": true, "fingerprint": "chrome"}, "reality": M{"enabled": true, "public_key": enc(priv.PublicKey().Bytes()), "short_id": sid}}
	default:
		return errors.New("不支持的协议")
	}
	n.In, n.Out = i, o
	return nil
}
func (ns Nodes) valid() error { return ns.validate(true) }
func (ns Nodes) validate(compile bool) error {
	ids := map[string]*Node{}
	credentials := map[string]bool{}
	ports := map[string]bool{}
	for _, n := range ns {
		if n == nil || n.ID == "" || ids[n.ID] != nil || n.Name == "" || utf8.RuneCountInString(n.Name) > 60 || utf8.RuneCountInString(n.Note) > 200 {
			return errors.New("节点记录无效")
		}
		if n.Role == "agent" {
			for _, k := range []string{n.Hash, n.PendingHash} {
				if k == "" {
					continue
				}
				if credentials[k] {
					return errors.New("服务器接入凭证重复")
				}
				credentials[k] = true
			}
		}
		if n.Dual && (n.Role != "exit" || n.Agent == "" || n.Target != "" || str(n.In, "type") != ss || str(n.Out, "type") != ss) {
			return errors.New("无效的 SS2022 出口设置")
		}
		if n.DirectURL && (n.Role != "exit" || n.Agent != "" || n.Dual || n.Out == nil || (n.Out["type"] != "socks" && n.Out["type"] != ss)) {
			return errors.New("无效的直连 URL 节点")
		}
		ids[n.ID] = n
	}
	for _, n := range ns {
		if n.Role == "agent" {
			if !compile {
				continue
			}
			if _, err := ns.config(n, true, true); err != nil {
				return err
			}
			continue
		}
		if n.Out == nil {
			return errors.New("缺少出站")
		}
		if n.Agent == "" {
			if n.Role != "exit" || n.Target != "" {
				return errors.New("无效 URL 落地")
			}
			continue
		}
		if a := ids[n.Agent]; a == nil || a.Role != "agent" || n.In == nil {
			return errors.New("服务器不存在")
		}
		key := fmt.Sprint(n.Agent, ":", n.In["listen_port"])
		if ports[key] {
			return errors.New("监听端口重复")
		}
		ports[key] = true
	}
	return nil
}
func masked(d Desired) M {
	b, _ := json.Marshal(d.Config)
	var obj any
	json.Unmarshal(b, &obj)
	var walk func(any)
	walk = func(v any) {
		switch m := v.(type) {
		case M:
			for k, x := range m {
				switch k {
				case "password", "uuid", "short_id", "private_key", "username":
					m[k] = "***"
				default:
					walk(x)
				}
			}
		case []any:
			for _, x := range m {
				walk(x)
			}
		}
	}
	walk(obj)
	return M{"rev": d.Rev, "config": obj}
}
