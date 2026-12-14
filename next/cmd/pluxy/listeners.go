package main

import (
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"sync"
)

type listenerSet struct {
	srv  *http.Server
	tls  bool
	errc chan<- error

	mu    sync.Mutex
	open  map[string]net.Listener
	shut  map[net.Listener]bool
	conns map[net.Conn]*connEntry
}

type connEntry struct {
	ln   net.Listener
	idle bool
}

type trackedListener struct {
	net.Listener
	set *listenerSet
}

func (l trackedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.set.mu.Lock()
	l.set.conns[c] = &connEntry{ln: l.Listener}
	l.set.mu.Unlock()
	return c, nil
}

func newListenerSet(srv *http.Server, tls bool, errc chan<- error) *listenerSet {
	s := &listenerSet{srv: srv, tls: tls, errc: errc, open: map[string]net.Listener{}, shut: map[net.Listener]bool{},
		conns: map[net.Conn]*connEntry{}}
	srv.ConnState = s.connState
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
	drop := e != nil && e.idle && s.shut[e.ln]
	s.mu.Unlock()
	if drop {
		c.Close()
	}
}

func (s *listenerSet) serve(ln net.Listener) {
	s.mu.Lock()
	s.open[ln.Addr().String()] = ln
	s.mu.Unlock()
	tracked := trackedListener{Listener: ln, set: s}
	go func() {
		var err error
		if s.tls {
			err = s.srv.ServeTLS(tracked, "", "")
		} else {
			err = s.srv.Serve(tracked)
		}
		s.mu.Lock()
		closed := s.shut[ln]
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
	delete(s.open, addr)
	s.shut[ln] = true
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
