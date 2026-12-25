package server

import (
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

var keepAliveAfter = 15 * time.Second

var streamOpensAfter = 50 * time.Second

const (
	keepAliveComment = ": keep-alive\n\n"
	// Once a reply has headers, Codex 0.180 ends it when no event comes for its idle limit, and does
	// not count comments.
	keepAliveCodex   = "event: keepalive\ndata: " + keepAliveMessage + "\n\n"
	keepAliveMessage = `{"type":"keepalive"}`
)

func keepAliveFor(r *http.Request, format string) string {
	if format == llm.FormatOpenAIResponses && isCodexClient(r) {
		return keepAliveCodex
	}
	return keepAliveComment
}

func eventStreamHeaders(h http.Header, contentType string) {
	h.Set("Content-Type", contentType)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
}

type keepAlive struct {
	filler    string
	mu        sync.Mutex
	w         io.Writer
	rc        *http.ResponseController
	timer     *time.Timer
	framing   sseFraming
	lastWrite time.Time
	finished  bool
	stopped   bool
}

func startKeepAlive(w io.Writer, rc *http.ResponseController, filler string) *keepAlive {
	k := &keepAlive{filler: filler, w: w, rc: rc, lastWrite: time.Now()}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.timer = time.AfterFunc(keepAliveAfter, k.fire)
	return k
}

func (k *keepAlive) Write(p []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	n, err := k.w.Write(p)
	k.framing.note(p[:n])
	if n > 0 {
		k.lastWrite = time.Now()
	}
	if !k.finished && !k.stopped {
		k.timer.Reset(keepAliveAfter)
	}
	return n, err
}

func (k *keepAlive) Flush() error {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.rc.Flush()
}

func (k *keepAlive) fire() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.stopped || k.finished {
		return
	}
	if remaining := keepAliveAfter - time.Since(k.lastWrite); remaining > 0 {
		k.timer.Reset(remaining)
		return
	}
	if k.framing.atBoundary() {
		if _, err := io.WriteString(k.w, k.filler); err != nil {
			return
		}
		k.lastWrite = time.Now()
		if k.rc.Flush() != nil {
			return
		}
	}
	k.timer.Reset(keepAliveAfter)
}

func (k *keepAlive) finish() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.finished = true
	k.timer.Stop()
}

func (k *keepAlive) stop() {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.stopped = true
	k.timer.Stop()
}

type sseFraming struct {
	inside    bool
	lineBytes bool
	cr        bool
}

func (f *sseFraming) note(p []byte) {
	for _, b := range p {
		if f.cr {
			f.cr = false
			if b == '\n' {
				continue
			}
		}
		if b == '\n' || b == '\r' {
			f.inside = f.lineBytes
			f.lineBytes = false
			f.cr = b == '\r'
		} else {
			f.lineBytes = true
			f.inside = true
		}
	}
}

func (f *sseFraming) atBoundary() bool { return !f.inside }
