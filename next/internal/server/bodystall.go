package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"time"
)

type bodyDeadlineKey struct{}

type bodyDeadline struct {
	mu       sync.Mutex
	rc       *http.ResponseController
	stall    time.Duration
	aborted  bool
	deadline time.Time
}

func WithBodyStall(next http.Handler, stall time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if stall > 0 && r.Body != nil && r.Body != http.NoBody {
			d := &bodyDeadline{rc: http.NewResponseController(w), stall: stall}
			r = r.WithContext(context.WithValue(r.Context(), bodyDeadlineKey{}, d))
			r.Body = &stallingBody{ReadCloser: r.Body, d: d}
		}
		next.ServeHTTP(w, r)
	})
}

func (d *bodyDeadline) set(at func() time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.aborted {
		d.deadline = at()
		_ = d.rc.SetReadDeadline(d.deadline)
	}
}

func (d *bodyDeadline) abort() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.aborted = true
	_ = d.rc.SetReadDeadline(time.Now())
}

func stalled(r *http.Request, err error) bool {
	d, ok := r.Context().Value(bodyDeadlineKey{}).(*bodyDeadline)
	if !ok || !errors.Is(err, os.ErrDeadlineExceeded) {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.deadline.IsZero() && !time.Now().Before(d.deadline)
}

func abortBodyRead(w http.ResponseWriter, r *http.Request) {
	if d, ok := r.Context().Value(bodyDeadlineKey{}).(*bodyDeadline); ok {
		d.abort()
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now())
}

type stallingBody struct {
	io.ReadCloser
	d *bodyDeadline
}

func (b *stallingBody) Read(p []byte) (int, error) {
	b.d.set(func() time.Time { return time.Now().Add(b.d.stall) })
	n, err := b.ReadCloser.Read(p)
	if err == io.EOF {
		b.d.set(func() time.Time { return time.Time{} })
	}
	return n, err
}
