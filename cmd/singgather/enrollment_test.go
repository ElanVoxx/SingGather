package main

import (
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
	res, err := ts.Client().PostForm(ts.URL+"/install", values("code", match[1]))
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
	cmd := exec.Command("/tests/sg-agent-linux-amd64")
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "PANEL="+ts.URL, "TOKEN="+string(secret), "SSL_CERT_FILE="+ca)
	cmd.Stderr = os.Stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Signal(syscall.SIGTERM); cmd.Wait() }()
	wait := func(state string, limit time.Duration) {
		t.Helper()
		end := time.Now().Add(limit)
		for time.Now().Before(end) {
			s.mu.Lock()
			r := s.reports[id]
			ok := r != nil && r.State == state && r.Status == "已同步"
			s.mu.Unlock()
			if ok {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("no confirmation: %s", state)
	}
	wait("running", 12*time.Second)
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
	raw, err := os.ReadFile(filepath.Join(work, "live.json"))
	var cfg struct {
		Inbounds []M `json:"inbounds"`
	}
	if err != nil || json.Unmarshal(raw, &cfg) != nil || len(cfg.Inbounds) != 1 || cfg.Inbounds[0]["listen"] != "0.0.0.0" {
		t.Fatal("listener not applied")
	}
	change("op", "control", "id", id, "cmd", "pause")
	wait("paused", 8*time.Second)
	change("op", "control", "id", id, "cmd", "resume")
	wait("running", 8*time.Second)
}
