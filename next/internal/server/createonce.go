package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	createReplayLifetime = 24 * time.Hour
	maxCreateReplays     = 10000
	maxCreateReplyBytes  = 1 << 20
	maxIdempotencyKey    = 255
	replayedHeader       = "Idempotent-Replayed"
)

type createOnce struct {
	mu      sync.Mutex
	entries map[[32]byte]*createEntry
	now     func() time.Time
}

type createEntry struct {
	done   chan struct{}
	kept   bool
	until  time.Time
	header http.Header
	body   []byte
}

func newCreateOnce() *createOnce {
	return &createOnce{entries: map[[32]byte]*createEntry{}, now: time.Now}
}

func idempotencyKey(r *http.Request) string {
	for _, name := range []string{"X-Idempotency-Key", "Idempotency-Key"} {
		if key := strings.TrimSpace(r.Header.Get(name)); key != "" {
			return key
		}
	}
	return ""
}

func (c *createOnce) wrap(h func(w http.ResponseWriter, r *http.Request, g *Generation)) func(w http.ResponseWriter, r *http.Request, g *Generation) {
	return func(w http.ResponseWriter, r *http.Request, g *Generation) {
		key := idempotencyKey(r)
		if key == "" || len(key) > maxIdempotencyKey {
			h(w, r, g)
			return
		}
		id := sha256.Sum256([]byte(clientToken(r, false) + "\x00" + r.Method + " " + r.URL.Path + "\x00" + key))
		for {
			e, first := c.claim(id)
			if e == nil {
				h(w, r, g)
				return
			}
			if first {
				c.serveFirst(w, r, g, h, id, e)
				return
			}
			select {
			case <-e.done:
			case <-r.Context().Done():
				return
			}
			if e.kept {
				for k, v := range e.header {
					if k != TraceHeader {
						w.Header()[k] = v
					}
				}
				w.Header().Set(replayedHeader, "true")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(e.body)
				return
			}
		}
	}
}

func (c *createOnce) claim(id [32]byte) (*createEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if e, ok := c.entries[id]; ok {
		if !e.kept || now.Before(e.until) {
			return e, false
		}
		delete(c.entries, id)
	}
	if len(c.entries) >= maxCreateReplays {
		for k, e := range c.entries {
			if e.kept && !now.Before(e.until) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxCreateReplays {
			return nil, false
		}
	}
	e := &createEntry{done: make(chan struct{})}
	c.entries[id] = e
	return e, true
}

func (c *createOnce) serveFirst(w http.ResponseWriter, r *http.Request, g *Generation, h func(w http.ResponseWriter, r *http.Request, g *Generation), id [32]byte, e *createEntry) {
	rec := &createRecorder{ResponseWriter: w}
	defer func() {
		c.mu.Lock()
		if rec.status >= 200 && rec.status <= 299 && !rec.over {
			e.kept, e.until = true, c.now().Add(createReplayLifetime)
			e.header, e.body = rec.header, rec.body.Bytes()
		} else {
			delete(c.entries, id)
		}
		c.mu.Unlock()
		close(e.done)
	}()
	h(rec, r.WithContext(context.WithoutCancel(r.Context())), g)
}

type createRecorder struct {
	http.ResponseWriter
	status int
	header http.Header
	body   bytes.Buffer
	over   bool
}

func (w *createRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.header = w.ResponseWriter.Header().Clone()
		w.header.Del("Content-Length")
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *createRecorder) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.body.Len()+len(p) > maxCreateReplyBytes {
		w.over = true
	} else if !w.over {
		w.body.Write(p)
	}
	return w.ResponseWriter.Write(p)
}

func (w *createRecorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
