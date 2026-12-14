package main

import (
	"github.com/gorilla/websocket"
	"sync"
	"time"
)

// Coalesce by authenticated server ID; no node secrets travel in the signal.
type hub struct {
	mu      sync.Mutex
	peers   map[*websocket.Conn]string
	pending map[string]bool
}

func (h *hub) set(c *websocket.Conn, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if id == "" {
		delete(h.peers, c)
		return
	}
	if h.peers == nil {
		h.peers = map[*websocket.Conn]string{}
	}
	h.peers[c] = id
}

// An empty ID is reserved for a full backup restore.
func (h *hub) notify(id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.peers) == 0 {
		return
	}
	if h.pending != nil {
		h.pending[id] = true
		return
	}
	h.pending = map[string]bool{id: true}
	time.AfterFunc(100*time.Millisecond, h.flush)
}
func (h *hub) flush() {
	h.mu.Lock()
	var peers []*websocket.Conn
	for c, id := range h.peers {
		if h.pending[""] || h.pending[id] {
			peers = append(peers, c)
		}
	}
	h.pending = nil
	h.mu.Unlock()
	deadline := time.Now().Add(2 * time.Second)
	for _, c := range peers {
		if err := c.WriteControl(websocket.PingMessage, []byte("sync"), deadline); err != nil {
			c.Close()
		}
	}
}
