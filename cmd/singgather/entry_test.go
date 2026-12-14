package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPanelEntry(t *testing.T) {
	s := testServer(t)
	h := s.handler()
	s.Prefs.Entry = "Test_123-4"
	check := func(method, path string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s %s: got %d, want %d", method, path, w.Code, code)
		}
		return w
	}
	for _, path := range []string{"/", "/api/session", "/icon.svg", "/wrong/", "/Test_123-45/"} {
		check("GET", path, 404)
	}
	check("POST", "/api/login", 404)
	check("POST", "/api/backup/export", 404)
	check("GET", "/Test_123-4", 307)
	check("GET", "/Test_123-4/", 200)
	check("GET", "/Test_123-4/icon.svg", 200)
	s.Rules["sample"] = Rule{Public: true, Binary: []byte("SRS")}
	check("GET", "/share/sample.srs", 200)
	check("GET", "/healthz", 204)
	check("POST", "/sync", 403)
	check("POST", "/install", 403)
	check("GET", "/agent/ws", 403)
	check("GET", "/Test_123-4/api/panel", 401)
	check("POST", "/Test_123-4/api/backup/export", 403)
	w := check("GET", "/Test_123-4/api/session", 200)
	if w.Result().Cookies()[0].Path != "/Test_123-4/" {
		t.Fatal("session cookie path")
	}
	s.sessions["test"] = session{"csrf", time.Now(), true}
	change := func(entry string) int {
		r := httptest.NewRequest("POST", "/Test_123-4/api/preferences", strings.NewReader("csrf=csrf&hours=8&attempts=5&idle=30&secure=on&sharing=on&entry="+entry))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "sg_session", Value: "test"})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, bad := range []string{"share", "sync", "a/b", "..", "api"} {
		if change(bad) != 400 {
			t.Fatal("invalid entry accepted")
		}
	}
	if change("x") != 200 || len(s.sessions) != 0 {
		t.Fatal("rotation")
	}
	check("GET", "/Test_123-4/", 404)
	check("GET", "/x/", 200)
	db, err := load(s.db)
	if err != nil || db.Prefs.Entry != "x" || s.snapshot().Prefs.Entry != "" {
		t.Fatal("entry persistence or backup")
	}
}
