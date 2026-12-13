package main

import (
	"github.com/gorilla/websocket"
	"sync"
	"time"
)

// Only authenticated, opt-in peers receive a fixed wakeup. Each peer fetches
// its own validated revision through /sync; no configuration is broadcast.
type hub struct {
	mu      sync.Mutex
	peers   map[*websocket.Conn]struct{}
	pending bool
}

var changes = hub{peers: make(map[*websocket.Conn]struct{})}

func (h *hub) set(c *websocket.Conn, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if on {
		h.peers[c] = struct{}{}
	} else {
		delete(h.peers, c)
	}
}
func (h *hub) notify() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending {
		return
	}
	h.pending = true
	time.AfterFunc(100*time.Millisecond, func() {
		h.mu.Lock()
		h.pending = false
		peers := make([]*websocket.Conn, 0, len(h.peers))
		for c := range h.peers {
			peers = append(peers, c)
		}
		h.mu.Unlock()
		deadline := time.Now().Add(2 * time.Second)
		for _, c := range peers {
			if err := c.WriteControl(websocket.PingMessage, []byte("sync"), deadline); err != nil {
				c.Close()
			}
		}
	})
}
