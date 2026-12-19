package server

import (
	"encoding/json"
	"sync"
)

// hub fans out live events to all websocket connections of a user.
type hub struct {
	mu    sync.Mutex
	conns map[string]map[*wsConn]struct{} // userID -> connections
}

type wsConn struct {
	userID   string
	deviceID string
	send     chan []byte
}

func newHub() *hub { return &hub{conns: map[string]map[*wsConn]struct{}{}} }

func (h *hub) add(c *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.conns[c.userID]
	if m == nil {
		m = map[*wsConn]struct{}{}
		h.conns[c.userID] = m
	}
	m[c] = struct{}{}
}

func (h *hub) remove(c *wsConn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if m := h.conns[c.userID]; m != nil {
		delete(m, c)
		if len(m) == 0 {
			delete(h.conns, c.userID)
		}
	}
}

// online returns the ids of all devices of a user that currently hold a live connection.
func (h *hub) online(userID string) map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := map[string]bool{}
	for c := range h.conns[userID] {
		out[c.deviceID] = true
	}
	return out
}

func (h *hub) broadcast(userID string, msg any) {
	b, err := json.Marshal(msg)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns[userID] {
		select {
		case c.send <- b:
		default: // slow client: drop the event, it resyncs on reconnect
		}
	}
}

// closeUser disconnects all connections of a user (after key reset or deletion).
func (h *hub) closeUser(userID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.conns[userID] {
		close(c.send)
	}
	delete(h.conns, userID)
}
