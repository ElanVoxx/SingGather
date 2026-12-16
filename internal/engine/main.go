package engine

import (
	"context"
	"encoding/json"
	"fmt"
	release "github.com/ElanVoxx/SingGather"
	"github.com/gorilla/websocket"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

var core = "/opt/singgather/native/bin/sing-box"

const live = "live.json"
const candidate = "new.json"
const ready = "/run/sg-agent/ready"

type tail struct {
	sync.Mutex
	text string
}

func (t *tail) Write(p []byte) (int, error) {
	t.Lock()
	defer t.Unlock()
	t.text += string(p)
	if len(t.text) > 8192 {
		t.text = t.text[len(t.text)-8192:]
	}
	return os.Stderr.Write(p)
}
func (t *tail) reason() string {
	t.Lock()
	defer t.Unlock()
	for p, r := range map[string]string{"address already in use": "port_busy", "cannot assign requested address": "bad_ip", "permission denied": "permission", "unknown field": "unknown_field", "invalid key": "invalid_key", "no such host": "dns"} {
		if strings.Contains(strings.ToLower(t.text), p) {
			return r
		}
	}
	return "start"
}

type engine struct {
	dir       string
	probes    sampler
	proc      *exec.Cmd
	done      chan error
	rev       string
	gen       int
	paused    bool
	failure   string
	failedRev string
	failedGen int
	version   string
	binary    string
}

func (e *engine) stop() {
	if e.proc == nil {
		return
	}
	e.proc.Process.Signal(os.Interrupt)
	select {
	case <-e.done:
	case <-time.After(6 * time.Second):
		e.proc.Process.Kill()
		<-e.done
	}
	e.proc = nil
	e.done = nil
}
func (e *engine) start(path string) string {
	t := &tail{}
	p := exec.Command(e.binary, "run", "-c", path)
	p.Stderr = t
	p.Stdout = os.Stdout
	p.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	if err := p.Start(); err != nil {
		return "start"
	}
	done := make(chan error, 1)
	go func() { done <- p.Wait() }()
	select {
	case <-done:
		return t.reason()
	case <-time.After(time.Second):
		e.proc = p
		e.done = done
		return ""
	}
}
func write(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
func (e *engine) path(name string) string { return filepath.Join(e.dir, name) }
func (e *engine) restore() {
	_, err := os.Stat(e.path("paused"))
	e.paused = err == nil
	e.gen = -1
	data, err := os.ReadFile(e.path(live))
	if err != nil {
		return
	}
	var cfg object
	if json.Unmarshal(data, &cfg) != nil || !allowed(cfg, configShape) {
		log.Print("invalid saved config")
		return
	}
	var state struct {
		Rev  string
		Gen  int
		Hash string
	}
	meta, _ := os.ReadFile(e.path("state.json"))
	if json.Unmarshal(meta, &state) == nil && state.Hash == checksum(data) {
		e.rev = state.Rev
		e.gen = state.Gen
	}
	if !e.paused {
		e.failure = e.start(e.path(live))
		if e.failure != "" {
			e.rev = ""
		}
	}
}
func (e *engine) apply(d desired) string {
	hold := *d.Paused
	if hold && !e.paused {
		if write(e.path("paused"), nil) != nil {
			return "io"
		}
		e.stop()
		e.paused = true
	}
	if write(e.path(candidate), d.Config) != nil {
		return "io"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	check := exec.CommandContext(ctx, e.binary, "check", "-c", e.path(candidate))
	check.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	check.Stderr = os.Stderr
	if check.Run() != nil {
		return "check"
	}
	previous := e.proc != nil
	e.stop()
	fallback := func() {
		e.stop()
		if previous && e.start(e.path(live)) != "" {
			e.rev = ""
		}
	}
	if !hold {
		if why := e.start(e.path(candidate)); why != "" {
			fallback()
			return why
		}
	}
	if os.Rename(e.path(candidate), e.path(live)) != nil {
		fallback()
		return "io"
	}
	if !hold && e.paused {
		if os.Remove(e.path("paused")) != nil {
			e.stop()
			return "io"
		}
	}
	e.paused = hold
	e.rev = d.Rev
	e.gen = *d.Generation
	meta, _ := json.Marshal(map[string]any{"Rev": e.rev, "Gen": e.gen, "Hash": checksum(d.Config)})
	if write(e.path("state.json"), meta) != nil {
		log.Print("cannot persist revision")
	}
	return ""
}
func (e *engine) report() url.Values {
	state := "starting"
	if e.proc != nil {
		state = "running"
	} else if e.paused {
		state = "paused"
	} else if e.failure != "" {
		state = "failed"
	}
	f := url.Values{"core_state": {state}, "version": {e.version}, "rev": {e.rev}, "direct_resolver": {"1"}, "applied_generation": {fmt.Sprint(e.gen)}, "runtime": {"go"}, "wildcard_listen": {"1"}, "probe": {"1"}, "adaptive": {"1"}, "push": {"1"}, "agent_version": {release.Version}}
	if state == "running" && e.failure == "" {
		e.probes.dir = e.dir
		e.probes.report(f, e.rev)
	}
	if e.failure != "" {
		f.Set("error", "apply")
		f.Set("reason", e.failure)
		if e.failedRev != "" {
			f.Set("failed_rev", e.failedRev)
			f.Set("failed_generation", fmt.Sprint(e.failedGen))
		}
	}
	for k, a := range map[string]string{"ipv4": "1.1.1.1:53", "ipv6": "[2606:4700:4700::1111]:53"} {
		if c, err := net.DialTimeout("udp", a, time.Second); err == nil {
			f.Set(k, c.LocalAddr().(*net.UDPAddr).IP.String())
			c.Close()
		}
	}
	return f
}
func (e *engine) step(data []byte) bool {
	if string(data) == "{}" {
		return false
	}
	d, err := validate(data)
	if err != nil {
		log.Print(err)
		e.failure = "check"
		return false
	}
	if e.failedRev == d.Rev && e.failedGen == *d.Generation && e.paused == *d.Paused && (e.proc != nil || e.paused) {
		return false
	}
	if e.rev == d.Rev && e.gen == *d.Generation && e.paused == *d.Paused && (e.proc != nil || e.paused) {
		e.failure = ""
		e.failedRev = ""
		return false
	}
	e.failure = e.apply(d)
	if e.failure != "" {
		e.failedRev = d.Rev
		e.failedGen = *d.Generation
		log.Print("apply: ", e.failure)
		return false
	}
	e.failedRev = ""
	log.Print("configuration applied")
	return true
}
func nextHeartbeat(data []byte) time.Duration {
	switch string(data) {
	case `{"next":5}`:
		return 5 * time.Second
	case `{"next":15}`:
		return 15 * time.Second
	case `{"next":30}`:
		return 30 * time.Second
	case `{"next":45}`:
		return 45 * time.Second
	}
	return 0
}
func RunRemote() {
	u, err := url.Parse(os.Getenv("PANEL"))
	token := os.Getenv("TOKEN")
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || len(token) != 43 {
		log.Fatal("invalid enrollment")
	}
	u.Scheme = "wss"
	u.Path = "/agent/ws"
	u.RawQuery = ""
	u.Fragment = ""
	if _, err := os.Stat(core); os.IsNotExist(err) {
		core = "/opt/singboxgather/native/bin/sing-box"
	}
	v, err := exec.Command(core, "version").Output()
	if err != nil || len(strings.Fields(string(v))) < 3 {
		log.Fatal("missing sing-box")
	}
	e := engine{binary: core, version: strings.Fields(string(v))[2]}
	e.restore()
	defer e.stop()
	os.Remove(ready)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	// Retry a previously applied local configuration even when the panel is offline.
	retryAt := time.Now().Add(30 * time.Second)
	var c *stream
	defer func() {
		if c != nil {
			c.Close()
		}
	}()
	for ctx.Err() == nil {
		if e.proc == nil && !e.paused && e.failure != "" && !time.Now().Before(retryAt) {
			e.restore()
			retryAt = time.Now().Add(30 * time.Second)
		}
		wait := 10 * time.Second
		if c == nil {
			dial := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
			headers := http.Header{"Authorization": {token}}
			if id := os.Getenv("SG_SERVER_ID"); id != "" {
				headers.Set("X-SG-Server", id)
			}
			conn, response, err := dial.DialContext(ctx, u.String(), headers)
			if err != nil {
				if response != nil {
					if response.Body != nil {
						response.Body.Close()
					}
					if response.StatusCode == http.StatusForbidden {
						log.Print("WSS 403: check Agent binding, server ID and proxy authorization header")
					} else {
						log.Printf("WSS HTTP %d: check panel and /agent/ws reverse proxy", response.StatusCode)
					}
				} else {
					log.Print("WSS: ", err)
				}
			} else {
				c = watch(conn)
			}
		}
		var wake, closed <-chan struct{}
		if c != nil {
			data, err := c.exchange([]byte(e.report().Encode()))
			if delay := nextHeartbeat(data); delay > 0 && err == nil {
				wait = delay
				data = []byte("{}")
			}
			if err != nil {
				log.Print("sync: ", err)
				c.Close()
				c = nil
			} else if e.step(data) {
				continue
			} else if e.failure == "" && (e.proc != nil || e.paused) {
				if _, err := os.Stat(ready); os.IsNotExist(err) {
					if write(ready, nil) == nil {
						log.Print("sync confirmed")
					}
				}
			}
		}
		if c != nil {
			wake, closed = c.wake, c.closed
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
			continue
		case <-closed:
			c = nil
			continue
		case <-e.done:
			e.done = nil
			e.proc = nil
			e.failure = "crash"
			e.failedRev = ""
			if e.start(e.path(live)) != "" {
				retryAt = time.Now().Add(30 * time.Second)
				e.rev = ""
				log.Print("core restart failed")
			}
		case <-time.After(wait):
		}
	}
}
