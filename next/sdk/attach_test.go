package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type configured struct {
	mu   sync.Mutex
	got  []string
	seen chan struct{}
	fail func(settings string) error
}

func newConfigured() *configured { return &configured{seen: make(chan struct{}, 16)} }

func (c *configured) configure(_ context.Context, settings json.RawMessage) error {
	c.mu.Lock()
	c.got = append(c.got, string(settings))
	fail := c.fail
	c.mu.Unlock()
	c.seen <- struct{}{}
	if fail != nil {
		return fail(string(settings))
	}
	return nil
}

func (c *configured) wait(t *testing.T, n int) []string {
	t.Helper()
	for {
		c.mu.Lock()
		got := slices.Clone(c.got)
		c.mu.Unlock()
		if len(got) >= n {
			return got
		}
		select {
		case <-c.seen:
		case <-time.After(5 * time.Second):
			t.Fatalf("Configure got %q; want %d calls", got, n)
		}
	}
}

func attachConn(t *testing.T, socket string, settings string) (net.Conn, protocol.AttachFrame) {
	t.Helper()
	conn := dial(t, socket)
	t.Cleanup(func() { conn.Close() })
	call := protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpAttach, Settings: json.RawMessage(settings), Generation: 3}
	if err := protocol.WriteFrame(conn, call); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var reply protocol.AttachFrame
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	return conn, reply
}

func TestAttachDeliversSettingsInOrder(t *testing.T) {
	c := newConfigured()
	ext := Extension{ID: "test/sdk", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil }, Configure: c.configure}
	if ops := ext.operations(); !slices.Contains(ops, protocol.OpAttach) {
		t.Fatalf("operations %v lack attach", ops)
	}
	socket, _, _ := startServe(t, ext)
	big := `{"text":"` + strings.Repeat("y", 8<<10) + `"}`
	conn, reply := attachConn(t, socket, big)
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v, want attach.ready", reply)
	}
	for i, v := range []string{`{"n":1}`, `{"n":2}`, `{"n":3}`} {
		f := protocol.AttachFrame{Type: protocol.TypeConfigure, ID: "c-" + strconv.Itoa(i+2), Settings: json.RawMessage(v)}
		if err := protocol.WriteFrame(conn, f); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := protocol.WriteFrame(conn, protocol.AttachFrame{Type: "event", ID: "c-9"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	for got := c.wait(t, 2); ; got = c.wait(t, len(got)+1) {
		if got[len(got)-1] != `{"n":3}` {
			continue
		}
		if got[0] != big || !slices.IsSorted(got[1:]) || len(slices.Compact(slices.Clone(got))) != len(got) {
			t.Fatalf("Configure got %q; want the attach call's settings, then the changes in order, ending with the last", got)
		}
		return
	}
}

func TestSettingsChangedWhileConfigureRunsAreMergedIntoTheLatest(t *testing.T) {
	c := newConfigured()
	release := make(chan struct{})
	calls := 0
	c.fail = func(string) error {
		if calls++; calls == 2 {
			<-release
		}
		return nil
	}
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Configure: c.configure})
	conn, reply := attachConn(t, socket, `{"n":0}`)
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v, want attach.ready", reply)
	}
	const changes = 2000
	for i := 1; i <= changes; i++ {
		if i == 2 {
			c.wait(t, 2)
		}
		f := protocol.AttachFrame{Type: protocol.TypeConfigure, ID: "c-" + strconv.Itoa(i+1), Settings: json.RawMessage(`{"n":` + strconv.Itoa(i) + `}`)}
		if err := protocol.WriteFrame(conn, f); err != nil {
			t.Fatal(err)
		}
	}
	if err := protocol.WriteFrame(conn, protocol.AttachFrame{Type: "event", ID: "c-sync"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	c.wait(t, 3)
	time.Sleep(100 * time.Millisecond)
	c.mu.Lock()
	got := slices.Clone(c.got)
	c.mu.Unlock()
	want := []string{`{"n":0}`, `{"n":1}`, `{"n":` + strconv.Itoa(changes) + `}`}
	if !slices.Equal(got, want) {
		t.Fatalf("Configure got %d calls, ending %q; want %q: the changes sent while it ran merged into the last", len(got), got[max(0, len(got)-3):], want)
	}
}

func TestAttachRefusedByTheFirstConfigure(t *testing.T) {
	c := newConfigured()
	c.fail = func(string) error { return errors.New("the threshold is too high") }
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Configure: c.configure})
	_, reply := attachConn(t, socket, `{"threshold":900}`)
	if reply.Type != llm.EventError || reply.Error == nil || reply.Error.Message != "the threshold is too high" {
		t.Fatalf("attach reply %+v; want the error", reply)
	}
}

func TestAConfigureFrameBeforeReadyDoesNotReplaceTheAttachSettings(t *testing.T) {
	c := newConfigured()
	c.fail = func(s string) error {
		if s == `{"refuse":true}` {
			return errors.New("refused")
		}
		return nil
	}
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Configure: c.configure})
	conn := dial(t, socket)
	t.Cleanup(func() { conn.Close() })
	call := protocol.Call{Type: protocol.TypeCall, ID: "c-1", Op: protocol.OpAttach, Settings: json.RawMessage(`{"refuse":true}`)}
	var both bytes.Buffer
	if err := protocol.WriteFrame(&both, call); err != nil {
		t.Fatal(err)
	}
	if err := protocol.WriteFrame(&both, protocol.AttachFrame{Type: protocol.TypeConfigure, ID: "c-2", Settings: json.RawMessage(`{"ok":true}`)}); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(both.Bytes()); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var reply protocol.AttachFrame
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		t.Fatal(err)
	}
	if got := c.wait(t, 1); reply.Type != llm.EventError || got[0] != `{"refuse":true}` {
		t.Fatalf("reply %+v after Configure got %q; want the attach call's settings first, and their refusal", reply, got)
	}
}

func TestLaterConfigureErrorClosesTheConnection(t *testing.T) {
	var log lockedBuffer
	configureLogMu.Lock()
	old := configureLog
	configureLog = &log
	configureLogMu.Unlock()
	t.Cleanup(func() {
		configureLogMu.Lock()
		configureLog = old
		configureLogMu.Unlock()
	})
	c := newConfigured()
	c.fail = func(s string) error {
		if s == `{"bad":true}` {
			return errors.New("cannot use bad")
		}
		return nil
	}
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Configure: c.configure})
	conn, reply := attachConn(t, socket, `{}`)
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v", reply)
	}
	if err := protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeConfigure, ID: "c-2", Settings: json.RawMessage(`{"bad":true}`)}); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var f protocol.AttachFrame
	if err := protocol.ReadFrame(conn, &f); err == nil {
		t.Fatalf("read %+v; want the connection closed", f)
	} else if errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("the connection stayed open after Configure failed")
	}
	if !strings.Contains(log.String(), "configure: cannot use bad") {
		t.Errorf("log %q lacks the error", log.String())
	}
}

func TestAttachWithoutConfigureIsUnsupported(t *testing.T) {
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Generate: func(context.Context, Call, *Stream) error { return nil }})
	_, reply := attachConn(t, socket, `{}`)
	if reply.Type != llm.EventError || reply.Error == nil || reply.Error.Code != llm.CodeUnsupported {
		t.Fatalf("attach reply %+v; want unsupported", reply)
	}
}

func TestShutdownClosesTheAttachConnection(t *testing.T) {
	c := newConfigured()
	socket, stdin, done := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Configure: c.configure})
	attachConn(t, socket, `{}`)
	stdin.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(shutdownGrace / 2):
		t.Fatalf("Serve had not returned %s after stdin closed with the attach connection open", shutdownGrace/2)
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestBlockedConfigureEndsWhenCoreClosesTheConnection(t *testing.T) {
	entered, ended := make(chan struct{}), make(chan error, 1)
	configure := func(ctx context.Context, settings json.RawMessage) error {
		if string(settings) != `{"block":true}` {
			return nil
		}
		close(entered)
		<-ctx.Done()
		ended <- ctx.Err()
		return ctx.Err()
	}
	socket, _, _ := startServe(t, Extension{ID: "test/sdk", Version: "0.0.0", Configure: configure})
	conn, reply := attachConn(t, socket, `{}`)
	if reply.Type != protocol.TypeAttachReady {
		t.Fatalf("attach reply %+v", reply)
	}
	if err := protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeConfigure, ID: "c-2", Settings: json.RawMessage(`{"block":true}`)}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("Configure was not called with the configure frame")
	}
	conn.Close()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Configure's context ended with %v", err)
		}
	case <-time.After(shutdownGrace / 2):
		t.Fatal("a blocked Configure's context did not end when core closed the connection")
	}
}
