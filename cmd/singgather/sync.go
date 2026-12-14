package main

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func randomKey() string {
	data := make([]byte, 32)
	rand.Read(data)
	return base64.RawURLEncoding.EncodeToString(data)
}

type ticket struct {
	digest  string
	expires time.Time
}
type report struct {
	At                         time.Time
	Interval                   int
	State, Reason, Rev, Status string
	Core, IPs, Confirmed       M
	confirmedConfig            Desired
	Latency                    map[string][][2]int64
	Endpoints                  map[string]string
}

const eventLimit = 300

func (r *report) online() bool {
	return r != nil && !r.At.IsZero() && time.Since(r.At) <= time.Duration(max(45, 2*r.Interval+10))*time.Second
}
func (s *server) log(id, name, message, level string) {
	if len(s.events) < eventLimit {
		s.events = append(s.events, nil)
	}
	copy(s.events[1:], s.events[:len(s.events)-1])
	s.events[0] = M{"server": id, "name": name, "message": message, "level": level, "at": time.Now().Unix()}
}
func (s *server) enroll(w http.ResponseWriter, r *http.Request) {
	key := hash(r.PostFormValue("code"))
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, t := range s.tickets {
		if time.Now().After(t.expires) {
			delete(s.tickets, id)
			continue
		}
		if t.digest == key && s.Nodes.get(id) != nil {
			next := s.State
			next.Nodes = s.Nodes.clone()
			secret := randomKey()
			n := next.Nodes.get(id)
			n.Hash = hash(secret)
			if s.commitNodes(next) != nil {
				w.WriteHeader(503)
				return
			}
			delete(s.tickets, id)
			delete(s.reports, id)
			s.latencyDirty = true
			s.log(id, n.Name, "Agent 已接入", "info")
			s.hub.notify(id)
			fmt.Fprint(w, secret)
			return
		}
	}
	w.WriteHeader(403)
}
func (s *server) agent(key string) *Node {
	if key == "local" {
		return s.Nodes.get("local")
	}
	for _, n := range s.Nodes {
		if n.Role == "agent" && n.ID != "local" && n.Hash == key {
			return n
		}
	}
	return nil
}
func (s *server) desired(a *Node, flags int) Desired {
	key := fmt.Sprintf("%s/%d", a.ID, flags)
	if d, ok := s.cache[key]; ok {
		return d
	}
	d, e := s.Nodes.config(a, flags&1 != 0, flags&2 != 0)
	if e != nil {
		return Desired{}
	}
	s.cache[key] = d
	return d
}
func (s *server) heartbeat(key string, f url.Values) ([]byte, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agent(key)
	if a == nil {
		return nil, 0
	}
	flags := 0
	if f.Get("wildcard_listen") == "1" {
		flags++
	}
	if f.Get("direct_resolver") == "1" {
		flags += 2
	}
	d := s.desired(a, flags)
	if d.Rev == "" {
		return nil, 0
	}
	rep := s.reports[a.ID]
	if rep == nil {
		rep = &report{Latency: map[string][][2]int64{}, Endpoints: map[string]string{}}
		s.reports[a.ID] = rep
	}
	now := time.Now()
	rep.At = now
	rep.Interval = 10
	rep.Rev = f.Get("rev")
	rep.State = f.Get("core_state")
	runtime := "旧版 · HTTP"
	if key == "local" {
		runtime = "内置"
	} else if f.Get("runtime") == "go" {
		runtime = "Go · WSS"
	}
	rep.Core = M{"version": f.Get("version"), "agent_version": f.Get("agent_version"), "runtime": runtime, "probe": f.Get("probe") == "1", "state": rep.State, "legacy_listen": flags&1 == 0, "legacy_resolver": flags&2 == 0}
	rep.IPs = M{}
	for _, k := range []string{"ipv4", "ipv6"} {
		addr := address(f.Get(k))
		if addr.IsValid() && !addr.IsLoopback() && !addr.IsLinkLocalUnicast() && addr.Is4() == (k == "ipv4") {
			rep.IPs[k] = addr.String()
		}
	}
	match := d.Rev == rep.Rev && d.Paused == (rep.State == "paused") && (rep.State == "paused" || rep.State == "running") && f.Get("applied_generation") == strconv.Itoa(d.Generation)
	state, reason := "等待应用", "目标配置已下发"
	if rep.Rev == d.Rev && (rep.State == "running" || rep.State == "paused") {
		if str(rep.Confirmed, "rev") != d.Rev {
			rep.Confirmed = masked(d)
			rep.confirmedConfig = d
		}
	}
	if f.Get("error") != "" && (f.Get("failed_rev") == "" || f.Get("failed_rev") == d.Rev && f.Get("failed_generation") == strconv.Itoa(d.Generation)) {
		state = "应用失败"
		reason = map[string]string{"port_busy": "端口已被占用", "bad_ip": "监听 IP 不可用", "check": "核心校验失败", "permission": "权限不足", "crash": "核心异常退出", "invalid_key": "密钥格式错误", "dns": "域名解析失败"}[f.Get("reason")]
		if reason == "" {
			reason = "核心未确认配置，请检查服务日志"
		}
		if rep.State == "running" && rep.Rev != d.Rev {
			reason += "，仍在运行之前的配置"
		}
	} else if match {
		state = "已同步"
		reason = "Agent 已确认配置"
	}
	if state != rep.Status || reason != rep.Reason {
		level := "info"
		if state == "应用失败" {
			level = "error"
		}
		s.log(a.ID, a.Name, state+" · "+d.Rev[:10]+" · "+reason, level)
	}
	rep.Status, rep.Reason = state, reason
	if match && f.Get("error") == "" {
		if rep.State == "running" {
			if rep.sample(d, f) {
				s.latencyDirty = true
			}
		}
		if f.Get("adaptive") == "1" {
			rep.Interval = s.Prefs.Idle
			if now.Before(s.activeUntil) {
				rep.Interval = 5
			}
			return nil, rep.Interval
		}
		return nil, -1
	}
	b, _ := json.Marshal(d)
	return b, 0
}
func (r *report) track(d Desired) {
	ends := map[string]string{}
	for _, o := range d.Config["outbounds"].([]M) {
		if k, ok := strings.CutPrefix(str(o, "tag"), "exit-"); ok {
			ends[k] = fmt.Sprintf("%s:%v", o["server"], o["server_port"])
		}
	}
	for k, v := range r.Endpoints {
		if ends[k] != v {
			delete(r.Latency, k)
		}
	}
	r.Endpoints = ends
}
func (r *report) sample(d Desired, f url.Values) bool {
	k := f.Get("probe_target")
	if k == "" {
		return false
	}
	r.track(d)
	ms, e := strconv.ParseInt(f.Get("probe_ms"), 10, 32)
	if r.Endpoints[k] == "" || e != nil || ms < -1 || ms > 10000 {
		return false
	}
	now := time.Now().Unix()
	points := r.Latency[k]
	if len(points) == 0 || now-points[len(points)-1][0] >= 240 {
		points = append(points, [2]int64{now, ms})
		r.Latency[k] = recent(points, now)
		return true
	}
	return false
}
func (s *server) syncHTTP(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		w.WriteHeader(400)
		return
	}
	b, delay := s.heartbeat(hash(r.Header.Get("Authorization")), r.PostForm)
	if b == nil {
		if delay == 0 {
			w.WriteHeader(403)
			return
		}
		if delay > 0 {
			w.Header().Set("X-SG-Next", strconv.Itoa(delay))
		}
		w.WriteHeader(204)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b)
}
func (s *server) ws(w http.ResponseWriter, r *http.Request) {
	secret := r.Header.Get("Authorization")
	key := hash(secret)
	s.mu.Lock()
	a := s.agent(key)
	valid := len(secret) == 43 && a != nil
	s.mu.Unlock()
	if !valid || r.Header.Get("Origin") != "" {
		w.WriteHeader(403)
		return
	}
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	defer s.hub.set(c, "")
	c.SetReadLimit(16384)
	for {
		c.SetReadDeadline(time.Now().Add(65 * time.Second))
		kind, raw, e := c.ReadMessage()
		if e != nil || kind != websocket.TextMessage {
			return
		}
		f, e := url.ParseQuery(string(raw))
		if e != nil {
			return
		}
		if f.Get("push") == "1" {
			s.hub.set(c, a.ID)
		}
		b, delay := s.heartbeat(key, f)
		if b == nil {
			if delay == 0 {
				return
			}
			b = []byte("{}")
			if delay > 0 {
				b = []byte(fmt.Sprintf(`{"next":%d}`, delay))
			}
		}
		c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		if c.WriteMessage(websocket.TextMessage, b) != nil {
			return
		}
	}
}
