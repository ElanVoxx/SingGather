package engine

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// These shapes deliberately exclude executable hooks, files, plugins and downloads.
type object = map[string]any
type shape map[string]any

func allowed(v any, s any) bool {
	switch spec := s.(type) {
	case shape:
		m, ok := v.(object)
		if !ok || len(m) != len(spec) {
			return false
		}
		for k, t := range spec {
			if !allowed(m[k], t) {
				return false
			}
		}
		return true
	case []any:
		a, ok := v.([]any)
		if !ok {
			return false
		}
		for _, x := range a {
			if !allowed(x, spec[0]) {
				return false
			}
		}
		return true
	case func(any) bool:
		return spec(v)
	case string:
		x, ok := v.(string)
		return ok && x == spec
	case bool:
		x, ok := v.(bool)
		return ok && x == spec
	case int:
		x, ok := v.(float64)
		return ok && x == float64(spec)
	}
	return false
}
func str(v any) bool { _, ok := v.(string); return ok }
func port(v any) bool {
	x, ok := v.(float64)
	return ok && x >= 1 && x <= 65535 && float64(int(x)) == x
}
func addr(v any) bool {
	s, _ := v.(string)
	a, e := netip.ParseAddr(s)
	return e == nil && !a.IsMulticast() && !a.Is4In6() && a.Zone() == ""
}
func cidr(v any) bool {
	s, _ := v.(string)
	a, e := netip.ParsePrefix(s)
	return e == nil && a.IsSingleIP()
}
func route(v any) bool {
	m, _ := v.(object)
	s := shape{"inbound": []any{str}, "action": "reject"}
	if m["action"] == "reject" {
		if sources, ok := m["source_ip_cidr"].([]any); ok && len(sources) == 2 && sources[0] == "0.0.0.0/0" && sources[1] == "::ffff:0:0/96" {
			s["source_ip_cidr"] = []any{str}
		}
	}
	if m["action"] == "route" {
		s["action"] = "route"
		s["outbound"] = str
		if _, ok := m["source_ip_cidr"]; ok {
			s["source_ip_cidr"] = []any{cidr}
		}
	}
	return allowed(v, s)
}
func endpoint(in bool) func(any) bool {
	return func(v any) bool {
		m, _ := v.(object)
		kind, _ := m["type"].(string)
		s := shape{"type": kind, "tag": str}
		if kind == "direct" && !in {
			s["tag"] = "direct"
			if _, ok := m["domain_resolver"]; ok {
				s["domain_resolver"] = shape{"server": "system", "strategy": func(v any) bool {
					return v == "ipv4_only" || v == "ipv6_only" || v == "prefer_ipv4" || v == "prefer_ipv6"
				}}
			}
			return allowed(v, s)
		}
		if in {
			s["listen"] = addr
			s["listen_port"] = port
		} else {
			s["server"] = str
			s["server_port"] = port
		}
		switch kind {
		case "shadowsocks":
			s["method"] = str
			s["password"] = str
		case "socks":
			if in {
				return false
			}
			s["version"] = "5"
			s["username"] = str
			s["password"] = str
		case "vless":
			tls := shape{"enabled": true, "server_name": str}
			s["tls"] = tls
			if in {
				s["users"] = []any{shape{"uuid": str, "flow": "xtls-rprx-vision"}}
				tls["reality"] = shape{"enabled": true, "handshake": shape{"server": str, "server_port": 443}, "private_key": str, "short_id": []any{str}}
			} else {
				s["uuid"] = str
				s["flow"] = "xtls-rprx-vision"
				tls["utls"] = shape{"enabled": true, "fingerprint": "chrome"}
				tls["reality"] = shape{"enabled": true, "public_key": str, "short_id": str}
			}
		default:
			return false
		}
		return allowed(v, s)
	}
}

var configShape = shape{"dns": shape{"servers": []any{shape{"tag": "system", "type": "local"}}}, "inbounds": []any{endpoint(true)}, "outbounds": []any{endpoint(false)}, "route": shape{"default_domain_resolver": "system", "final": "direct", "rules": []any{route}}}

type desired struct {
	Config     json.RawMessage `json:"config"`
	Rev        string          `json:"rev"`
	Paused     *bool           `json:"paused"`
	Generation *int            `json:"generation"`
}

// Match the existing panel's json.dumps(sort_keys=True, ensure_ascii=True).
func canonical(b *strings.Builder, v any) {
	switch x := v.(type) {
	case object:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				b.WriteString(", ")
			}
			canonical(b, k)
			b.WriteString(": ")
			canonical(b, x[k])
		}
		b.WriteByte('}')
	case []any:
		b.WriteByte('[')
		for i, n := range x {
			if i > 0 {
				b.WriteString(", ")
			}
			canonical(b, n)
		}
		b.WriteByte(']')
	case string:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		enc.Encode(x)
		for _, r := range strings.TrimSuffix(buf.String(), "\n") {
			if r <= 126 {
				b.WriteRune(r)
			} else {
				for _, unit := range utf16.Encode([]rune{r}) {
					fmt.Fprintf(b, "\\u%04x", unit)
				}
			}
		}
	case float64:
		b.WriteString(strconv.FormatFloat(x, 'f', -1, 64))
	case bool:
		b.WriteString(strconv.FormatBool(x))
	}
}
func digest(cfg object) string {
	var b strings.Builder
	canonical(&b, cfg)
	return checksum([]byte(b.String()))
}

func validate(data []byte) (desired, error) {
	var d desired
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if !json.Valid(data) || dec.Decode(&d) != nil || d.Paused == nil || d.Generation == nil || *d.Generation < 0 || len(d.Rev) != 64 {
		return d, errors.New("invalid sync envelope")
	}
	var cfg object
	if json.Unmarshal(d.Config, &cfg) != nil || !allowed(cfg, configShape) || digest(cfg) != d.Rev {
		return d, errors.New("unsupported sing-box fields")
	}
	// Never pass the original representation (including potential duplicate keys) to the core.
	d.Config, _ = json.Marshal(cfg)
	return d, nil
}
func checksum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }
