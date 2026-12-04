package server

import (
	"io"
	"maps"
	"net/http"
	"sync"
	"time"
)

type openReply struct {
	w     http.ResponseWriter
	every time.Duration

	header http.Header

	mu        sync.Mutex
	timer     *time.Timer
	committed bool
	stopped   bool
}

func keepOpen(w http.ResponseWriter, every time.Duration) *openReply {
	o := &openReply{w: w, every: every, header: w.Header().Clone()}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.timer = time.AfterFunc(every, o.fill)
	return o
}

func (o *openReply) Header() http.Header { return o.header }

func (o *openReply) WriteHeader(status int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.takeOver()
	if !o.committed {
		o.w.WriteHeader(status)
	}
}

func (o *openReply) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.takeOver()
	return o.w.Write(p)
}

func (o *openReply) shareHeaders(onFiller func(http.ResponseWriter)) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.committed {
		maps.Copy(o.w.Header(), o.header.Clone())
		onFiller(o.w)
	}
}

func (o *openReply) takeOver() {
	o.stopped = true
	o.timer.Stop()
	if !o.committed {
		h := o.w.Header()
		clear(h)
		maps.Copy(h, o.header)
	}
}

func (o *openReply) fill() {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stopped {
		return
	}
	if !o.committed {
		o.committed = true
		o.w.Header().Set("Content-Type", "application/json")
		o.w.WriteHeader(http.StatusOK)
	}
	if _, err := io.WriteString(o.w, "\n"); err != nil {
		return
	}
	if http.NewResponseController(o.w).Flush() != nil {
		return
	}
	o.timer.Reset(o.every)
}

func (o *openReply) stop() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.stopped = true
	o.timer.Stop()
}

func (o *openReply) sentOK() bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.committed
}
