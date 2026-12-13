package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/gorilla/websocket"
	_ "github.com/lib/pq"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The worker is reachable only via a private Unix socket. No user-specified
// path, HTTP method, file or command is forwarded from an Agent frame.
func wsHandler(client *http.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("Authorization")
		if r.Method != "GET" || len(token) != 43 || r.Header.Get("Origin") != "" {
			http.Error(w, "denied", 403)
			return
		}
		up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		defer changes.set(c, false)
		c.SetReadLimit(16384)
		for {
			c.SetReadDeadline(time.Now().Add(60 * time.Second))
			kind, body, err := c.ReadMessage()
			if err != nil || kind != websocket.TextMessage {
				return
			}
			req, _ := http.NewRequestWithContext(r.Context(), "POST", "http://worker/sync", strings.NewReader(string(body)))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Authorization", token)
			res, err := client.Do(req)
			if err != nil {
				return
			}
			payload, err := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
			res.Body.Close()
			if err != nil || len(payload) > 4<<20 {
				return
			}
			switch res.StatusCode {
			case 204:
				payload = []byte("{}")
				switch next := res.Header.Get("X-SG-Next"); next {
				case "5", "15", "30", "45":
					payload = []byte(`{"next":` + next + `}`)
				}
			case 200:
			default:
				return
			}
			if values, err := url.ParseQuery(string(body)); err == nil && values.Get("push") == "1" {
				changes.set(c, true)
			}
			c.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if c.WriteMessage(websocket.TextMessage, payload) != nil {
				return
			}
		}
	}
}

// PostgreSQL is authoritative when configured. Import legacy JSON exactly once;
// json (not jsonb) preserves insertion order used by sing-box config generation.
func openStore(dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	for db.PingContext(ctx) != nil {
		if ctx.Err() != nil {
			return nil, errors.New("PostgreSQL unavailable")
		}
		time.Sleep(time.Second)
	}
	if _, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS sg_state (id smallint PRIMARY KEY CHECK(id=1), nodes json NOT NULL)`); err != nil {
		return nil, err
	}
	var exists bool
	if err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sg_state WHERE id=1)`).Scan(&exists); err != nil {
		return nil, err
	}
	if !exists {
		seed, err := os.ReadFile("data/nodes.json")
		if os.IsNotExist(err) {
			seed = []byte("{}")
		} else if err != nil {
			return nil, err
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(seed, &m) != nil || m == nil {
			return nil, errors.New("invalid legacy state")
		}
		_, err = db.ExecContext(ctx, `INSERT INTO sg_state VALUES(1,$1) ON CONFLICT DO NOTHING`, string(seed))
		if err != nil {
			return nil, err
		}
	}
	if err = migrate(ctx, db); err != nil {
		return nil, err
	}
	return db, nil
}
func stateHandler(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		switch r.Method {
		case "GET":
			var data string
			if db.QueryRowContext(ctx, `SELECT nodes::text FROM sg_state WHERE id=1`).Scan(&data) != nil {
				http.Error(w, "storage unavailable", 503)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, data)
		case "PUT":
			body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 32<<20))
			var v map[string]json.RawMessage
			if err != nil || json.Unmarshal(body, &v) != nil || v == nil {
				http.Error(w, "invalid state", 400)
				return
			}
			if _, err = db.ExecContext(ctx, `SELECT sg_replace($1::json)`, string(body)); err != nil {
				http.Error(w, "storage failed", 503)
				return
			}
			changes.notify()
			w.WriteHeader(204)
		default:
			w.WriteHeader(405)
		}
	}
}
func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8090"
	}
	dir, err := os.MkdirTemp("", "sg-server-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "panel.sock")
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		db, err := openStore(dsn)
		if err != nil {
			log.Fatal(err)
		}
		defer db.Close()
		path := filepath.Join(dir, "store.sock")
		l, err := net.Listen("unix", path)
		if err != nil {
			log.Fatal(err)
		}
		defer l.Close()
		go http.Serve(l, stateHandler(db))
		os.Setenv("SG_STORE_SOCKET", path)
		os.Unsetenv("DATABASE_URL")
	}
	os.Setenv("SG_WORKER_SOCKET", socket)
	worker := exec.Command("python", "panel.py")
	worker.Stdout = os.Stdout
	worker.Stderr = os.Stderr
	if err = worker.Start(); err != nil {
		log.Fatal(err)
	}
	go func() { log.Fatal("panel stopped: ", worker.Wait()) }()
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", socket)
	}}
	client := &http.Client{Transport: transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	mux := http.NewServeMux()
	mux.HandleFunc("/agent/ws", wsHandler(client))
	mux.Handle("/static/", http.StripPrefix("/static/", http.FileServer(http.Dir("static"))))
	mux.Handle("/", &httputil.ReverseProxy{Transport: transport, Rewrite: func(pr *httputil.ProxyRequest) {
		pr.Out.URL.Scheme = "http"
		pr.Out.URL.Host = "worker"
		pr.Out.Host = pr.In.Host
	}})
	srv := &http.Server{Addr: "127.0.0.1:" + port, Handler: mux, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 65 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
