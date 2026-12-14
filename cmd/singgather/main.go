package main

import (
	"bufio"
	"context"
	"database/sql"
	"errors"
	"fmt"
	release "github.com/ElanVoxx/SingGather"
	"github.com/ElanVoxx/SingGather/internal/engine"
	"github.com/ElanVoxx/SingGather/web"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func (s *server) handler() http.Handler {
	public := http.NewServeMux()
	public.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		if s.db.Ping() != nil {
			w.WriteHeader(503)
			return
		}
		w.Header().Set("X-SingGather", release.Version)
		w.WriteHeader(204)
	})
	public.HandleFunc("GET /agent/ws", s.ws)
	public.HandleFunc("POST /install", s.enroll)
	public.HandleFunc("POST /sync", s.syncHTTP)
	public.HandleFunc("GET /share/{file}", s.share)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/backup/{action}", s.backupAPI)
	mux.HandleFunc("GET /api/", s.api)
	mux.HandleFunc("POST /api/", s.api)
	mux.Handle("GET /", web.Handler())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
		// Public agent and download routes never dispatch to the management mux.
		path := r.URL.Path
		if path == "/healthz" || path == "/install" || path == "/sync" || path == "/agent/ws" || strings.HasPrefix(path, "/share/") {
			r.Body = http.MaxBytesReader(w, r.Body, 65536)
			public.ServeHTTP(w, r)
			return
		}
		s.mu.Lock()
		entry := s.Prefs.Entry
		s.mu.Unlock()
		if entry != "" {
			prefix := "/" + entry
			if path == prefix && r.Method == "GET" {
				dst := prefix + "/"
				if r.URL.RawQuery != "" {
					dst += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, dst, http.StatusTemporaryRedirect)
				return
			}
			if !strings.HasPrefix(path, prefix+"/") || r.URL.RawPath != "" {
				http.NotFound(w, r)
				return
			}
			r.URL.Path = strings.TrimPrefix(path, prefix)
		}
		limit := int64(65536)
		if strings.HasPrefix(r.URL.Path, "/api/backup/") {
			limit += backupLimit
		}
		r.Body = http.MaxBytesReader(w, r.Body, limit)
		mux.ServeHTTP(w, r)
	})
}
func (s *server) local(ctx context.Context, folder string) {
	for ctx.Err() == nil {
		err := engine.RunLocal(ctx, folder, "sing-box", s.wake, func(f url.Values) []byte {
			b, delay := s.heartbeat("local", f)
			if delay != 0 {
				return []byte("{}")
			}
			return b
		})
		if err != nil {
			log.Print(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Second):
		}
	}
}
func run() error {
	if len(os.Args) == 2 && os.Args[1] == "health" {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8090"
		}
		p, e := strconv.Atoi(port)
		if e != nil || p < 1 || p > 65535 {
			return errors.New("端口无效")
		}
		client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}
		r, e := client.Get(fmt.Sprintf("http://127.0.0.1:%d/healthz", p))
		if e != nil {
			return e
		}
		defer r.Body.Close()
		if r.StatusCode != 204 || r.Header.Get("X-SingGather") != release.Version {
			return errors.New("面板未就绪")
		}
		return nil
	}
	dir := os.Getenv("SG_DATA")
	if dir == "" {
		dir = "data"
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	path := filepath.Join(dir, "singgather.sqlite")
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	var newPassword string
	if cmd == "password" {
		sc := bufio.NewScanner(os.Stdin)
		if !sc.Scan() || len([]rune(sc.Text())) < 12 {
			return errors.New("密码至少 12 位")
		}
		newPassword = password(sc.Text(), token(16))
	} else if _, e := os.Stat(path); e != nil {
		return errors.New("请先安装面板并设置管理密码")
	}
	db, err := openDB(path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	state, err := load(db)
	if cmd == "password" {
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if errors.Is(err, sql.ErrNoRows) && len(os.Args) == 3 && os.Args[2] == "--new-entry" {
			state.Prefs.Entry = token(16)
		}
		state.Password = newPassword
		return state.save(db)
	}
	if err != nil {
		return err
	}
	if cmd == "entry" {
		fmt.Println(entryPath(state.Prefs.Entry))
		return nil
	}
	if cmd == "verify-local" {
		if state.Nodes.get("local") == nil {
			return errors.New("未启用本机核心")
		}
		return engine.VerifyLocal(filepath.Join(dir, "local"), "sing-box")
	}
	if cmd == "verify" {
		var integrity string
		if db.QueryRow("PRAGMA integrity_check").Scan(&integrity) != nil || integrity != "ok" {
			return errors.New("SQLite 一致性校验失败")
		}
		if !strings.HasPrefix(state.Password, "scrypt:32768:8:1$") {
			return errors.New("不支持的旧密码格式")
		}

		for _, n := range state.Nodes {
			if n.Role == "agent" {
				d, e := state.Nodes.config(n, true, true)
				if e != nil {
					return e
				}
				fmt.Println(n.ID, d.Rev)
			}
		}
		return nil
	}
	if cmd != "serve" {
		return errors.New("未知操作")
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8090"
	}
	p, e := strconv.Atoi(port)
	if e != nil || p < 1 || p > 65535 {
		return errors.New("面板端口无效")
	}
	if state.Password == "" || !strings.HasPrefix(state.Password, "scrypt:32768:8:1$") {
		return errors.New("密码格式不兼容，请先重置")
	}
	s := newServer(db, state, p)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	s.restoreCharts()
	chartsDone := make(chan struct{})
	go func() { defer close(chartsDone); s.sampleHardware(ctx) }()
	defer func() { cancel(); <-chartsDone }()
	if _, e := exec.LookPath("sing-box"); e == nil {
		localDone := make(chan struct{})
		go func() { defer close(localDone); s.local(ctx, filepath.Join(dir, "local")) }()
		defer func() { cancel(); <-localDone }()
	} else if state.Nodes.get("local") != nil {
		return errors.New("本机节点需要 sing-box")
	}
	srv := http.Server{Addr: "127.0.0.1:" + port, Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 65 * time.Second}
	go func() { <-ctx.Done(); srv.Close() }()
	log.Printf("SingGather v%s · %s", release.Version, srv.Addr)
	if e = srv.ListenAndServe(); e != http.ErrServerClosed {
		return e
	}
	return nil
}
func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
