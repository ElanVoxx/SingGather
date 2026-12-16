package main

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"testing"
	"time"
)

// Only the isolated release container mounts the just-built Linux binary.
func TestNativeEnrollment(t *testing.T) {
	if os.Getenv("SG_DISPOSABLE_TEST") != "yes" {
		t.Skip("requires isolated release container")
	}
	s := testServer(t)
	ts := httptest.NewTLSServer(s.handler())
	defer ts.Close()
	result, err := s.mutate(values("op", "agent", "name", "Remote", "panel", ts.URL))
	if err != nil {
		t.Fatal(err)
	}
	match := regexp.MustCompile(`code=([a-zA-Z0-9_-]{43})`).FindStringSubmatch(str(result, "command"))
	if len(match) != 2 {
		t.Fatal("enrollment command")
	}
	res, err := ts.Client().PostForm(ts.URL+"/install", values("server", str(result, "server_id"), "code", match[1]))
	if err != nil {
		t.Fatal(err)
	}
	secret, err := io.ReadAll(res.Body)
	res.Body.Close()
	if err != nil || res.StatusCode != 200 || len(secret) != 43 {
		t.Fatal("ticket exchange", res.StatusCode)
	}
	id := s.Nodes[0].ID
	work := t.TempDir()
	ca := filepath.Join(work, "ca.crt")
	if err = os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	start := func(folder, serverID string, token []byte) func() {
		t.Helper()
		cmd := exec.Command("/tests/sg-agent-linux-amd64")
		cmd.Dir = folder
		cmd.Env = append(os.Environ(), "PANEL="+ts.URL, "TOKEN="+string(token), "SG_SERVER_ID="+serverID, "SSL_CERT_FILE="+ca)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		return func() {
			if cmd.ProcessState == nil {
				cmd.Process.Signal(syscall.SIGTERM)
				cmd.Wait()
			}
		}
	}
	stop := start(work, id, secret)
	defer stop()
	waitFor := func(id, state string, limit time.Duration) {
		t.Helper()
		end := time.Now().Add(limit)
		for time.Now().Before(end) {
			s.mu.Lock()
			r := s.reports[id]
			ok := r != nil && r.State == state && r.Status == "已同步" && s.Nodes.get(id).PendingHash == ""
			s.mu.Unlock()
			if ok {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("no confirmation: %s", state)
	}
	wait := func(state string, limit time.Duration) { waitFor(id, state, limit) }
	wait("running", 12*time.Second)
	// A second independent Agent must stay usable across the first one's replacement.
	other := issueForTest(t, s, "Other", "")
	res2, err := ts.Client().PostForm(ts.URL+"/install", values("server", other.id, "code", other.code))
	if err != nil {
		t.Fatal(err)
	}
	secret2, err := io.ReadAll(res2.Body)
	res2.Body.Close()
	if err != nil || len(secret2) != 43 {
		t.Fatal("second enrollment")
	}
	stopOther := start(t.TempDir(), other.id, secret2)
	defer stopOther()
	waitFor(other.id, "running", 12*time.Second)
	change := func(args ...string) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		if _, e := s.mutate(values(args...)); e != nil {
			t.Fatal(e)
		}
	}
	change("op", "line", "agent", id, "name", "nat-test", "role", "exit", "kind", "shadowsocks", "ip", "192.0.2.33", "port", "24123")
	wait("running", 8*time.Second)
	change("op", "line", "agent", id, "name", "direct-test", "role", "relay", "kind", "vless", "ip", "192.0.2.33", "port", "24124", "sni", "example.org")
	wait("running", 8*time.Second)
	raw, err := os.ReadFile(filepath.Join(work, "live.json"))
	var cfg struct {
		Inbounds []M `json:"inbounds"`
	}
	if err != nil || json.Unmarshal(raw, &cfg) != nil || len(cfg.Inbounds) != 2 || cfg.Inbounds[0]["listen"] != "0.0.0.0" {
		t.Fatal("listener not applied")
	}
	change("op", "control", "id", id, "cmd", "pause")
	wait("paused", 8*time.Second)
	change("op", "control", "id", id, "cmd", "resume")
	wait("running", 8*time.Second)

	// Emulate a VPS reinstall: no local files or credentials survive on the new host.
	stop()
	s.mu.Lock()
	issued, e := s.mutate(values("op", "reissue", "id", id, "panel", ts.URL, "replace_online", "on"))
	oldValid := s.agent(hash(string(secret))) != nil
	s.mu.Unlock()
	ticket := regexp.MustCompile(`code=([a-zA-Z0-9_-]{43})`).FindStringSubmatch(str(issued, "command"))
	if e != nil || !oldValid || len(ticket) != 2 || ticket[1] == match[1] {
		t.Fatal("reissue failed or revoked too early")
	}
	exchange := func(status int) []byte {
		t.Helper()
		r, e := ts.Client().PostForm(ts.URL+"/install", values("server", id, "code", ticket[1]))
		if e != nil {
			t.Fatal(e)
		}
		defer r.Body.Close()
		b, e := io.ReadAll(r.Body)
		if e != nil || r.StatusCode != status {
			t.Fatalf("exchange status %d", r.StatusCode)
		}
		return b
	}
	replacement := exchange(200)
	exchange(403)
	if len(replacement) != 43 || bytes.Equal(secret, replacement) {
		t.Fatal("replacement token")
	}
	fresh := t.TempDir()
	stopFresh := start(fresh, id, replacement)
	defer stopFresh()
	wait("running", 12*time.Second)
	if b, delay := s.heartbeat(hash(string(secret)), values()); b != nil || delay != 0 {
		t.Fatal("old agent still authorized")
	}
	restored, e := os.ReadFile(filepath.Join(fresh, "live.json"))
	if e != nil || !bytes.Equal(raw, restored) {
		t.Fatal("reinstalled Agent did not recover identical configuration")
	}
	change("op", "control", "id", other.id, "cmd", "pause")
	waitFor(other.id, "paused", 8*time.Second)
	wait("running", 8*time.Second)
	t.Log("PASS second Agent kept its binding and acknowledged a targeted command")
	t.Log("PASS fresh Agent synchronized original server; old token and reused ticket rejected")
}
