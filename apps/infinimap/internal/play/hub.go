package play

import (
	"encoding/json"
	"errors"
	"sync"
)

// Event is one change on a map, sent to everyone watching it.
type Event struct {
	Type string // cell, queue, failed, theme
	Data json.RawMessage
}

// ErrTooManyWatchers caps open event streams.
var (
	ErrTooManyWatchers = errors.New("too many open maps; try again later")
	ErrTooManyStreams  = errors.New("too many open maps from your address; close a tab")
)

// Hub fans events out to the subscribers of each map path.
type Hub struct {
	Max int // open streams in total

	mu    sync.Mutex
	subs  map[string]map[chan Event]struct{}
	n     int
	perIP map[string]int
}

// NewHub returns a hub for at most max streams.
func NewHub(max int) *Hub { return &Hub{Max: max, subs: map[string]map[chan Event]struct{}{}} }

// Subscribe returns a channel of the map's events and a function to stop.
func (h *Hub) Subscribe(path string) (<-chan Event, func(), error) {
	return h.SubscribeFrom(path, "", 0)
}

// SubscribeFrom is Subscribe for a client address, which may hold at most
// perIP streams (0: no limit).
func (h *Hub) SubscribeFrom(path, ip string, perIP int) (<-chan Event, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.n >= h.Max {
		return nil, nil, ErrTooManyWatchers
	}
	if ip != "" && perIP > 0 && h.perIP[ip] >= perIP {
		return nil, nil, ErrTooManyStreams
	}
	if ip != "" {
		if h.perIP == nil {
			h.perIP = map[string]int{}
		}
		h.perIP[ip]++
	}
	ch := make(chan Event, 64)
	if h.subs[path] == nil {
		h.subs[path] = map[chan Event]struct{}{}
	}
	h.subs[path][ch] = struct{}{}
	h.n++
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			delete(h.subs[path], ch)
			if len(h.subs[path]) == 0 {
				delete(h.subs, path)
			}
			h.n--
			if ip != "" {
				if h.perIP[ip]--; h.perIP[ip] <= 0 {
					delete(h.perIP, ip)
				}
			}
		})
	}, nil
}

// Publish sends an event to the map's subscribers. A subscriber that has
// fallen 64 events behind misses this one rather than slowing the game;
// the page reloads the map when it reconnects.
func (h *Hub) Publish(path, typ string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	ev := Event{Type: typ, Data: b}
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[path] {
		select {
		case ch <- ev:
		default:
		}
	}
}

// Paths lists the maps someone is watching.
func (h *Hub) Paths() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]string, 0, len(h.subs))
	for p := range h.subs {
		out = append(out, p)
	}
	return out
}

// Watchers is the number of open streams.
func (h *Hub) Watchers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.n
}
