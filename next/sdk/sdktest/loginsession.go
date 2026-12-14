package sdktest

import (
	"context"
	"errors"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
)

// LoginSession stands in for core in a login run in the test's own process: it keeps each
// prompt the login sends, and hands the login the inputs Send gives it.
type LoginSession struct {
	prompts chan protocol.Prompt
	inputs  chan map[string]string
}

func NewLoginSession() *LoginSession {
	return &LoginSession{prompts: make(chan protocol.Prompt, 64), inputs: make(chan map[string]string)}
}

func (s *LoginSession) Prompt(p protocol.Prompt) error {
	select {
	case s.prompts <- p:
		return nil
	default:
		return errors.New("sdktest: the test read none of the last 64 prompts")
	}
}

func (s *LoginSession) Input(ctx context.Context) (map[string]string, error) {
	select {
	case in := <-s.inputs:
		return in, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Send gives the login one input, as core does with login.input, and waits until the login
// takes it.
func (s *LoginSession) Send(t testing.TB, in map[string]string) {
	t.Helper()
	select {
	case s.inputs <- in:
	case <-time.After(10 * time.Second):
		t.Fatalf("the login took no input within 10s")
	}
}

// NextPrompt waits for the login's next prompt.
func (s *LoginSession) NextPrompt(t testing.TB) protocol.Prompt {
	t.Helper()
	select {
	case p := <-s.prompts:
		return p
	case <-time.After(10 * time.Second):
		t.Fatalf("the login sent no prompt within 10s")
		return protocol.Prompt{}
	}
}

// FreePort returns a port on 127.0.0.1 that nothing listened on a moment ago.
func FreePort(t testing.TB) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// HoldPort listens on a free port of 127.0.0.1 until the test ends, and returns the port.
func HoldPort(t testing.TB) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l.Addr().(*net.TCPAddr).Port
}

// PortFree reports whether nothing listens on port of 127.0.0.1.
func PortFree(port int) bool {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		return false
	}
	l.Close()
	return true
}

// WaitPortFree fails the test unless port of 127.0.0.1 is free within 5 seconds.
func WaitPortFree(t testing.TB, port int, what string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !PortFree(port); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("port %d is still held %s", port, what)
		}
	}
}

// EndingLoginSession is a LoginSession that also takes OnEnd hooks, as a login served by core
// does: End runs them, as core's login.end frame does.
type EndingLoginSession struct {
	*LoginSession
	mu    sync.Mutex
	hooks []func(*protocol.LoginEnd)
}

func NewEndingLoginSession() *EndingLoginSession {
	return &EndingLoginSession{LoginSession: NewLoginSession()}
}

func (s *EndingLoginSession) OnEnd(f func(*protocol.LoginEnd)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks = append(s.hooks, f)
}

// End tells the login how it ended; nil stands for a core that sent no outcome.
func (s *EndingLoginSession) End(end *protocol.LoginEnd) {
	s.mu.Lock()
	hooks := s.hooks
	s.mu.Unlock()
	for _, f := range hooks {
		f(end)
	}
}
