// Package overlay pushes state, toasts and audio cues to overlay pages over
// Server-Sent Events and tracks which overlay clients are alive.
package overlay

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

type Message struct {
	Event string
	Data  any
}

type client struct {
	ch       chan []byte
	audio    bool // this client plays audio (exactly one should: the LIVE Studio source)
	preview  bool // operator preview: muted and not counted as the live overlay
	lastSeen time.Time
}

type Hub struct {
	mu      sync.Mutex
	clients map[*client]struct{}
	last    map[string][]byte // last frame per sticky event (state, top)
	// AudioDone is called when an overlay reports that a clip ended.
	AudioDone func(id string)
}

func NewHub() *Hub {
	return &Hub{clients: map[*client]struct{}{}, last: map[string][]byte{}}
}

func frame(event string, data any) []byte {
	b, _ := json.Marshal(data)
	return []byte(fmt.Sprintf("event: %s\ndata: %s\n\n", event, b))
}

// Publish sends to every client. Sticky events are replayed to new clients.
func (h *Hub) Publish(event string, data any, sticky bool) {
	f := frame(event, data)
	h.mu.Lock()
	defer h.mu.Unlock()
	if sticky {
		h.last[event] = f
	}
	for c := range h.clients {
		select {
		case c.ch <- f:
		default: // slow client: drop the frame; state frames are full snapshots
		}
	}
}

// PublishAudio sends an audio cue only to audio-playing clients; it returns
// how many received it.
func (h *Hub) PublishAudio(data any) int {
	f := frame("audio", data)
	h.mu.Lock()
	defer h.mu.Unlock()
	n := 0
	for c := range h.clients {
		if !c.audio {
			continue
		}
		select {
		case c.ch <- f:
			n++
		default:
		}
	}
	return n
}

// Status of the live overlay (preview clients excluded).
type Status struct {
	Clients      int   `json:"clients"`
	AudioClients int   `json:"audioClients"`
	Previews     int   `json:"previews"`
	LastSeen     int64 `json:"lastSeen,omitempty"`
}

func (h *Hub) Status() Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	var s Status
	cut := time.Now().Add(-10 * time.Second)
	for c := range h.clients {
		if c.preview {
			s.Previews++
			continue
		}
		if c.lastSeen.Before(cut) {
			continue
		}
		s.Clients++
		if c.audio {
			s.AudioClients++
		}
		if ms := c.lastSeen.UnixMilli(); ms > s.LastSeen {
			s.LastSeen = ms
		}
	}
	return s
}

// ServeSSE: GET /overlay/events?audio=1|0&preview=1
func (h *Hub) ServeSSE(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	c := &client{ch: make(chan []byte, 64), preview: q.Get("preview") == "1", lastSeen: time.Now()}
	c.audio = !c.preview && q.Get("audio") != "0"
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	h.mu.Lock()
	h.clients[c] = struct{}{}
	initial := make([][]byte, 0, len(h.last))
	for _, f := range h.last {
		initial = append(initial, f)
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
	}()
	fmt.Fprint(w, "retry: 2000\n\n")
	for _, f := range initial {
		w.Write(f)
	}
	fl.Flush()
	ping := time.NewTicker(3 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case f := <-c.ch:
			if _, err := w.Write(f); err != nil {
				return
			}
			fl.Flush()
		case <-ping.C:
			if _, err := fmt.Fprintf(w, "event: ping\ndata: %d\n\n", time.Now().UnixMilli()); err != nil {
				return
			}
			fl.Flush()
			h.mu.Lock()
			c.lastSeen = time.Now()
			h.mu.Unlock()
		}
	}
}

// ServeAudioDone: POST /overlay/audio-done?id=...
func (h *Hub) ServeAudioDone(w http.ResponseWriter, r *http.Request) {
	if h.AudioDone != nil {
		h.AudioDone(r.URL.Query().Get("id"))
	}
	w.WriteHeader(http.StatusNoContent)
}
