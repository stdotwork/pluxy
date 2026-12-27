package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
)

const (
	firstRequestWait = time.Second
	swapWait         = 500 * time.Millisecond
	swapBackWait     = 5 * time.Second
)

type listenerSet struct {
	srv  *http.Server
	tls  bool
	errc chan<- error

	mu    sync.Mutex
	kept  net.Listener
	ended map[net.Listener]chan struct{}
	open  map[string]net.Listener
	conns map[net.Conn]*connEntry
}

type connEntry struct {
	ln     net.Listener
	idle   bool
	served atomic.Bool
}

type connEntryKey struct{}

type trackedListener struct {
	net.Listener
	set *listenerSet
}

func (l trackedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil && l.isKept() {
		return nil, net.ErrClosed
	}
	if err != nil {
		return nil, err
	}
	l.set.mu.Lock()
	l.set.conns[c] = &connEntry{ln: l.Listener}
	l.set.mu.Unlock()
	return c, nil
}

func (l trackedListener) Close() error {
	if l.isKept() {
		return nil
	}
	return l.Listener.Close()
}

func (l trackedListener) isKept() bool {
	l.set.mu.Lock()
	defer l.set.mu.Unlock()
	return l.set.kept == l.Listener
}

func newListenerSet(srv *http.Server, tls bool, errc chan<- error) *listenerSet {
	s := &listenerSet{srv: srv, tls: tls, errc: errc, open: map[string]net.Listener{},
		conns: map[net.Conn]*connEntry{}, ended: map[net.Listener]chan struct{}{}}
	srv.ConnState = s.connState
	connContext, handler := srv.ConnContext, srv.Handler
	srv.ConnContext = func(ctx context.Context, c net.Conn) context.Context {
		if connContext != nil {
			ctx = connContext(ctx, c)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return context.WithValue(ctx, connEntryKey{}, s.conns[rawConn(c)])
	}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if e, _ := r.Context().Value(connEntryKey{}).(*connEntry); e != nil {
			e.served.Store(true)
		}
		handler.ServeHTTP(w, r)
	})
	return s
}

func rawConn(c net.Conn) net.Conn {
	if tc, ok := c.(*tls.Conn); ok {
		return tc.NetConn()
	}
	return c
}

func (s *listenerSet) connState(c net.Conn, state http.ConnState) {
	raw := rawConn(c)
	s.mu.Lock()
	e := s.conns[raw]
	switch {
	case e == nil:
	case state == http.StateClosed || state == http.StateHijacked:
		delete(s.conns, raw)
		e = nil
	default:
		e.idle = state == http.StateIdle
	}
	drop := e != nil && e.idle && s.ended[e.ln] == nil
	s.mu.Unlock()
	if drop {
		c.Close()
	}
}

func (s *listenerSet) serve(ln net.Listener) {
	s.mu.Lock()
	s.open[ln.Addr().String()] = ln
	ended := make(chan struct{})
	s.ended[ln] = ended
	s.mu.Unlock()
	tracked := trackedListener{Listener: ln, set: s}
	go func() {
		var err error
		if s.tls {
			err = s.srv.ServeTLS(tracked, "", "")
		} else {
			err = s.srv.Serve(tracked)
		}
		close(ended)
		s.mu.Lock()
		closed := s.ended[ln] == nil
		s.mu.Unlock()
		if closed {
			return
		}
		s.errc <- err
	}()
}

func (s *listenerSet) Listen(addr string) (string, error) {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	s.serve(ln)
	return ln.Addr().String(), nil
}

func (s *listenerSet) Close(addr string) error {
	s.mu.Lock()
	ln, ok := s.open[addr]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("core does not answer on %s", addr)
	}
	if len(s.open) == 1 {
		s.mu.Unlock()
		return fmt.Errorf("%s is the only address core answers on", addr)
	}
	return s.endLocked(addr, ln)
}

func (s *listenerSet) Swap(bound, addr string) (string, error) {
	if runtime.GOOS == "windows" {
		return "", errors.ErrUnsupported
	}
	s.mu.Lock()
	old, ok := s.open[bound]
	if !ok {
		s.mu.Unlock()
		return "", fmt.Errorf("core does not answer on %s", bound)
	}
	if err := s.endLocked(bound, old); err != nil {
		log.Printf("closing the listener on %s: %v", bound, err)
	}
	now, err := core.ListenOnceFree(swapWait, func() (string, error) { return s.Listen(addr) })
	if err == nil {
		return now, nil
	}
	if _, back := core.ListenOnceFree(swapBackWait, func() (string, error) { return s.Listen(bound) }); back != nil {
		s.errc <- fmt.Errorf("no longer listening on %s: %w", bound, back)
	}
	return "", err
}

func (s *listenerSet) endLocked(addr string, ln net.Listener) error {
	delete(s.open, addr)
	delete(s.ended, ln)
	var idle []net.Conn
	for c, e := range s.conns {
		if e.ln == ln && e.idle {
			idle = append(idle, c)
		}
	}
	s.mu.Unlock()
	err := ln.Close()
	for _, c := range idle {
		c.Close()
	}
	return err
}

func (s *listenerSet) Addrs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.open))
	for a := range s.open {
		out = append(out, a)
	}
	return out
}

func (s *listenerSet) listener(addr string, fallback net.Listener) net.Listener {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ln, ok := s.open[addr]; ok {
		return ln
	}
	if len(s.open) == 1 {
		for _, ln := range s.open {
			return ln
		}
	}
	return fallback
}

func (s *listenerSet) keep(ln net.Listener) net.Listener {
	tl, ok := ln.(*net.TCPListener)
	if !ok {
		return nil
	}
	s.mu.Lock()
	ended := s.ended[ln]
	if ended == nil {
		s.mu.Unlock()
		return nil
	}
	s.kept = ln
	s.mu.Unlock()
	_ = tl.SetDeadline(time.Unix(1, 0))
	<-ended
	for until := time.Now().Add(firstRequestWait); s.awaitsFirstRequest() && time.Now().Before(until); {
		time.Sleep(5 * time.Millisecond)
	}
	return ln
}

func (s *listenerSet) awaitsFirstRequest() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.conns {
		if !e.idle && !e.served.Load() {
			return true
		}
	}
	return false
}

func listenAgain(kept net.Listener, addr string) (net.Listener, error) {
	if kept == nil {
		return listen(addr, -1)
	}
	if tl, ok := kept.(*net.TCPListener); ok && opens(addr, tl.Addr().(*net.TCPAddr)) {
		return tl, tl.SetDeadline(time.Time{})
	}
	kept.Close()
	return listen(addr, -1)
}

func opens(addr string, bound *net.TCPAddr) bool {
	want, err := net.ResolveTCPAddr("tcp", addr)
	if err != nil || want.Port != 0 && want.Port != bound.Port {
		return false
	}
	if want.IP == nil {
		want.IP = net.IPv6unspecified
	}
	return want.IP.Equal(bound.IP)
}
