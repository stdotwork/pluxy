package halfopen

import (
	"io"
	"net"
	"sync"
	"testing"
)

type Relay struct {
	l      net.Listener
	target string

	mu     sync.Mutex
	frozen chan struct{}
	conns  []net.Conn
}

func Listen(t testing.TB, target string) *Relay {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &Relay{l: l, target: target, frozen: make(chan struct{})}
	t.Cleanup(r.close)
	go r.accept()
	return r
}

func (r *Relay) Addr() string { return r.l.Addr().String() }

func (r *Relay) Freeze() {
	r.mu.Lock()
	defer r.mu.Unlock()
	close(r.frozen)
	r.frozen = make(chan struct{})
}

func (r *Relay) accept() {
	for {
		in, err := r.l.Accept()
		if err != nil {
			return
		}
		out, err := net.Dial("tcp", r.target)
		if err != nil {
			_ = in.Close()
			continue
		}
		r.mu.Lock()
		frozen := r.frozen
		r.conns = append(r.conns, in, out)
		r.mu.Unlock()
		go carry(out, in, frozen)
		go carry(in, out, frozen)
	}
}

func carry(to, from net.Conn, frozen <-chan struct{}) {
	b := make([]byte, 32<<10)
	for {
		n, err := from.Read(b)
		select {
		case <-frozen:
			_, _ = io.Copy(io.Discard, from)
			return
		default:
		}
		if n > 0 {
			if _, werr := to.Write(b[:n]); werr != nil {
				err = werr
			}
		}
		if err != nil {
			_ = to.Close()
			_ = from.Close()
			return
		}
	}
}

func (r *Relay) close() {
	_ = r.l.Close()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.conns {
		_ = c.Close()
	}
}
