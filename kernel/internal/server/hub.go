package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// event is a message pushed to open windows, in SiYuan's format.
type event struct {
	Cmd     string `json:"cmd"`
	Code    int    `json:"code"`
	Msg     string `json:"msg"`
	Data    any    `json:"data"`
	Context any    `json:"context,omitempty"`
}

type client struct {
	id   string // one per editor; "main" connections get a random one
	out  chan []byte
	stop context.CancelFunc
}

type hub struct {
	mu      sync.Mutex
	clients map[*client]bool
}

// push sends an event to every connection except the one named.
func (h *hub) push(ev event, except string) {
	raw, err := json.Marshal(ev)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if except != "" && c.id == except {
			continue
		}
		select {
		case c.out <- raw:
		default:
			c.stop() // too far behind: it reconnects and reloads
		}
	}
}

func (s *Server) socket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, nil) // also refuses other origins
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, stop := context.WithCancel(r.Context())
	defer stop()
	c := &client{id: r.URL.Query().Get("id"), out: make(chan []byte, 256), stop: stop}
	s.hub.mu.Lock()
	s.hub.clients[c] = true
	s.hub.mu.Unlock()
	defer func() {
		s.hub.mu.Lock()
		delete(s.hub.clients, c)
		s.hub.mu.Unlock()
	}()
	go func() {
		defer stop()
		for { // the page only sends keep-alives
			if _, _, err := conn.Read(ctx); err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case raw := <-c.out:
			wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err = conn.Write(wctx, websocket.MessageText, raw)
			cancel()
		case <-ping.C:
			wctx, cancel := context.WithTimeout(ctx, 20*time.Second)
			err = conn.Ping(wctx)
			cancel()
		}
		if err != nil {
			return
		}
	}
}
