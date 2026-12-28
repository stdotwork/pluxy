package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"io"
	"mime"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/wirecase"
)

const (
	createReplayLifetime = 24 * time.Hour
	maxCreateReplays     = 10000
	maxCreateReplyBytes  = 64 << 10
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
	body   [32]byte
	kept   bool
	until  time.Time
	status int
	header http.Header
	reply  []byte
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
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxRequestBody))
		if err != nil {
			r.Body = io.NopCloser(io.MultiReader(bytes.NewReader(raw), r.Body))
			h(w, r, g)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		id := sha256.Sum256([]byte(clientToken(r, false) + "\x00" + r.Method + " " + r.URL.Path + "\x00" + key))
		body := createBodyHash(r.Header.Get("Content-Type"), raw)
		for {
			e, first := c.claim(id, body)
			switch {
			case e == nil:
				h(w, r, g)
				return
			case first:
				c.serveFirst(w, r, g, h, id, e)
				return
			case e.body != body:
				clientFormat{}.writeError(w, &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusUnprocessableEntity, Scope: llm.ScopeRequest,
					Message: "this idempotency key was already used with a different request body"})
				return
			}
			select {
			case <-e.done:
			case <-r.Context().Done():
				noteClientLeft(r)
				clientFormat{}.writeError(w, cancelledError())
				return
			}
			if e.kept {
				for k, v := range e.header {
					w.Header()[k] = v
				}
				w.Header().Set(replayedHeader, "true")
				w.WriteHeader(e.status)
				_, _ = w.Write(e.reply)
				return
			}
		}
	}
}

func (c *createOnce) claim(id, body [32]byte) (*createEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if e, ok := c.entries[id]; ok {
		if !e.kept || now.Before(e.until) {
			return e, false
		}
		delete(c.entries, id)
	}
	if len(c.entries) >= maxCreateReplays && !c.evictOldest() {
		return nil, false
	}
	e := &createEntry{done: make(chan struct{}), body: body}
	c.entries[id] = e
	return e, true
}

func (c *createOnce) evictOldest() bool {
	var oldest [32]byte
	var found *createEntry
	for k, e := range c.entries {
		if e.kept && (found == nil || e.until.Before(found.until)) {
			oldest, found = k, e
		}
	}
	if found == nil {
		return false
	}
	delete(c.entries, oldest)
	return true
}

func (c *createOnce) serveFirst(w http.ResponseWriter, r *http.Request, g *Generation, h func(w http.ResponseWriter, r *http.Request, g *Generation), id [32]byte, e *createEntry) {
	rec := &createRecorder{ResponseWriter: w, before: w.Header().Clone()}
	outcome := &createOutcome{}
	defer func() {
		c.mu.Lock()
		if (rec.status >= 200 && rec.status <= 299 || outcome.unsure.Load()) && !rec.over {
			e.kept, e.until = true, c.now().Add(createReplayLifetime)
			e.status, e.header, e.reply = rec.status, rec.header, rec.body.Bytes()
		} else {
			delete(c.entries, id)
		}
		c.mu.Unlock()
		close(e.done)
	}()
	h(rec, r.WithContext(context.WithValue(context.WithoutCancel(r.Context()), createOutcomeKey{}, outcome)), g)
}

type createOutcome struct {
	attempted atomic.Bool
	unsure    atomic.Bool
}

type createOutcomeKey struct{}

func createOutcomeOf(r *http.Request) *createOutcome {
	o, _ := r.Context().Value(createOutcomeKey{}).(*createOutcome)
	return o
}

func (o *createOutcome) attempt() {
	if o != nil {
		o.attempted.Store(true)
	}
}

func (o *createOutcome) failed(e *llm.Error) {
	if o != nil && o.attempted.Load() && route.MayHaveRun(e) {
		o.unsure.Store(true)
	}
}

func createBodyHash(contentType string, raw []byte) [32]byte {
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || !wirecase.IsMediaType(contentType, "multipart/form-data") || params["boundary"] == "" {
		return sha256.Sum256(raw)
	}
	marker := []byte("--" + params["boundary"])
	newline := []byte("\r\n")
	h := sha256.New()
	var size [8]byte
	start, end := 0, 0
	for line := range bytes.Lines(raw) {
		offset := end
		end += len(line)
		tail, ok := bytes.CutPrefix(line, marker)
		if !ok || start != 0 && !bytes.HasSuffix(raw[:offset], newline) {
			continue
		}
		tail, last := bytes.CutPrefix(tail, []byte("--"))
		tail = bytes.TrimLeft(tail, " \t")
		if start == 0 && bytes.Equal(tail, []byte("\n")) {
			newline = tail
		}
		if !bytes.Equal(tail, newline) && !(last && len(tail) == 0) {
			continue
		}
		binary.BigEndian.PutUint64(size[:], uint64(offset-start))
		h.Write(size[:])
		h.Write(raw[start:offset])
		start = offset + len(marker)
		if last {
			break
		}
	}
	h.Write(raw[start:])
	var sum [32]byte
	h.Sum(sum[:0])
	return sum
}

type createRecorder struct {
	http.ResponseWriter
	before http.Header
	status int
	header http.Header
	body   bytes.Buffer
	over   bool
}

func (w *createRecorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
		w.header = http.Header{}
		for k, v := range w.ResponseWriter.Header() {
			if _, set := w.before[k]; !set && k != TraceHeader && k != "Content-Length" {
				w.header[k] = v
			}
		}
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
