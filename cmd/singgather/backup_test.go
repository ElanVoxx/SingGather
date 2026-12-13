package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPanelBackup(t *testing.T) {
	s := testServer(t)
	h := s.handler()
	const pass = "backup-test-only"
	const cookie = "test-session"
	s.sessions[cookie] = session{"csrf", time.Now(), true}
	call := func(action, csrf, pwd string, data []byte, fields M) *httptest.ResponseRecorder {
		t.Helper()
		var b bytes.Buffer
		form := multipart.NewWriter(&b)
		form.WriteField("password", pwd)
		form.WriteField("passphrase", pass)
		for k, v := range fields {
			form.WriteField(k, v.(string))
		}
		if data != nil {
			file, _ := form.CreateFormFile("backup", "file.sgbackup")
			file.Write(data)
		}
		form.Close()
		req := httptest.NewRequest("POST", "/api/backup/"+action, &b)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("X-CSRF-Token", csrf)
		req.AddCookie(&http.Cookie{Name: "sg_session", Value: cookie})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if call("export", "bad", "test-password", nil, nil).Code != 403 || call("export", "csrf", "bad", nil, nil).Code != 403 {
		t.Fatal("missing authentication")
	}
	if _, e := s.mutate(values("op", "local")); e != nil {
		t.Fatal(e)
	}
	s.Rules["sample"] = Rule{Name: "sample", Public: true, Items: []string{"example.org"}, Binary: []byte("SRSdata"), Revision: "demo"}
	before := s.Password
	response := call("export", "csrf", "test-password", nil, nil)
	data := response.Body.Bytes()
	if response.Code != 200 || bytes.Contains(data, []byte("example.org")) || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(response.Code)
	}
	if _, e := openBackup(data, "not-the-right-password"); e == nil {
		t.Fatal("incorrect password accepted")
	}
	broken := bytes.Clone(data)
	broken[len(broken)-1] ^= 1
	if _, e := openBackup(broken, pass); e == nil {
		t.Fatal("damaged backup accepted")
	}
	if _, e := s.mutate(values("op", "rename", "id", "local", "name", "renamed")); e != nil {
		t.Fatal(e)
	}
	var summary M
	preview := call("preview", "csrf", "test-password", data, nil)
	if preview.Code != 200 || json.Unmarshal(preview.Body.Bytes(), &summary) != nil || summary["servers"] != float64(1) {
		t.Fatal(preview.Code)
	}
	rollback, _ := base64.StdEncoding.DecodeString(str(summary, "rollback"))
	p, e := openBackup(rollback, pass)
	if e != nil || p.Nodes[0].Name != "renamed" {
		t.Fatal("invalid rollback")
	}
	f := M{"current": "outdated", "digest": summary["digest"], "confirm": "RESTORE"}
	if call("restore", "csrf", "test-password", data, f).Code != 409 || s.Nodes[0].Name != "renamed" {
		t.Fatal("stale restore")
	}
	f["current"] = summary["current"]
	w := call("restore", "csrf", "test-password", data, f)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	db, e := load(s.db)
	if e != nil || db.Password != before || db.Nodes[0].Name != "面板本机" || !db.Rules["sample"].Public || len(s.sessions) != 0 {
		t.Fatal("restore mismatch")
	}
}
