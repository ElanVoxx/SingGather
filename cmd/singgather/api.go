package main

import (
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	release "github.com/ElanVoxx/SingGather"
	"golang.org/x/crypto/scrypt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

type session struct {
	csrf  string
	since time.Time
	admin bool
}
type server struct {
	latencyDirty bool
	nextExpiry   int64
	latencyReady bool
	savedNodes   Nodes
	revision     uint64
	hub          hub
	State
	db                     *sql.DB
	mu, compiler, transfer sync.Mutex
	port                   int
	attempts               []time.Time
	activeUntil            time.Time
	sessions               map[string]session
	tickets                map[string]ticket
	reports                map[string]*report
	cache                  map[string]Desired
	wake                   chan struct{}
	events                 []M
}

func newServer(db *sql.DB, state State, port int) *server {
	return &server{db: db, State: state, savedNodes: state.Nodes, revision: 1, port: port, sessions: map[string]session{}, tickets: map[string]ticket{}, reports: map[string]*report{}, cache: map[string]Desired{}, wake: make(chan struct{}, 1), events: []M{}}
}
func password(pwd, salt string) string {
	raw, err := scrypt.Key([]byte(pwd), []byte(salt), 32768, 8, 1, 64)
	if err != nil {
		return ""
	}
	return "scrypt:32768:8:1$" + salt + "$" + hex.EncodeToString(raw)
}
func verify(raw, pwd string) bool {
	fields := strings.Split(raw, "$")
	return len(fields) == 3 && fields[0] == "scrypt:32768:8:1" && subtle.ConstantTimeCompare([]byte(raw), []byte(password(pwd, fields[1]))) == 1
}
func jsonOut(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
func fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(M{"error": msg})
}
func (s *server) session(w http.ResponseWriter, r *http.Request, create bool) (string, session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for id, sess := range s.sessions {
		if now.Sub(sess.since) >= time.Duration(s.Prefs.Hours)*time.Hour || !sess.admin && now.Sub(sess.since) > 10*time.Minute {
			delete(s.sessions, id)
		}
	}
	key := ""
	if c, err := r.Cookie("sg_session"); err == nil {
		key = c.Value
	}
	sess, exists := s.sessions[key]
	if create && !exists && len(s.sessions) < 4096 {
		key = token(32)
		sess = session{token(24), now, false}
		s.sessions[key] = sess
		s.cookie(w, key)
	}
	return key, sess
}
func (s *server) cookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{Name: "sg_session", Value: id, HttpOnly: true, Secure: s.Prefs.Secure, SameSite: http.SameSiteStrictMode, Path: entryPath(s.Prefs.Entry), MaxAge: s.Prefs.Hours * 3600})
}
func (s *server) confirmPassword(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	now := time.Now()
	for len(s.attempts) > 0 && now.Sub(s.attempts[0]) >= time.Minute {
		s.attempts = s.attempts[1:]
	}
	if len(s.attempts) >= s.Prefs.Attempts {
		s.mu.Unlock()
		fail(w, 429, "尝试过多，请稍后再试")
		return false
	}
	s.attempts = append(s.attempts, now)
	pwd := s.Password
	s.mu.Unlock()
	if !verify(pwd, r.PostFormValue("password")) {
		fail(w, 403, "密码错误")
		return false
	}
	s.mu.Lock()
	s.attempts = nil
	s.mu.Unlock()
	return true
}
func (s *server) login(w http.ResponseWriter, r *http.Request, key string) {
	if !s.confirmPassword(w, r) {
		return
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[key]; !ok {
		fail(w, 403, "请刷新页面重新登录")
		return
	}
	delete(s.sessions, key)
	key = token(32)
	sess := session{token(24), now, true}
	s.sessions[key] = sess
	s.cookie(w, key)
	s.activeUntil = now.Add(2 * time.Minute)
	jsonOut(w, M{"csrf": sess.csrf, "admin": true, "version": release.Version})
}
func (s *server) status(full bool) M {
	states, seen, cores, ips, latency := M{}, M{}, M{}, M{}, M{}
	list := []M{}
	progress := M{}
	nodes := s.Nodes
	boundIDs := map[string]bool{}
	if full {
		nodes = s.Nodes.ordered()
		for _, n := range nodes {
			if n.Target != "" {
				boundIDs[n.Target] = true
			}
		}
	}
	now := time.Now()
	for _, n := range nodes {
		id := n.ID
		rep := s.reports[id]
		if n.Role == "agent" {
			states[id] = "离线"
			if t, ok := s.tickets[id]; ok {
				if t.phase == "connected" || now.Before(t.expires) {
					progress[id] = M{"ref": t.ref, "phase": t.phase}
				} else {
					delete(s.tickets, id)
				}
			}
			if rep != nil {
				history := make(map[string][][2]int64, len(rep.Latency))
				for k, points := range rep.Latency {
					if tail := recent(points, now.Unix()); len(tail) > 0 {
						history[k] = tail
					}
				}
				latency[id] = history
				if !rep.At.IsZero() {
					age := int(now.Sub(rep.At).Seconds())
					seen[id] = age
					ips[id] = rep.IPs
					if rep.online() {
						cores[id] = rep.Core
						states[id] = rep.Status
					}
				}
			}
		}
		if !full {
			continue
		}
		item := M{"direct_url": n.DirectURL, "id": id, "name": n.Name, "role": n.Role, "agent": n.Agent, "strategy": n.Strategy, "panel": n.Panel, "note": n.Note, "allow_exit": n.Dual, "target": n.Target, "via": n.Via, "source": n.Source, "key": n.key(), "ip": n.ip(), "kind": n.Out["type"], "port": n.Out["server_port"], "server": n.Out["server"], "method": n.Out["method"], "sni": str(sub(n.Out, "tls"), "server_name")}
		if n.Dual {
			item["role"] = "relay"
		}
		bound := n.Role == "exit" && boundIDs[id]
		item["bound"] = bound
		if n.Role == "relay" || (n.DirectURL || n.Dual) && !bound {
			item["link"] = n.share()
		}
		list = append(list, item)
	}
	out := M{"enrollment": progress, "revision": s.revision, "states": states, "seen": seen, "cores": cores, "addresses": ips, "latency": latency}
	if full {
		rules := []Rule{}
		for _, r := range s.Rules {
			r.Binary = nil
			rules = append(rules, r)
		}
		slices.SortFunc(rules, func(a, b Rule) int { return strings.Compare(a.Name, b.Name) })
		out["nodes"] = list
		out["prefs"] = s.Prefs
		out["rules"] = rules
		out["events"] = s.events
		out["eventLimit"] = eventLimit
	}
	return out
}

var remoteID = regexp.MustCompile(`^[0-9a-f]{16}$`)

func (s *server) mutate(f url.Values) (M, error) {
	if f.Get("op") == "reissue" && s.reports[f.Get("id")].online() && f.Get("replace_online") != "on" {
		return nil, errors.New("该服务器仍在线，请确认要替换这台服务器；新增 VPS 请使用「添加服务器」")
	}
	next := s.State
	next.Nodes = s.Nodes.clone()
	id, e := next.change(f, s.port)
	if e != nil {
		return nil, e
	}
	if id != "" && !remoteID.MatchString(id) {
		return nil, errors.New("服务器 ID 无效")
	}
	if e = s.commitNodes(next); e != nil {
		return nil, e
	}
	out := M{"saved": true}
	if id != "" {
		n := next.Nodes.get(id)
		code := s.freshKey()
		t := ticket{digest: hash(code), expires: time.Now().Add(10 * time.Minute), ref: token(6), phase: "issued"}
		s.tickets[id] = t
		s.log(id, n.Name, "已生成一次性接入命令 · "+t.ref, "info")
		out["server_id"], out["server_name"], out["ref"] = id, n.Name, t.ref
		out["command"] = fmt.Sprintf(`(set -e; umask 077; f=$(mktemp); trap 'rm -f -- "$f"' EXIT; curl -fsSL https://github.com/ElanVoxx/SingGather/releases/download/v%s/install.sh -o "$f"; set -- bash; if [ "$(id -u)" != 0 ]; then set -- sudo bash; fi; "$@" "$f" --enroll %s server=%s code=%s)`, release.Version, n.Panel, id, code)
	}
	return out, nil
}

var entryPattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func entryPath(entry string) string {
	if entry == "" {
		return "/"
	}
	return "/" + entry + "/"
}
func (s *server) preferences(f url.Values) error {
	h, _ := strconv.Atoi(f.Get("hours"))
	a, _ := strconv.Atoi(f.Get("attempts"))
	i, _ := strconv.Atoi(f.Get("idle"))
	if !slices.Contains([]int{1, 4, 8, 24}, h) || !slices.Contains([]int{5, 10, 20}, a) || !slices.Contains([]int{5, 15, 30, 45}, i) {
		return errors.New("无效设置")
	}
	next := s.State
	entry := s.Prefs.Entry
	if f.Has("entry") {
		entry = f.Get("entry")
	}
	if entry != "" && (!entryPattern.MatchString(entry) || slices.Contains([]string{"api", "agent", "sync", "share", "install", "healthz", "assets"}, entry)) {
		return errors.New("入口仅允许字母、数字、下划线和短横线，不能使用系统保留路径")
	}
	next.Prefs = Prefs{Tabs: s.Prefs.Tabs, Hours: h, Attempts: a, Idle: i, Sharing: f.Get("sharing") == "on", Secure: f.Get("secure") == "on", Entry: entry}
	if s.Prefs == next.Prefs {
		return nil
	}
	b, err := json.Marshal(next.Prefs)
	if err != nil {
		return err
	}
	if _, err = s.db.Exec(`UPDATE settings SET prefs=? WHERE id=1`, string(b)); err != nil {
		return err
	}
	s.Prefs = next.Prefs
	s.revision++
	return nil
}
func (s *server) api(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	key, se := s.session(w, r, path == "/api/session")
	if path == "/api/session" && r.Method == "GET" {
		jsonOut(w, M{"admin": se.admin, "csrf": se.csrf, "version": release.Version})
		return
	}
	post := r.Method == "POST"
	if post && (r.ParseForm() != nil || se.csrf == "" || r.PostForm.Get("csrf") != se.csrf) {
		fail(w, 403, "请刷新页面重新登录")
		return
	}
	if path == "/api/login" && post {
		s.login(w, r, key)
		return
	}
	if !se.admin {
		fail(w, 401, "请重新登录")
		return
	}
	if path == "/api/revision" && !post {
		s.mu.Lock()
		rev := s.revision
		s.mu.Unlock()
		jsonOut(w, M{"revision": rev})
		return
	}
	if post && strings.HasPrefix(path, "/api/config/") {
		if !s.confirmPassword(w, r) {
			return
		}
		s.mu.Lock()
		id := strings.TrimPrefix(path, "/api/config/")
		a := s.Nodes.get(id)
		if a == nil || a.Role != "agent" || s.sessions[key] != se {
			s.mu.Unlock()
			fail(w, 403, "请重新确认服务器和登录状态")
			return
		}
		var d Desired
		switch r.PostForm.Get("view") {
		case "target":
			d = s.desired(a, 3)
		case "current":
			if rep := s.reports[id]; rep != nil && rep.Rev == rep.confirmedConfig.Rev {
				d = rep.confirmedConfig
			}
		}
		s.mu.Unlock()
		if d.Rev == "" || d.Rev != r.PostForm.Get("rev") {
			fail(w, 409, "配置版本已变化，请重新打开查看配置")
			return
		}
		jsonOut(w, d.Config)
		return
	}
	if path == "/api/rulesets" && post {
		if e := s.editRule(r.Context(), r.PostForm); e != nil {
			fail(w, 400, e.Error())
			return
		}
		jsonOut(w, M{"saved": true})
		return
	}
	if path == "/api/hardware" && !post {
		jsonOut(w, hardware())
		return
	}
	if path == "/api/check-core" && post {
		checkVersion(w)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if post {
		if s.sessions[key] != se {
			fail(w, 403, "请刷新页面重新登录")
			return
		}
		s.activeUntil = time.Now().Add(120 * time.Second)
		f := r.PostForm
		switch {
		case path == "/api/logout":
			delete(s.sessions, key)
			jsonOut(w, M{"saved": true})
			return
		case path == "/api/preferences":
			oldEntry := s.Prefs.Entry
			if e := s.preferences(f); e != nil {
				fail(w, 400, e.Error())
				return
			}
			if oldEntry != s.Prefs.Entry {
				clear(s.sessions)
				http.SetCookie(w, &http.Cookie{Name: "sg_session", Path: entryPath(oldEntry), MaxAge: -1, HttpOnly: true})
			} else {
				s.cookie(w, key)
			}
			jsonOut(w, M{"saved": true, "prefs": s.Prefs})
			return
		case path == "/api/order":
			f.Set("op", "order")
		case strings.HasPrefix(path, "/api/retry/"):
			f.Set("op", "retry")
			f.Set("id", strings.TrimPrefix(path, "/api/retry/"))
		case path == "/api/change":
		default:
			http.NotFound(w, r)
			return
		}
		result, e := s.mutate(f)
		if e != nil {
			fail(w, 400, e.Error())
			return
		}
		jsonOut(w, result)
		return
	}
	switch {
	case path == "/api/panel" || path == "/api/status":
		jsonOut(w, s.status(path == "/api/panel"))
	case path == "/api/logs":
		jsonOut(w, M{"revision": s.revision, "events": s.events, "eventLimit": eventLimit})
	case strings.HasPrefix(path, "/api/config/"):
		id := strings.TrimPrefix(path, "/api/config/")
		a := s.Nodes.get(id)
		if a == nil || a.Role != "agent" {
			http.NotFound(w, r)
			return
		}
		out := M{"name": a.Name, "target": masked(s.desired(a, 3))}
		if rep := s.reports[id]; rep != nil {
			out["reason"] = rep.Reason
			out["state"] = rep.Status
			if !rep.online() {
				out["state"] = "离线"
				out["reason"] = "服务器离线，仅显示上次确认的配置"
			}
			if rep.Rev != "" && rep.Rev == str(rep.Confirmed, "rev") {
				out["current"] = rep.Confirmed
			}
		}
		jsonOut(w, out)
	default:
		http.NotFound(w, r)
	}
}
