package sdk

import (
	"net"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

type slowToClose struct {
	net.Listener
	closing chan struct{}
	began   atomic.Bool
	free    atomic.Bool
}

func (s *slowToClose) Close() error {
	if !s.began.CompareAndSwap(false, true) {
		return net.ErrClosed
	}
	close(s.closing)
	time.Sleep(50 * time.Millisecond)
	err := s.Listener.Close()
	s.free.Store(true)
	return err
}

func TestCallbackCloseWaitsForAPortTheServerIsClosing(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := &slowToClose{Listener: ln, closing: make(chan struct{})}
	l := &CallbackListener{srv: &http.Server{}, closing: make(chan struct{})}
	if err := l.srv.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	l.serve(port)
	<-port.closing
	l.Close()
	if !port.free.Load() {
		t.Error("Close returned while the server was still closing the port")
	}
}
