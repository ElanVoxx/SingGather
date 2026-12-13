package main

import (
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebSocket(t *testing.T) {
	token := strings.Repeat("x", 43)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sync" || r.Method != "POST" || r.Header.Get("Authorization") != token {
			w.WriteHeader(403)
			return
		}
		if r.FormValue("adaptive") == "1" {
			w.Header().Set("X-SG-Next", "30")
		}
		if r.FormValue("rev") == "ok" {
			w.WriteHeader(204)
			return
		}
		w.Write([]byte(`{"config":{}}`))
	}))
	defer upstream.Close()
	c := upstream.Client()
	c.Transport = redirectTest{c.Transport, strings.TrimPrefix(upstream.URL, "http://")}
	s := httptest.NewTLSServer(wsHandler(c))
	defer s.Close()
	d := websocket.Dialer{TLSClientConfig: s.Client().Transport.(*http.Transport).TLSClientConfig}
	ws, _, err := d.Dial("wss"+s.URL[5:], http.Header{"Authorization": {token}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	for body, want := range map[string]string{"rev=ok&adaptive=1": `{"next":30}`, "rev=ok": "{}", "rev=": "{\"config\":{}}"} {
		if err = ws.WriteMessage(websocket.TextMessage, []byte(body)); err != nil {
			t.Fatal(err)
		}
		_, data, err := ws.ReadMessage()
		if err != nil || string(data) != want {
			t.Fatal(string(data), err)
		}
	}
}

type redirectTest struct {
	base http.RoundTripper
	host string
}

func (t redirectTest) RoundTrip(r *http.Request) (*http.Response, error) {
	r.URL.Host = t.host
	return t.base.RoundTrip(r)
}
