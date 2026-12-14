package main

import (
	"encoding/json"
	"github.com/gorilla/websocket"
	"net/url"
	"reflect"
	"testing"
	"time"
)

func TestRouteOverridesFollowDestination(t *testing.T) {
	for _, tc := range []struct {
		name, host, port, want string
		wantPort               int
	}{{"port only", "first.example.org", "2080", "second.example.org", 2080}, {"host only", "192.0.2.10", "1080", "192.0.2.10", 1081}, {"both", "192.0.2.10", "2080", "192.0.2.10", 2080}, {"neither", "first.example.org", "1080", "second.example.org", 1081}} {
		t.Run(tc.name, func(t *testing.T) {
			s := testServer(t)
			add := func(f url.Values) *Node {
				t.Helper()
				if _, e := s.mutate(f); e != nil {
					t.Fatal(e)
				}
				return s.Nodes[len(s.Nodes)-1]
			}
			add(values("op", "local"))
			entry := add(values("op", "line", "agent", "local", "role", "relay", "name", "Node", "ip", "192.0.2.10", "port", "32101", "kind", "vless", "sni", "example.org"))
			dest := add(values("op", "url", "url", "socks5://first.example.org:1080#exit"))
			add(values("op", "route", "mode", "replace", "id", entry.ID, "target", dest.ID, "exit_host", tc.host, "exit_port", tc.port))
			if tc.name == "port only" {
				s.Nodes.get(entry.ID).Via = M{"server": tc.host, "server_port": 2080}
			}
			add(values("op", "edit_url", "id", dest.ID, "name", "exit", "url", "socks5://second.example.org:1081#exit"))
			db, err := load(s.db)
			if err != nil {
				t.Fatal(err)
			}
			d, err := db.Nodes.config(db.Nodes[0], true, true)
			if err != nil {
				t.Fatal(err)
			}
			o := d.Config["outbounds"].([]M)[1]
			if str(o, "server") != tc.want || number(o, "server_port") != tc.wantPort {
				t.Fatal(o)
			}
		})
	}
}
func TestOfflineAndIncrementalUpdates(t *testing.T) {
	s := testServer(t)
	add := func(f url.Values) *Node {
		t.Helper()
		if _, e := s.mutate(f); e != nil {
			t.Fatal(e)
		}
		return s.Nodes[len(s.Nodes)-1]
	}
	a := add(values("op", "agent", "name", "A", "panel", "https://example.org"))
	b := add(values("op", "agent", "name", "B", "panel", "https://example.org"))
	c := add(values("op", "agent", "name", "C", "panel", "https://example.org"))
	s.reports[a.ID] = &report{At: time.Now().Add(-time.Hour), Core: M{"state": "running"}, Status: "已同步"}
	m := s.status(false)
	if m["states"].(M)[a.ID] != "离线" || m["cores"].(M)[a.ID] != nil {
		t.Fatal("stale runtime")
	}
	dest := add(values("op", "line", "agent", b.ID, "role", "exit", "port", "8888", "ip", "192.0.2.8", "kind", ss, "name", "exit"))
	entry := add(values("op", "line", "agent", a.ID, "role", "relay", "port", "443", "ip", "192.0.2.7", "kind", "vless", "name", "entry", "sni", "example.org"))
	add(values("op", "route", "mode", "replace", "id", entry.ID, "target", dest.ID, "source", "192.0.2.7"))
	// Keep a pending batch open to inspect recipients without starting a timer.
	s.hub.peers = map[*websocket.Conn]string{nil: c.ID}
	s.hub.pending = map[string]bool{}
	count := func() int {
		var x int
		if e := s.db.QueryRow("SELECT total_changes()").Scan(&x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	base := count()
	rev := s.revision
	add(values("op", "rename", "id", a.ID, "name", "new"))
	if count() != base+1 || len(s.hub.pending) != 0 || s.revision == rev {
		t.Fatal("rename rewrote or notified unrelated records")
	}
	add(values("op", "edit", "id", entry.ID, "agent", a.ID, "role", "relay", "name", "entry", "port", "443", "ip", "192.0.2.7", "kind", "vless", "sni", "example.org", "note", "test"))
	if count() != base+2 || len(s.hub.pending) != 0 {
		t.Fatal("note update")
	}
	add(url.Values{"op": {"order"}, "group": {"servers"}, "id": {b.ID, a.ID}})
	if len(s.hub.pending) != 0 {
		t.Fatal("sort pushed configuration")
	}
	add(values("op", "edit", "id", dest.ID, "agent", b.ID, "role", "exit", "name", "exit", "port", "8889", "ip", "192.0.2.8", "kind", ss))
	if !reflect.DeepEqual(s.hub.pending, map[string]bool{a.ID: true, b.ID: true}) {
		t.Fatalf("wrong recipients %v", s.hub.pending)
	}
	if len(s.wake) > 0 {
		t.Fatal("unrelated local wakeup")
	}
}

func TestAllowExitLifecycle(t *testing.T) {
	s := testServer(t)
	add := func(f url.Values) *Node {
		t.Helper()
		if _, err := s.mutate(f); err != nil {
			t.Fatal(err)
		}
		return s.Nodes[len(s.Nodes)-1]
	}
	a := add(values("op", "agent", "panel", "https://example.org", "name", "A"))
	b := add(values("op", "agent", "panel", "https://example.org", "name", "B"))
	f := values("op", "line", "agent", b.ID, "name", "endpoint", "kind", ss, "role", "relay", "port", "24440", "ip", "2001:db8::10")
	n := add(f)
	link := n.share()
	f.Set("op", "edit")
	f.Set("id", n.ID)
	f.Set("allow_exit", "on")
	add(f)
	item := func() M {
		for _, v := range s.status(true)["nodes"].([]M) {
			if v["id"] == n.ID {
				return v
			}
		}
		t.Fatal("missing node")
		return nil
	}
	if x := item(); x["role"] != "relay" || x["allow_exit"] != true || x["link"] != link {
		t.Fatal("enable changed direct link")
	}
	route := func(id, target string) url.Values {
		return values("op", "route", "mode", "replace", "id", id, "target", target, "source", "2001:db8::22")
	}
	var lines []string
	for _, port := range []string{"24441", "24442"} {
		e := add(values("op", "line", "agent", a.ID, "role", "relay", "kind", ss, "ip", "2001:db8::22", "port", port, "name", port))
		lines = append(lines, e.ID)
		add(route(e.ID, n.ID))
	}
	if _, ok := s.status(false)["nodes"]; ok {
		t.Fatal("heartbeat should not include node records")
	}
	if x := item(); x["bound"] != true || x["link"] != nil {
		t.Fatal("exposed bound link")
	}
	db, err := load(s.db)
	if err != nil || !db.Nodes.get(n.ID).Dual || len(db.Nodes.bindings(n.ID)) != 2 {
		t.Fatal("reload")
	}
	f.Del("allow_exit")
	if _, err = s.mutate(f); err == nil {
		t.Fatal("disabled while bound")
	}
	add(route(lines[0], ""))
	if item()["link"] != nil {
		t.Fatal("resumed too early")
	}
	add(route(lines[1], ""))
	if item()["link"] != link {
		t.Fatal("link not restored")
	}
	add(f)
	if _, err = s.mutate(route(lines[0], n.ID)); err == nil {
		t.Fatal("unselected node accepted")
	}
	f.Set("allow_exit", "on")
	f.Set("ip", "192.0.2.4")
	if _, err = s.mutate(f); err == nil {
		t.Fatal("IPv4 allowed")
	}
	f.Set("kind", "vless")
	f.Set("sni", "example.org")
	if _, err = s.mutate(f); err == nil {
		t.Fatal("VLESS allowed")
	}
}

func TestTabLayout(t *testing.T) {
	s := testServer(t)
	add := func(name string) string {
		t.Helper()
		if _, err := s.mutate(values("op", "agent", "panel", "https://example.org", "name", name)); err != nil {
			t.Fatal(err)
		}
		return s.Nodes[len(s.Nodes)-1].ID
	}
	a, b, c := add("A"), add("B"), add("C")
	order := func(rows ...[]string) error {
		raw, _ := json.Marshal(rows)
		_, err := s.mutate(values("op", "order", "group", "tabs", "rows", string(raw)))
		return err
	}
	if err := order([]string{c, "url"}, []string{a, b}); err != nil {
		t.Fatal(err)
	}
	if err := order([]string{c}, []string{"url", a, b}, []string{}); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{{a, b, c}, {a, b, c, "url", "url"}, {a, b, "url"}, {a, b, b, "url"}, {a, b, c, "url", "unknown"}} {
		if order(ids) == nil {
			t.Fatal("accepted invalid tab layout")
		}
	}
	if err := s.preferences(values("idle", "15", "hours", "4", "attempts", "10")); err != nil {
		t.Fatal(err)
	}
	check := func(want []string, urlIndex int, rows []int) {
		t.Helper()
		state, e := load(s.db)
		if e != nil {
			t.Fatal(e)
		}
		l := state.Prefs.Tabs
		if l == nil || l.URL != urlIndex || !reflect.DeepEqual(l.Rows, rows) {
			t.Fatal(l)
		}
		var got []string
		for _, n := range state.Nodes.ordered() {
			got = append(got, n.ID)
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatal(got)
		}
		if e = s.snapshot().check(s.port); e != nil {
			t.Fatal(e)
		}
	}
	check([]string{c, a, b}, 1, []int{1, 3})
	if _, err := s.mutate(values("op", "delete", "id", c)); err != nil {
		t.Fatal(err)
	}
	d := add("D")
	check([]string{a, b, d}, 0, []int{0, 3})
	if _, err := s.mutate(values("op", "delete", "id", b)); err != nil {
		t.Fatal(err)
	}
	check([]string{a, d}, 0, []int{0, 2})
}
