package engine

import (
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWakeDuringIdle(t *testing.T) {
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		if _, _, err = c.ReadMessage(); err != nil {
			return
		}
		if err = c.WriteMessage(websocket.TextMessage, []byte(`{"next":45}`)); err != nil {
			return
		}
		c.WriteControl(websocket.PingMessage, []byte("sync"), time.Now().Add(time.Second))
		c.ReadMessage()
	}))
	defer peer.Close()
	c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(peer.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	s := watch(c)
	reply, err := s.exchange([]byte("push=1"))
	if err != nil || nextHeartbeat(reply) != 45*time.Second {
		t.Fatal(string(reply), err)
	}
	select {
	case <-s.wake:
	case <-time.After(2 * time.Second):
		t.Fatal("missed change notification")
	}
}
