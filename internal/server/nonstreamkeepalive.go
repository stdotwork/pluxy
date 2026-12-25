package server

import (
	"io"
	"maps"
	"net/http"
	"sync"
	"time"
)

type openReply struct {
	w      http.ResponseWriter
	first  time.Duration
	every  time.Duration
	filler string
	opened func(http.Header)

	header http.Header

	mu        sync.Mutex
	timer     *time.Timer
	armed     int
	committed bool
	stopped   bool
}

func keepOpen(w http.ResponseWriter, every time.Duration) *openReply {
	o := &openReply{w: w, first: every, every: every, filler: "\n", header: w.Header().Clone(),
		opened: func(h http.Header) { h.Set("Content-Type", "application/json") }}
	o.keepAlive(true)
	return o
}

func keepStreamOpen(w http.ResponseWriter, filler string, opened func(http.Header)) *openReply {
	o := &openReply{w: w, first: streamOpensAfter, every: keepAliveAfter, filler: filler, header: w.Header().Clone(), opened: opened}
	o.keepAlive(true)
	return o
}

func (o *openReply) Unwrap() http.ResponseWriter { return o.w }

func (o *openReply) claim() (opened bool) {
	if o == nil {
		return false
	}
	o.stop()
	return o.sentOK()
}

func (o *openReply) keepAlive(on bool) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stopped || o.committed || on && o.timer != nil {
		return
	}
	o.armed++
	if o.timer != nil {
		o.timer.Stop()
		o.timer = nil
	}
	if on {
		armed := o.armed
		o.timer = time.AfterFunc(o.first, func() { o.fill(armed) })
	}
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
	if o.timer != nil {
		o.timer.Stop()
	}
	if !o.committed {
		h := o.w.Header()
		clear(h)
		maps.Copy(h, o.header)
	}
}

func (o *openReply) fill(armed int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.stopped || armed != o.armed {
		return
	}
	if !o.committed {
		o.committed = true
		o.opened(o.w.Header())
		o.w.WriteHeader(http.StatusOK)
	}
	if _, err := io.WriteString(o.w, o.filler); err != nil {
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
	if o.timer != nil {
		o.timer.Stop()
	}
}

func (o *openReply) sentOK() bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.committed
}
