package main

import (
	"context"
	"encoding/json"
	"github.com/ElanVoxx/SingGather/internal/engine"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func testServer(t *testing.T) *server {
	t.Helper()
	db, e := openDB(filepath.Join(t.TempDir(), "data.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { db.Close() })
	s := blank()
	s.Password = password("test-password", "demo")
	if e = s.save(db); e != nil {
		t.Fatal(e)
	}
	return newServer(db, s, 8090)
}
func values(args ...string) url.Values {
	v := url.Values{}
	for i := 0; i < len(args); i += 2 {
		v.Set(args[i], args[i+1])
	}
	return v
}
func TestCloneAndReload(t *testing.T) {
	s := testServer(t)
	change := func(f url.Values) {
		t.Helper()
		if _, e := s.mutate(f); e != nil {
			t.Fatal(e)
		}
	}
	change(values("op", "local"))
	change(values("op", "line", "role", "relay", "agent", "local", "port", "11000", "ip", "192.0.2.1", "kind", "vless", "name", "entry", "sni", "example.org"))
	original := s.Nodes[1]
	link := original.share()
	change(values("op", "url", "url", "socks5://example.org:1080#Demo"))
	dest := s.Nodes[2]
	clone := values("op", "route", "mode", "clone", "target", dest.ID, "id", original.ID, "clone_port", "11001", "clone_name", "relay", "inherit", "on")
	change(clone)
	clone.Set("clone_name", "duplicate")
	if _, e := s.mutate(clone); e == nil {
		t.Fatal("accepted duplicate")
	}
	reloaded, e := load(s.db)
	if e != nil || len(reloaded.Nodes) != 4 {
		t.Fatal(e)
	}
	if reloaded.Nodes[1].share() != link || reloaded.Nodes[1].Target != "" || reloaded.Nodes[3].Target != dest.ID {
		t.Fatal("direct entry changed")
	}
	if reloaded.Nodes[1].Out["uuid"] != reloaded.Nodes[3].Out["uuid"] {
		t.Fatal("inherit failed")
	}
	data, e := reloaded.Nodes.config(reloaded.Nodes[0], true, true)
	if e != nil {
		t.Fatal(e)
	}
	if data.Config["inbounds"].([]M)[0]["listen"] != "0.0.0.0" {
		t.Fatal("wildcard")
	}
	if len(sub(data.Config, "route")["rules"].([]M)) != 1 {
		t.Fatal("routing")
	}
}
func TestAccess(t *testing.T) {
	s := testServer(t)
	h := s.handler()
	call := func(path string, f url.Values, cookie *http.Cookie) *httptest.ResponseRecorder {
		method := "GET"
		if f != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, path, strings.NewReader(f.Encode()))
		if cookie != nil {
			req.AddCookie(cookie)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if call("/api/panel", nil, nil).Code != 401 {
		t.Fatal("admin required")
	}
	w := call("/api/session", nil, nil)
	var d M
	json.Unmarshal(w.Body.Bytes(), &d)
	old := w.Result().Cookies()[0]
	w = call("/api/login", values("csrf", str(d, "csrf"), "password", "test-password"), old)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	cookie := w.Result().Cookies()[0]
	if !cookie.Secure || !cookie.HttpOnly {
		t.Fatal("cookie protections missing")
	}
	if call("/api/change", values("op", "local"), cookie).Code != 403 {
		t.Fatal("csrf")
	}
	if call("/api/panel", nil, old).Code != 401 {
		t.Fatal("session rotation")
	}
	if call("/api/panel", nil, cookie).Code != 200 {
		t.Fatal("login")
	}
}
func TestRemoteNotify(t *testing.T) {
	s := testServer(t)
	secret := randomKey()
	s.Nodes = Nodes{&Node{ID: "a", Hash: hash(secret), Role: "agent", Name: "A"}}
	ts := httptest.NewServer(s.handler())
	defer ts.Close()
	c, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/agent/ws", http.Header{"Authorization": {secret}})
	if e != nil {
		t.Fatal(e)
	}
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(4 * time.Second))
	if e = c.WriteMessage(websocket.TextMessage, []byte("push=1&direct_resolver=1&wildcard_listen=1")); e != nil {
		t.Fatal(e)
	}
	var d Desired
	if e = c.ReadJSON(&d); e != nil || d.Rev == "" {
		t.Fatal(e)
	}
	c.SetPingHandler(func(msg string) error {
		if msg != "sync" {
			t.Errorf("unexpected signal")
		}
		return c.WriteMessage(websocket.TextMessage, []byte("push=1&direct_resolver=1&wildcard_listen=1"))
	})
	s.mu.Lock()
	_, e = s.mutate(values("op", "control", "id", "a", "cmd", "pause"))
	s.mu.Unlock()
	if e != nil {
		t.Fatal(e)
	}
	if e = c.ReadJSON(&d); e != nil || !d.Paused {
		t.Fatal("not notified", e)
	}
}
func TestRealLocal(t *testing.T) {
	bin, e := exec.LookPath("sing-box")
	if e != nil {
		t.Skip("requires sing-box")
	}
	s := testServer(t)
	s.Nodes = Nodes{&Node{ID: "local", Role: "agent", Name: "local"}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	dir := t.TempDir()
	steps := 0
	err := engine.RunLocal(ctx, dir, bin, s.wake, func(f url.Values) []byte {
		b, delay := s.heartbeat("local", f)
		if delay != 0 {
			steps++
			switch steps {
			case 1:
				s.mutate(values("op", "control", "id", "local", "cmd", "pause"))
			case 2:
				if f.Get("core_state") != "paused" {
					t.Error("not paused")
				}
				s.mutate(values("op", "control", "id", "local", "cmd", "resume"))
			case 3:
				cancel()
			}
			return []byte("{}")
		}
		return b
	})
	if err != nil || steps != 3 {
		t.Fatal(err, steps)
	}
	if _, err = os.Stat(filepath.Join(dir, "live.json")); err != nil {
		t.Fatal(err)
	}
}
func TestRealRules(t *testing.T) {
	if _, e := exec.LookPath("sing-box"); e != nil {
		t.Skip("requires sing-box")
	}
	s := testServer(t)
	f := values("slug", "sample", "domains", "example.org\n192.0.2.1\n2001:db8::/48", "public", "on")
	if e := s.editRule(context.Background(), f); e != nil {
		t.Fatal(e)
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, httptest.NewRequest("GET", "/share/sample.srs", nil))
	if w.Code != 200 || !strings.HasPrefix(w.Body.String(), "SRS") {
		t.Fatal(w.Code)
	}
	f.Set("revision", s.Rules["sample"].Revision)
	f.Set("delete", "1")
	if e := s.editRule(context.Background(), f); e != nil {
		t.Fatal(e)
	}
	r, e := load(s.db)
	if e != nil || len(r.Rules) != 0 {
		t.Fatal(e)
	}
}

func TestNewExitsWithoutFormID(t *testing.T) {
	s := testServer(t)
	s.Nodes = Nodes{&Node{ID: "a", Role: "agent", Name: "A"}, &Node{ID: "b", Role: "agent", Name: "B"}}
	add := func(args ...string) *Node {
		t.Helper()
		if _, err := s.mutate(values(args...)); err != nil {
			t.Fatal(err)
		}
		return s.Nodes[len(s.Nodes)-1]
	}
	entry := add("op", "line", "agent", "a", "role", "relay", "name", "Direct", "ip", "192.0.2.1", "port", "443", "kind", "vless", "sni", "example.org")
	add("op", "line", "agent", "b", "role", "exit", "name", "Exit", "ip", "192.0.2.2", "port", "8443", "kind", "shadowsocks")
	dual := add("op", "line", "agent", "b", "role", "relay", "allow_exit", "on", "name", "Dual", "ip", "2001:db8::1", "port", "9443", "kind", "shadowsocks")
	if len(s.Nodes.bindings("")) != 0 || !dual.Dual {
		t.Fatal("invalid binding")
	}
	add("op", "route", "mode", "replace", "id", entry.ID, "target", dual.ID, "source", "2001:db8::2")
	if _, err := s.mutate(values("op", "edit", "id", dual.ID, "agent", "b", "role", "relay", "allow_exit", "on", "name", "Dual", "ip", "192.0.2.3", "port", "9443", "kind", "shadowsocks")); err == nil {
		t.Fatal("bound exit changed family")
	}
}

func TestDefaultNodeNameAndImportedOrder(t *testing.T) {
	s := testServer(t)
	s.Nodes = Nodes{&Node{ID: "a", Role: "agent", Name: "West"}}
	add := func(f url.Values) *Node {
		t.Helper()
		if _, err := s.mutate(f); err != nil {
			t.Fatal(err)
		}
		return s.Nodes[len(s.Nodes)-1]
	}
	line := values("op", "line", "agent", "a", "port", "12000", "role", "relay", "kind", "vless", "ip", "192.0.2.1", "sni", "example.org")
	if n := add(line); n.Name != "West" {
		t.Fatal(n.Name)
	}
	line.Set("name", "West")
	line.Set("port", "12001")
	if _, err := s.mutate(line); err == nil {
		t.Fatal("duplicate node accepted")
	}
	line.Set("name", "Custom")
	add(line)
	a := add(values("op", "url", "url", "socks5://a.example.org:1080#A"))
	b := add(values("op", "url", "url", "socks5://b.example.org:1080#B"))
	check := func(want string) {
		t.Helper()
		db, err := load(s.db)
		if err != nil {
			t.Fatal(err)
		}
		var names string
		for _, n := range db.Nodes.ordered() {
			if n.Role == "exit" && n.Agent == "" {
				names += n.Name
			}
		}
		if names != want {
			t.Fatalf("order %q, want %q", names, want)
		}
	}
	check("AB")
	add(url.Values{"op": {"order"}, "group": {"nodes"}, "id": {b.ID, a.ID}})
	add(values("op", "url", "url", "socks5://c.example.org:1080#C"))
	check("BAC")
	add(values("op", "edit_url", "id", a.ID, "name", "D"))
	check("BDC")
}

func TestAppendServers(t *testing.T) {
	s := testServer(t)
	add := func(f url.Values) string {
		t.Helper()
		if _, e := s.mutate(f); e != nil {
			t.Fatal(e)
		}
		return s.Nodes[len(s.Nodes)-1].ID
	}
	a := add(values("op", "agent", "name", "A", "panel", "https://panel.example.org"))
	b := add(values("op", "agent", "name", "B", "panel", "https://panel.example.org"))
	if s.Nodes.ordered()[0].ID != a {
		t.Fatal("new server prepended")
	}
	add(url.Values{"op": {"order"}, "group": {"servers"}, "id": {b, a}})
	add(values("op", "local"))
	c := add(values("op", "agent", "name", "C", "panel", "https://panel.example.org"))
	saved, e := load(s.db)
	if e != nil {
		t.Fatal(e)
	}
	order := saved.Nodes.ordered()
	for i, id := range []string{b, a, "local", c} {
		if order[i].ID != id {
			t.Fatal("order after reload", i)
		}
	}
}
func TestConfigCopies(t *testing.T) {
	s := testServer(t)
	if !s.Prefs.Secure {
		t.Fatal("new install must use secure cookies")
	}
	if _, e := s.mutate(values("op", "local")); e != nil {
		t.Fatal(e)
	}
	if _, e := s.mutate(values("op", "line", "agent", "local", "role", "exit", "name", "test", "ip", "192.0.2.1", "port", "12001", "kind", "shadowsocks")); e != nil {
		t.Fatal(e)
	}
	s.sessions["test"] = session{csrf: "test", since: time.Now(), admin: true}
	handler := s.handler()
	call := func(f url.Values) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if f != nil {
			method = "POST"
		}
		req := httptest.NewRequest(method, "/api/config/local", strings.NewReader(f.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "sg_session", Value: "test"})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	d := s.desired(s.Nodes[0], 3)
	s.heartbeat("local", values("rev", d.Rev, "core_state", "running", "wildcard_listen", "1", "direct_resolver", "1", "applied_generation", "0"))
	secret := str(d.Config["inbounds"].([]M)[0], "password")
	w := call(nil)
	if secret == "" || w.Code != 200 || strings.Contains(w.Body.String(), secret) || !strings.Contains(w.Body.String(), "***") {
		t.Fatal("expected redacted preview")
	}
	f := values("csrf", "test", "view", "current", "rev", d.Rev, "password", "bad")
	if call(f).Code != 403 {
		t.Fatal("expected password check")
	}
	f.Set("password", "test-password")
	if _, e := s.mutate(values("op", "strategy", "id", "local", "strategy", "prefer_ipv6")); e != nil {
		t.Fatal(e)
	}
	w = call(f)
	if w.Code != 200 || !strings.Contains(w.Body.String(), secret) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("expected confirmed configuration")
	}
	f.Set("view", "target")
	if call(f).Code != 409 {
		t.Fatal("stale copy")
	}
	f.Set("rev", s.desired(s.Nodes[0], 3).Rev)
	if call(f).Code != 200 {
		t.Fatal("target copy")
	}
	f.Del("csrf")
	if call(f).Code != 403 {
		t.Fatal("csrf")
	}
}

func TestLogRetention(t *testing.T) {
	s := testServer(t)
	for i := 0; i < eventLimit+2; i++ {
		s.log(strconv.Itoa(i%2), "demo", strconv.Itoa(i), "info")
	}
	if len(s.events) != eventLimit || s.events[0]["message"] != strconv.Itoa(eventLimit+1) || s.events[eventLimit-1]["message"] != "2" {
		t.Fatal("incorrect retention")
	}
	if len(newServer(s.db, s.State, s.port).events) != 0 {
		t.Fatal("events should not persist")
	}
}
