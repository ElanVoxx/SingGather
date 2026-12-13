package main

import (
	"encoding/base64"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDirectURL(t *testing.T) {
	s := testServer(t)
	s.Nodes = Nodes{&Node{ID: "a", Name: "A", Role: "agent"}}
	add := func(f url.Values) *Node {
		t.Helper()
		if _, err := s.mutate(f); err != nil {
			t.Fatal(err)
		}
		return s.Nodes[len(s.Nodes)-1]
	}
	entry := add(values("op", "line", "agent", "a", "name", "direct", "ip", "192.0.2.1", "port", "8443", "role", "relay", "kind", "vless", "sni", "example.org"))
	rev := s.desired(s.Nodes[0], 3).Rev
	for _, link := range []string{"socks5://test:p%40ss%2Fword@[2001:db8::1]:1080#first", "ss://" + aes + ":" + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("x", 16))) + "@example.org:443#second"} {
		n := add(values("op", "url", "url", link, "direct_url", "on"))
		if !n.DirectURL {
			t.Fatal("flag missing")
		}
		rows := s.status(true)["nodes"].([]M)
		var exported string
		for _, row := range rows {
			if row["id"] == n.ID {
				exported = str(row, "link")
			}
		}
		out, label, e := external(exported)
		if e != nil || !reflect.DeepEqual(out, n.Out) || label != n.Name {
			t.Fatal("link mismatch")
		}
		route := values("op", "route", "mode", "replace", "id", entry.ID, "target", n.ID)
		if _, err := s.mutate(route); err == nil {
			t.Fatal("direct URL selectable")
		}
		if s.desired(s.Nodes[0], 3).Rev != rev {
			t.Fatal("direct URL changed managed config")
		}
		saved, err := load(s.db)
		if err != nil || !saved.Nodes.get(n.ID).DirectURL {
			t.Fatal("lost direct URL")
		}
		add(values("op", "edit_url", "id", n.ID))
		add(route)
		if _, err := s.mutate(values("op", "edit_url", "id", n.ID, "direct_url", "on")); err == nil {
			t.Fatal("bound URL changed")
		}
		route.Set("target", "")
		add(route)
	}
}
func TestChartsAfterRestart(t *testing.T) {
	s := testServer(t)
	s.Nodes = Nodes{&Node{ID: "a", Role: "agent", Name: "A"}}
	for _, f := range []url.Values{values("op", "url", "url", "socks5://example.org:1080#exit"), values("op", "line", "agent", "a", "name", "relay", "port", "8001", "ip", "192.0.2.1", "role", "relay", "kind", "vless", "sni", "example.org")} {
		if _, err := s.mutate(f); err != nil {
			t.Fatal(err)
		}
	}
	key := s.Nodes[1].ID
	if _, err := s.mutate(values("op", "route", "id", s.Nodes[2].ID, "mode", "replace", "target", key)); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	r := &report{Latency: map[string][][2]int64{}}
	r.track(s.desired(s.Nodes[0], 3))
	s.reports["a"] = r
	original := meter.history
	defer func() { meter.history = original }()
	meter.history = nil
	for i := int64(0); i < 60; i++ {
		meter.history = append(meter.history, [3]int64{i, i, now - 177 + i*3})
	}
	for i := int64(0); i < 12; i++ {
		r.Latency[key] = append(r.Latency[key], [2]int64{now - 3300 + i*300, i + 1})
	}
	s.saveCharts()
	meter.history = nil
	var raw string
	if err := s.db.QueryRow("SELECT data FROM chart_cache").Scan(&raw); err != nil || strings.Contains(raw, "example.org") {
		t.Fatal("cache contents")
	}
	fresh := newServer(s.db, s.State, 8090)
	fresh.restoreCharts()
	if len(meter.history) != 60 || len(fresh.reports["a"].Latency[key]) != 12 {
		t.Fatal("missing samples")
	}
	status := fresh.status(false)
	if status["states"].(M)["a"] != "离线" || len(status["seen"].(M)) != 0 {
		t.Fatal("phantom heartbeat")
	}
	if len(networkTail(meter.history, now+181)) != 0 || len(recent(r.Latency[key], now+7201)) != 0 {
		t.Fatal("expired data")
	}
	if _, err := fresh.mutate(values("op", "edit_url", "id", key, "url", "socks5://other.example.org:1080#exit")); err != nil {
		t.Fatal(err)
	}
	if len(fresh.reports["a"].Latency) != 0 {
		t.Fatal("old graph retained")
	}
	b, _ := json.Marshal(fresh.status(false))
	if strings.Contains(string(b), "example.org") {
		t.Fatal("endpoint leak")
	}
}
