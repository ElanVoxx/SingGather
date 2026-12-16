package main

import (
	"encoding/json"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

type testCommand struct{ id, code string }

func issueForTest(t *testing.T, s *server, name, id string) testCommand {
	t.Helper()
	f := values("op", "agent", "panel", "https://example.org", "name", name)
	if id != "" {
		f.Set("id", id)
		f.Set("op", "reissue")
		f.Set("replace_online", "on")
	}
	s.mu.Lock()
	r, err := s.mutate(f)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`server=([a-f0-9]{16}) code=([A-Za-z0-9_-]{43})\)$`).FindStringSubmatch(str(r, "command"))
	if len(m) != 3 || m[1] != str(r, "server_id") || str(r, "server_name") != name || id != "" && id != m[1] {
		t.Fatal("incorrect enrollment target")
	}
	return testCommand{m[1], m[2]}
}
func exchangeForTest(h http.Handler, c testCommand) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/install", strings.NewReader(values("server", c.id, "code", c.code).Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}
func TestParallelEnrollmentIsolation(t *testing.T) {
	s := testServer(t)
	h := s.handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	a, b := issueForTest(t, s, "A", ""), issueForTest(t, s, "B", "")
	if a.code == b.code || a.id == b.id {
		t.Fatal("duplicate identity")
	}
	if exchangeForTest(h, testCommand{b.id, a.code}).Code != 403 {
		t.Fatal("cross-server code accepted")
	}
	// Race duplicate delivery of each command; exactly one per server may succeed.
	type reply struct {
		id string
		w  *httptest.ResponseRecorder
	}
	ch := make(chan reply, 32)
	for i := 0; i < 16; i++ {
		for _, c := range []testCommand{a, b} {
			go func(c testCommand) { ch <- reply{c.id, exchangeForTest(h, c)} }(c)
		}
	}
	keys := map[string]string{}
	for i := 0; i < 32; i++ {
		r := <-ch
		if r.w.Code == 403 {
			continue
		}
		if r.w.Code != 200 || r.w.Body.Len() != 43 || keys[r.id] != "" {
			t.Fatal("invalid replay behavior")
		}
		keys[r.id] = r.w.Body.String()
	}
	if len(keys) != 2 || keys[a.id] == keys[b.id] {
		t.Fatal("missing or duplicate credentials")
	}
	dial := func(key string) *websocket.Conn {
		t.Helper()
		c, _, e := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/agent/ws", http.Header{"Authorization": {key}})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	beat := func(c *websocket.Conn, ip string) {
		t.Helper()
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if e := c.WriteMessage(websocket.TextMessage, []byte(values("runtime", "go", "core_state", "starting", "push", "1", "ipv4", ip).Encode())); e != nil {
			t.Fatal(e)
		}
		var d Desired
		if e := c.ReadJSON(&d); e != nil || d.Rev == "" {
			t.Fatal("heartbeat failed", e)
		}
	}
	wrong := httptest.NewRequest("GET", "/agent/ws", nil)
	wrong.Header.Set("Authorization", keys[a.id])
	wrong.Header.Set("X-SG-Server", b.id)
	denied := httptest.NewRecorder()
	h.ServeHTTP(denied, wrong)
	if denied.Code != 403 {
		t.Fatal("wrong WSS identity accepted")
	}
	ca, cb := dial(keys[a.id]), dial(keys[b.id])
	beat(ca, "192.0.2.1")
	beat(cb, "192.0.2.2")
	s.mu.Lock()
	_, err := s.mutate(values("op", "reissue", "id", a.id, "panel", "https://example.org"))
	s.mu.Unlock()
	if err == nil {
		t.Fatal("missing online replacement confirmation")
	}
	replace := issueForTest(t, s, "A", a.id)
	r := exchangeForTest(h, replace)
	if r.Code != 200 {
		t.Fatal(r.Code)
	}
	beat(ca, "192.0.2.1")
	beat(cb, "192.0.2.2")
	fresh := dial(r.Body.String())
	beat(fresh, "192.0.2.3")
	beat(cb, "192.0.2.2")
	if d, i := s.heartbeat(hash(keys[a.id]), url.Values{}); d != nil || i != 0 {
		t.Fatal("old key not revoked")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.Nodes) != 2 || str(s.reports[a.id].IPs, "ipv4") != "192.0.2.3" || str(s.reports[b.id].IPs, "ipv4") != "192.0.2.2" || s.Nodes.get(b.id).Hash != hash(keys[b.id]) {
		t.Fatal("server identity changed")
	}
	raw, _ := json.Marshal(s.status(true))
	for _, k := range []string{a.code, b.code, keys[a.id], keys[b.id], r.Body.String(), hash(keys[b.id])} {
		if strings.Contains(string(raw), k) {
			t.Fatal("status included a secret")
		}
	}
}
func TestInterruptedEnrollment(t *testing.T) {
	s := testServer(t)
	h := s.handler()
	a := issueForTest(t, s, "A", "")
	old := exchangeForTest(h, a).Body.String()
	f := values("core_state", "starting")
	if d, _ := s.heartbeat(hash(old), f); d == nil {
		t.Fatal("initial enrollment")
	}
	issue := func() string {
		r := exchangeForTest(h, issueForTest(t, s, "A", a.id))
		if r.Code != 200 {
			t.Fatal(r.Code)
		}
		return r.Body.String()
	}
	first := issue()
	second := issue()
	if s.agent(hash(first)) != nil {
		t.Fatal("superseded candidate accepted")
	}
	if d, _ := s.heartbeat(hash(second), values()); d != nil {
		t.Fatal("invalid first heartbeat")
	}
	if s.snapshot().Nodes[0].PendingHash != "" {
		t.Fatal("export included pending binding")
	}
	state, err := load(s.db)
	if err != nil {
		t.Fatal(err)
	}
	restarted := newServer(s.db, state, 8090)
	if d, _ := restarted.heartbeat(hash(old), f); d == nil {
		t.Fatal("interrupted install revoked original Agent")
	}
	expired := state
	expired.Nodes = state.Nodes.clone()
	expired.Nodes[0].PendingUntil = time.Now().Unix() - 1
	stale := newServer(s.db, expired, 8090)
	if stale.agent(hash(second)) != nil || stale.agent(hash(old)) == nil {
		t.Fatal("expired candidate affected live binding")
	}
	if d, _ := restarted.heartbeat(hash(second), f); d == nil || restarted.agent(hash(old)) != nil {
		t.Fatal("failed to activate after restart")
	}
}
