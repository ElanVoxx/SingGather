package main

import (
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
