package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// hub fans server-sent events out to every open page.
type hub struct {
	mu        sync.Mutex
	subs      map[chan []byte]struct{}
	done      chan struct{}
	closeOnce sync.Once
}

func newHub() *hub {
	return &hub{
		subs: map[chan []byte]struct{}{},
		done: make(chan struct{}),
	}
}

// Close terminates all active SSE streams immediately so http.Server.Shutdown
// does not stall waiting for open EventSource connections (#995).
func (h *hub) Close() {
	if h == nil {
		return
	}
	h.closeOnce.Do(func() {
		if h.done != nil {
			close(h.done)
		}
	})
}

func (h *hub) send(kind string, data any) {
	b, err := json.Marshal(map[string]any{"type": kind, "data": data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs {
		select {
		case c <- b:
		default: // a slow page drops events; it refreshes on reconnect
		}
	}
}

func (h *hub) serve(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", 500)
		return
	}
	select {
	case <-h.done:
		return
	default:
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Connection", "keep-alive")
	c := make(chan []byte, 64)
	h.mu.Lock()
	h.subs[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, c)
		h.mu.Unlock()
	}()
	fmt.Fprint(w, ": hello\n\n")
	fl.Flush()
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-r.Context().Done():
			return
		case b := <-c:
			fmt.Fprintf(w, "data: %s\n\n", b)
			fl.Flush()
		case <-tick.C:
			fmt.Fprint(w, ": ping\n\n")
			fl.Flush()
		}
	}
}
