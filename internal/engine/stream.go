package engine

import (
	"context"
	"github.com/gorilla/websocket"
	"time"
)

// One reader handles control frames even when the engine is asleep.
type stream struct {
	*websocket.Conn
	wake    chan struct{}
	replies chan []byte
	closed  chan struct{}
}

func watch(c *websocket.Conn) *stream {
	s := &stream{c, make(chan struct{}, 1), make(chan []byte, 1), make(chan struct{})}
	c.SetReadLimit(4 << 20)
	c.SetPingHandler(func(message string) error {
		if message == "sync" {
			select {
			case s.wake <- struct{}{}:
			default:
			}
		}
		return c.WriteControl(websocket.PongMessage, []byte(message), time.Now().Add(3*time.Second))
	})
	go func() {
		defer close(s.closed)
		defer c.Close()
		for {
			kind, data, err := c.ReadMessage()
			if err != nil || kind != websocket.TextMessage {
				return
			}
			select {
			case s.replies <- data:
			default:
				return
			}
		}
	}()
	return s
}
func (s *stream) exchange(body []byte) ([]byte, error) {
	s.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if err := s.WriteMessage(websocket.TextMessage, body); err != nil {
		return nil, err
	}
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	select {
	case data := <-s.replies:
		return data, nil
	case <-s.closed:
		return nil, websocket.ErrCloseSent
	case <-timer.C:
		return nil, context.DeadlineExceeded
	}
}
