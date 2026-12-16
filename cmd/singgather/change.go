package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var endpointPattern = regexp.MustCompile(`^https://[a-zA-Z0-9.-]+(:[0-9]{1,5})?$`)

func (ns Nodes) nextRank(servers bool) *int {
	rank := 0
	for _, x := range ns.ordered() {
		if (x.Role == "agent") == servers {
			x.Rank = ptr(rank)
			rank++
		}
	}
	return ptr(rank)
}

func (s *State) change(f url.Values, port int) (string, error) {
	ns := s.Nodes
	id := f.Get("id")
	op := f.Get("op")
	n := ns.get(id)
	name := strings.TrimSpace(f.Get("name"))
	bad := errors.New("节点或参数已变更，请刷新重试")
	if n == nil && !slices.Contains([]string{"local", "agent", "url", "line", "order"}, op) {
		return "", bad
	}
	if op == "line" && name == "" {
		if a := ns.get(f.Get("agent")); a != nil {
			name = a.Name
		}
	}
	// Servers and nodes have separate names. A node may inherit its server's name.
	checkName := func(value string, server bool, except string) error {
		for _, other := range ns {
			if other.ID != except && (other.Role == "agent") == server && other.Name == value {
				return errors.New("名称重复，请修改名称")
			}
		}
		return nil
	}
	switch op {
	case "line", "agent", "edit", "rename":
		except := ""
		if op == "edit" || op == "rename" {
			except = id
		}
		if e := checkName(name, op == "agent" || op == "rename", except); e != nil {
			return "", e
		}
	case "local":
		if e := checkName("面板本机", true, ""); e != nil {
			return "", e
		}
	}
	switch op {
	case "local":
		if ns.get("local") != nil {
			return "", bad
		}
		s.Nodes = append(ns, &Node{ID: "local", Name: "面板本机", Role: "agent", Rank: ns.nextRank(true)})
	case "agent", "reissue":
		host := strings.TrimSuffix(f.Get("panel"), "/")
		if !endpointPattern.MatchString(host) {
			return "", errors.New("请填写不含路径的 HTTPS 面板地址")
		}
		u, e := url.Parse(host)
		if e != nil {
			return "", bad
		}
		if u.Port() != "" {
			p, _ := strconv.Atoi(u.Port())
			if p < 1 || p > 65535 {
				return "", bad
			}
		}
		if op == "agent" {
			n = &Node{ID: token(8), Name: name, Role: "agent", Rank: ns.nextRank(true)}
			s.Nodes = append(ns, n)
		}
		if n.Role != "agent" || n.ID == "local" {
			return "", bad
		}
		n.Panel = host
		n.PendingHash, n.PendingUntil = "", 0
		return n.ID, nil
	case "control", "strategy", "rename", "retry":
		if n.Role != "agent" {
			return "", bad
		}
		switch op {
		case "rename":
			n.Name = name
		case "strategy":
			n.Strategy = f.Get("strategy")
		case "retry":
			n.Gen++
		case "control":
			switch f.Get("cmd") {
			case "pause":
				n.Paused = true
			case "resume":
				n.Paused = false
			case "restart":
				n.Paused = false
				n.Gen++
			default:
				return "", bad
			}
		}
	case "delete":
		for _, x := range ns {
			if x.Agent == id || x.Target == id {
				return "", errors.New("请先解除引用此节点的线路")
			}
		}
		if n.Role == "agent" && s.Prefs.Tabs != nil {
			s.removeTab(id)
		}
		s.Nodes = slices.DeleteFunc(ns, func(x *Node) bool { return x.ID == id })
	case "order":
		group := f.Get("group")
		if group == "tabs" {
			return "", s.orderTabs(f)
		}
		if group != "nodes" && group != "servers" {
			return "", bad
		}
		ids := f["id"]
		seen := map[string]bool{}
		for _, k := range ids {
			x := ns.get(k)
			if x == nil || seen[k] || (x.Role == "agent") != (group == "servers") {
				return "", bad
			}
			seen[k] = true
		}
		i, rank := 0, 0
		for _, x := range ns.ordered() {
			if (x.Role == "agent") != (group == "servers") {
				continue
			}
			if seen[x.ID] {
				x = ns.get(ids[i])
				i++
			}
			x.Rank = ptr(rank)
			rank++
		}
	case "url", "edit_url":
		if op == "url" {
			n = &Node{ID: token(8), Role: "exit", Rank: ns.nextRank(false)}
			s.Nodes = append(ns, n)
		}
		if n.Agent != "" || n.Role != "exit" {
			return "", bad
		}
		n.DirectURL = f.Get("direct_url") == "on"
		if n.DirectURL && len(ns.bindings(n.ID)) > 0 {
			return "", errors.New("请先解除该 URL 节点的出口绑定，再切换为直连")
		}
		if raw := f.Get("url"); raw != "" || op == "url" {
			o, label, err := external(raw)
			if err != nil {
				return "", err
			}
			ns.normalizeVia(n, o)
			n.Out = o
			if name == "" {
				name = label
			}
			if name == "" {
				name = fmt.Sprintf("%s:%v", o["server"], o["server_port"])
			}
		}
		if name != "" {
			if e := checkName(name, false, n.ID); e != nil {
				return "", e
			}
			n.Name = name
		}
		n.Note = f.Get("note")
	case "route":
		if n.Dual && f.Get("mode") == "replace" {
			return "", errors.New("请先取消允许作为中转出口，再设置此节点的出口")
		}
		if (n.Role != "relay" && !(n.Dual && f.Get("mode") == "clone" && len(ns.bindings(n.ID)) == 0)) || !f.Has("target") {
			return "", bad
		}
		target := f.Get("target")
		d := ns.get(target)
		var via M
		src := ""
		if target != "" {
			if d == nil || d.DirectURL || d.Role != "exit" || d.Agent == n.Agent {
				return "", bad
			}
			if f.Has("exit_host") || f.Has("exit_port") {
				host := strings.TrimSpace(f.Get("exit_host"))
				p, _ := strconv.Atoi(f.Get("exit_port"))
				if p < 1 || p > 65535 {
					return "", errors.New("落地连接端口无效")
				}
				if host != str(d.Out, "server") {
					ip := address(host)
					if !ip.IsValid() || d.Agent != "" && ip.BitLen() != address(str(d.In, "listen")).BitLen() {
						return "", errors.New("落地 IP 无效或地址族不匹配")
					}
				}
				if host != str(d.Out, "server") || p != number(d.Out, "server_port") {
					via = M{}
					if host != str(d.Out, "server") {
						via["server"] = host
					}
					if p != number(d.Out, "server_port") {
						via["server_port"] = p
					}
				}
			}
			if d.Agent != "" {
				src = f.Get("source")
				if src == "" || source(&Node{Source: src}, d) == "" {
					return "", errors.New("请填写实际出口 IP，地址族需与落地相同")
				}
			}
		}
		if f.Get("mode") == "clone" {
			if n.Target != "" || d == nil {
				return "", bad
			}
			a := f.Get("clone_ip")
			if a == "" {
				a = n.ip()
			}
			if address(a).BitLen() != address(n.ip()).BitLen() {
				return "", errors.New("分享 IP 地址族不匹配")
			}
			lc := url.Values{"op": {"line"}, "agent": {n.Agent}, "role": {"relay"}, "name": {f.Get("clone_name")}, "ip": {a}, "port": {f.Get("clone_port")}, "kind": {str(n.In, "type")}, "method": {str(n.In, "method")}, "sni": {str(sub(n.In, "tls"), "server_name")}}
			if _, e := s.change(lc, port); e != nil {
				return "", e
			}
			c := s.Nodes[len(ns)]
			if f.Get("inherit") == "on" {
				if e := c.build(lc, n); e != nil {
					return "", e
				}
			}
			n = c
		} else if f.Get("mode") != "replace" {
			return "", bad
		}
		n.Target, n.Source, n.Via = target, src, via
	case "line", "edit":
		role := f.Get("role")
		// Preserve the existing exit+dual storage format for old databases and backups.
		allowExit := f.Get("allow_exit") == "on"
		if role != "relay" && role != "exit" {
			return "", bad
		}
		if allowExit {
			if role != "relay" || f.Get("kind") != ss {
				return "", errors.New("仅 SS2022 直连节点可允许作为中转出口")
			}
			if !address(f.Get("ip")).Is6() {
				return "", errors.New("SS2022 直连节点仅支持 IPv6")
			}
		}
		agent := f.Get("agent")
		if a := ns.get(agent); a == nil || a.Role != "agent" {
			return "", bad
		}
		var old *Node
		if op == "edit" {
			currentRole := n.Role
			if n.Dual {
				currentRole = "relay"
			}
			if n.Agent != agent || currentRole != role {
				return "", bad
			}
			if allowExit && n.Target != "" {
				return "", errors.New("请先解除该节点的出口设置")
			}
			if n.Dual && !allowExit && len(ns.bindings(n.ID)) > 0 {
				return "", errors.New("请先解除所有引用此节点的中转线路")
			}
			copy := *n
			old = &copy
		} else {
			n = &Node{ID: token(8), Agent: agent, Role: role, Rank: ns.nextRank(false)}
			s.Nodes = append(ns, n)
		}
		if allowExit {
			role = "exit"
		}
		n.Role, n.Name, n.Note, n.Dual = role, name, f.Get("note"), allowExit
		if e := n.build(f, old); e != nil {
			return "", e
		}
		if agent == "local" && number(n.In, "listen_port") == port {
			return "", errors.New("端口已用于管理面板")
		}
		if old != nil && role == "exit" {
			ns.normalizeVia(old, n.Out)
			for _, x := range ns.bindings(n.ID) {
				if source(x, n) == "" {
					return "", errors.New("请先解除出口绑定再切换地址族")
				}
			}
		}
	default:
		return "", bad
	}
	return "", nil
}

// Prior releases stored both fields for a one-field override. Resolve them
// against the old destination before replacing it, without mutating live maps.
func (ns Nodes) normalizeVia(dest *Node, next M) {
	if str(dest.Out, "server") == str(next, "server") && number(dest.Out, "server_port") == number(next, "server_port") {
		return
	}
	for _, entry := range ns.bindings(dest.ID) {
		v := entry.Via
		if len(v) < 2 {
			continue
		}
		var overrides = M{}
		if h := str(v, "server"); h != "" && h != str(dest.Out, "server") {
			overrides["server"] = h
		}
		if p := number(v, "server_port"); p > 0 && p != number(dest.Out, "server_port") {
			overrides["server_port"] = p
		}
		entry.Via = nil
		if len(overrides) > 0 {
			entry.Via = overrides
		}
	}
}

// Save layout and ranks atomically; reject stale/incomplete tab lists.
func (s *State) orderTabs(f url.Values) error {
	var rows [][]string
	bad := errors.New("分组布局已变化，请刷新后重试")
	if json.Unmarshal([]byte(f.Get("rows")), &rows) != nil || len(rows) < 1 || len(rows) > 64 {
		return bad
	}
	servers := map[string]*Node{}
	for _, n := range s.Nodes {
		if n.Role == "agent" {
			servers[n.ID] = n
		}
	}
	layout := &TabLayout{URL: -1, Rows: []int{}}
	rank := 0
	for i, row := range rows {
		if row == nil {
			return bad
		}
		if i < len(rows)-1 {
			layout.Rows = append(layout.Rows, len(row))
		}
		for _, id := range row {
			if id == "url" && layout.URL < 0 {
				layout.URL = rank
				continue
			}
			n := servers[id]
			if n == nil {
				return bad
			}
			delete(servers, id)
			n.Rank = ptr(rank)
			rank++
		}
	}
	if layout.URL < 0 || len(servers) != 0 {
		return bad
	}
	s.Prefs.Tabs = layout
	return nil
}
func (s *State) removeTab(id string) {
	pos := 0
	for _, n := range s.Nodes.ordered() {
		if n.ID == id {
			break
		}
		if n.Role == "agent" {
			pos++
		}
	}
	l := *s.Prefs.Tabs
	l.Rows = slices.Clone(l.Rows)
	if pos < l.URL {
		l.URL--
	} else {
		pos++
	}
	for i, count := range l.Rows {
		if pos < count {
			l.Rows[i]--
			break
		}
		pos -= count
	}
	s.Prefs.Tabs = &l
}
