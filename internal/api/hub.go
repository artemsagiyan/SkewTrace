package api

import (
	"encoding/json"
	"sync"
)

// Hub keeps the small set of browser connections that need live updates.
// Events are dropped for a slow client instead of blocking ingestion.
type Hub struct {
	mu      sync.Mutex
	clients map[chan []byte]struct{}
}

type Event struct {
	Type string `json:"type"`
	Time string `json:"time"`
	Data any    `json:"data,omitempty"`
}

func newHub() *Hub {
	return &Hub{clients: map[chan []byte]struct{}{}}
}

func (h *Hub) subscribe() chan []byte {
	ch := make(chan []byte, 32)
	h.mu.Lock()
	h.clients[ch] = struct{}{}
	h.mu.Unlock()
	return ch
}

func (h *Hub) unsubscribe(ch chan []byte) {
	h.mu.Lock()
	if _, ok := h.clients[ch]; ok {
		delete(h.clients, ch)
		close(ch)
	}
	h.mu.Unlock()
}

func (h *Hub) publish(event Event) {
	payload, err := json.Marshal(event)
	if err != nil {
		return
	}
	frame := append([]byte("event: "+event.Type+"\ndata: "), payload...)
	frame = append(frame, '\n', '\n')
	h.mu.Lock()
	for ch := range h.clients {
		select {
		case ch <- frame:
		default:
		}
	}
	h.mu.Unlock()
}
