package web

import (
	"net/http"
	"slices"
	"sort"
	"sync"

	"pocketdeploy/internal/packet"
)

type failedKey struct {
	path   string
	status int
}

// requestTracker records only sanitized local failed HTTP requests (status >= 400).
// It never stores query strings, headers, cookies, or body bytes.
type requestTracker struct {
	mu      sync.Mutex
	entries map[failedKey]int
}

func newRequestTracker() *requestTracker {
	return &requestTracker{entries: make(map[failedKey]int)}
}

func (t *requestTracker) record(rawPath string, status int) {
	if t == nil || status < 400 || status > 599 {
		return
	}
	clean := packet.SanitizeRoute(rawPath)
	if clean == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.entries == nil {
		t.entries = make(map[failedKey]int)
	}
	key := failedKey{path: clean, status: status}
	if _, exists := t.entries[key]; exists {
		t.entries[key]++
		return
	}
	if len(t.entries) >= packet.MaxFailedRequests {
		return
	}
	t.entries[key] = 1
}

func (t *requestTracker) snapshot() []packet.FailedRequest {
	if t == nil {
		return []packet.FailedRequest{}
	}
	t.mu.Lock()
	out := make([]packet.FailedRequest, 0, len(t.entries))
	for k, count := range t.entries {
		out = append(out, packet.FailedRequest{
			Path:   k.path,
			Status: k.status,
			Count:  count,
		})
	}
	t.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Status < out[j].Status
	})
	return out
}

func (t *requestTracker) clear() {
	if t == nil {
		return
	}
	t.mu.Lock()
	clear(t.entries)
	t.mu.Unlock()
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (sr *statusRecorder) WriteHeader(code int) {
	if !sr.wrote {
		sr.status = code
		sr.wrote = true
	}
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(p []byte) (int, error) {
	if !sr.wrote {
		sr.status = http.StatusOK
		sr.wrote = true
	}
	return sr.ResponseWriter.Write(p)
}

func (sr *statusRecorder) statusCode() int {
	if !sr.wrote {
		return http.StatusOK
	}
	return sr.status
}

func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

func cloneNotes(src []note) []note {
	out := make([]note, len(src))
	for i, n := range src {
		if n.Spot != nil {
			pt := *n.Spot
			n.Spot = &pt
		}
		if n.Diagnostics != nil {
			d := *n.Diagnostics
			if d.FailedRequests != nil {
				d.FailedRequests = slices.Clone(d.FailedRequests)
			}
			n.Diagnostics = &d
		}
		out[i] = n
	}
	return out
}

func maxNoteID(notes []note) int {
	maxID := 0
	for _, n := range notes {
		if n.ID > maxID {
			maxID = n.ID
		}
	}
	return maxID
}

func countOpenNotes(notes []note) int {
	open := 0
	for _, n := range notes {
		if !n.Resolved {
			open++
		}
	}
	return open
}
