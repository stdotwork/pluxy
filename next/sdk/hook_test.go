package sdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func captureHookLog(t *testing.T) *lockedBuffer {
	t.Helper()
	var log lockedBuffer
	hookLogMu.Lock()
	old := hookLog
	hookLog = &log
	hookLogMu.Unlock()
	t.Cleanup(func() {
		hookLogMu.Lock()
		hookLog = old
		hookLogMu.Unlock()
	})
	return &log
}

type hookConn struct {
	t    *testing.T
	conn net.Conn
	n    int
}

func openHook(t *testing.T, socket string) *hookConn {
	t.Helper()
	conn := dial(t, socket)
	t.Cleanup(func() { conn.Close() })
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "h-0", Op: protocol.OpHook}); err != nil {
		t.Fatal(err)
	}
	return &hookConn{t: t, conn: conn}
}

func (h *hookConn) send(call protocol.HookCall, body []byte) string {
	h.t.Helper()
	h.n++
	call.Type, call.ID, call.BodyBytes = protocol.TypeHookCall, "h-"+strconv.Itoa(h.n), len(body)
	if err := protocol.WriteFrame(h.conn, call); err != nil {
		h.t.Fatal(err)
	}
	if len(body) > 0 {
		if err := protocol.WriteRaw(h.conn, body); err != nil {
			h.t.Fatal(err)
		}
	}
	return call.ID
}

func (h *hookConn) result() (protocol.HookResult, []byte, error) {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer h.conn.SetReadDeadline(time.Time{})
	var res protocol.HookResult
	if err := protocol.ReadFrame(h.conn, &res); err != nil {
		return res, nil, err
	}
	if res.BodyBytes == 0 {
		return res, nil, nil
	}
	body, err := protocol.ReadRaw(h.conn, res.BodyBytes)
	return res, body, err
}

func (h *hookConn) call(call protocol.HookCall, body []byte) (protocol.HookResult, []byte) {
	h.t.Helper()
	id := h.send(call, body)
	res, out, err := h.result()
	if err != nil {
		h.t.Fatalf("reading the result of %s: %v", id, err)
	}
	if res.Type != protocol.TypeHookResult || res.ID != id {
		h.t.Fatalf("result %+v, want a %s frame for %s", res, protocol.TypeHookResult, id)
	}
	return res, out
}

func (h *hookConn) wantClosed() {
	h.t.Helper()
	_ = h.conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var b [1]byte
	if _, err := h.conn.Read(b[:]); !errors.Is(err, io.EOF) && !connReset(err) {
		h.t.Fatalf("the connection: read error %v, want it closed", err)
	}
}

func connReset(err error) bool {
	if runtime.GOOS == "windows" {
		return errors.Is(err, syscall.Errno(10054))
	}
	return errors.Is(err, syscall.ECONNRESET)
}

func hookExt(hooks map[string]HookHandler) Extension {
	return Extension{ID: "test/sdk", Version: "0.0.0", Hooks: hooks}
}

func TestHooksAreListedAsAnOperation(t *testing.T) {
	if ops := hookExt(nil).operations(); slices.Contains(ops, protocol.OpHook) {
		t.Errorf("an extension with no hooks lists %v", ops)
	}
	ext := hookExt(map[string]HookHandler{"a": func(context.Context, *HookCall) (*HookResult, error) { return Continue(), nil }})
	if ops := ext.operations(); !slices.Contains(ops, protocol.OpHook) {
		t.Errorf("operations %v lack %s", ops, protocol.OpHook)
	}
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "d-1", Op: protocol.OpDescribe}); err != nil {
		t.Fatal(err)
	}
	var reply protocol.Reply
	if err := protocol.ReadFrame(conn, &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Info == nil || !slices.Contains(reply.Info.Operations, protocol.OpHook) || reply.Info.ProtocolMinor < 41 {
		t.Errorf("describe says %+v; want the hook operation and protocol minor 41 or more", reply.Info)
	}
}

func TestHookReplaceRoundTripsTheBody(t *testing.T) {
	gotc := make(chan HookCall, 1)
	ext := hookExt(map[string]HookHandler{"swap": func(_ context.Context, call *HookCall) (*HookResult, error) {
		gotc <- *call
		return Replace(bytes.ReplaceAll(call.Body, []byte("cat"), []byte("dog"))), nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	big := append([]byte(`{"pet":"cat","pad":"`), bytes.Repeat([]byte("x"), 3<<20)...)
	big = append(big, `"}`...)
	call := protocol.HookCall{Hook: "swap", Phase: protocol.HookPhaseRequest, Mode: protocol.HookTransform, BudgetMS: 5000,
		Request: protocol.HookRequest{ID: "r-1", Entry: "generate", Format: llm.FormatOpenAIChat, Model: "m", Stream: true, Size: len(big), Headers: map[string]string{"x-a": "b"}}}
	res, body := h.call(call, big)
	if res.Action != protocol.HookReplace || res.BodyBytes != len(big) || !bytes.HasPrefix(body, []byte(`{"pet":"dog","pad":"`)) || len(body) != len(big) {
		t.Fatalf("result %+v with a %d-byte body; want replace with the body's cat changed to dog", res, len(body))
	}
	got := <-gotc
	if got.ID != "h-1" || got.Hook != "swap" || got.Phase != protocol.HookPhaseRequest || got.Mode != protocol.HookTransform ||
		got.Request.ID != "r-1" || got.Request.Format != llm.FormatOpenAIChat || got.Request.Headers["x-a"] != "b" || !got.Request.Stream || got.BudgetMS != 5000 || len(got.Body) != len(big) {
		t.Errorf("the handler got %+v", got)
	}
}

func TestHookRefuse(t *testing.T) {
	ext := hookExt(map[string]HookHandler{"gate": func(_ context.Context, call *HookCall) (*HookResult, error) {
		if got := string(call.Fields["messages.last"]); got != `{"role":"user"}` {
			return nil, errors.New("fields " + got)
		}
		if call.Body != nil {
			return nil, errors.New("a body for a hook that gets none")
		}
		return Refuse(451, "legal", "not for you"), nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	res, body := h.call(protocol.HookCall{Hook: "gate", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate,
		Fields: map[string]json.RawMessage{"messages.last": json.RawMessage(`{"role":"user"}`)}}, nil)
	if res.Action != protocol.HookRefuse || res.Status != 451 || res.Code != "legal" || res.Message != "not for you" || res.BodyBytes != 0 || body != nil {
		t.Errorf("result %+v with body %q", res, body)
	}
}

func TestHookSetHeadersAndRemoveOne(t *testing.T) {
	ext := hookExt(map[string]HookHandler{"hdr": func(_ context.Context, call *HookCall) (*HookResult, error) {
		if call.Account == nil || call.Account.ID != "acct" || call.Account.Provider != "pluxy/x" || call.Account.Model != "m" {
			return nil, errors.New("account")
		}
		return SetHeaders(map[string]string{"x-team": "red", "x-drop": ""}), nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	res, _ := h.call(protocol.HookCall{Hook: "hdr", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookTransform,
		Account: &protocol.HookAccount{ID: "acct", Provider: "pluxy/x", Model: "m"}}, nil)
	if res.Action != protocol.HookContinue || len(res.Headers) != 2 || res.Headers["x-team"] != "red" || res.Headers["x-drop"] != "" {
		t.Errorf("result %+v", res)
	}
	raw, _ := json.Marshal(res)
	if !strings.Contains(string(raw), `"x-drop":""`) {
		t.Errorf("the empty header value is not on the wire: %s", raw)
	}
}

func TestHookEvents(t *testing.T) {
	var mu sync.Mutex
	var seen []llm.Event
	ext := hookExt(map[string]HookHandler{"tap": func(_ context.Context, call *HookCall) (*HookResult, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, call.Events...)
		return Continue(), nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	h.call(protocol.HookCall{Hook: "tap", Phase: protocol.HookPhaseReply, Mode: protocol.HookObserve,
		Events: []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "m"}}, {Type: llm.EventTextDelta, Delta: "hi"}}}, nil)
	h.call(protocol.HookCall{Hook: "tap", Phase: protocol.HookPhaseReply, Mode: protocol.HookObserve,
		Events: []llm.Event{{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}}}, nil)
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 3 || seen[1].Delta != "hi" || seen[2].Type != llm.EventFinish {
		t.Errorf("the handler saw %+v", seen)
	}
}

func TestHookConnectionServesCallsInOrder(t *testing.T) {
	ext := hookExt(map[string]HookHandler{"echo": func(_ context.Context, call *HookCall) (*HookResult, error) {
		return Refuse(400, call.ID, call.Request.ID), nil
	}})
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	for i := 1; i <= 50; i++ {
		res, _ := h.call(protocol.HookCall{Hook: "echo", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, Request: protocol.HookRequest{ID: "r-" + strconv.Itoa(i)}}, nil)
		if res.Code != "h-"+strconv.Itoa(i) || res.Message != "r-"+strconv.Itoa(i) {
			t.Fatalf("call %d: result %+v", i, res)
		}
	}
}

func TestHookConnectionsRunConcurrently(t *testing.T) {
	const conns = 6
	arrived := make(chan struct{}, conns)
	release := make(chan struct{})
	ext := hookExt(map[string]HookHandler{"hold": func(ctx context.Context, call *HookCall) (*HookResult, error) {
		arrived <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return Continue(), nil
	}})
	socket, _, _ := startServe(t, ext)
	hs := make([]*hookConn, conns)
	for i := range hs {
		hs[i] = openHook(t, socket)
		hs[i].send(protocol.HookCall{Hook: "hold", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil)
	}
	for range hs {
		select {
		case <-arrived:
		case <-time.After(5 * time.Second):
			t.Fatal("the connections' calls did not all run at once")
		}
	}
	close(release)
	for i, h := range hs {
		if res, _, err := h.result(); err != nil || res.Action != protocol.HookContinue {
			t.Errorf("connection %d: %+v, %v", i, res, err)
		}
	}
}

func TestHookFailureClosesTheConnectionAndLogsOneLine(t *testing.T) {
	for _, tc := range []struct {
		name    string
		hook    string
		handler HookHandler
		want    string
	}{
		{"an error", "bad", func(context.Context, *HookCall) (*HookResult, error) { return nil, errors.New("it broke") }, "hook bad: it broke"},
		{"a panic", "bad", func(context.Context, *HookCall) (*HookResult, error) { panic("boom") }, "hook bad: the handler panicked: boom"},
		{"no result", "bad", func(context.Context, *HookCall) (*HookResult, error) { return nil, nil }, "hook bad: the handler returned no result"},
		{"an unknown hook", "other", func(context.Context, *HookCall) (*HookResult, error) { return Continue(), nil }, `hook other: no handler for hook "other"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := captureHookLog(t)
			socket, _, _ := startServe(t, hookExt(map[string]HookHandler{"bad": tc.handler}))
			h := openHook(t, socket)
			h.send(protocol.HookCall{Hook: tc.hook, Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil)
			h.wantClosed()
			if lines := strings.Split(strings.TrimSpace(log.String()), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], tc.want) {
				t.Errorf("log %q, want one line starting %q", log.String(), tc.want)
			}
		})
	}
}

func TestHookFailureLeavesOtherConnectionsServing(t *testing.T) {
	captureHookLog(t)
	ext := hookExt(map[string]HookHandler{
		"ok":   func(context.Context, *HookCall) (*HookResult, error) { return Continue(), nil },
		"boom": func(context.Context, *HookCall) (*HookResult, error) { panic("boom") },
	})
	socket, _, _ := startServe(t, ext)
	good, bad := openHook(t, socket), openHook(t, socket)
	bad.send(protocol.HookCall{Hook: "boom", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil)
	bad.wantClosed()
	if res, _ := good.call(protocol.HookCall{Hook: "ok", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil); res.Action != protocol.HookContinue {
		t.Errorf("result %+v", res)
	}
}

func TestHookContextEndsAtTheCallsBudget(t *testing.T) {
	leftc := make(chan time.Duration, 1)
	ext := hookExt(map[string]HookHandler{"slow": func(ctx context.Context, call *HookCall) (*HookResult, error) {
		dl, ok := ctx.Deadline()
		if !ok {
			return nil, errors.New("no deadline")
		}
		leftc <- time.Until(dl)
		<-ctx.Done()
		return nil, ctx.Err()
	}})
	log := captureHookLog(t)
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	start := time.Now()
	h.send(protocol.HookCall{Hook: "slow", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, BudgetMS: 150}, nil)
	h.wantClosed()
	if took := time.Since(start); took < 140*time.Millisecond || took > 3*time.Second {
		t.Errorf("the handler ended after %v, want about 150ms", took)
	}
	if left := <-leftc; left <= 0 || left > 150*time.Millisecond {
		t.Errorf("the deadline was %v from the handler's start, want at most 150ms", left)
	}
	if !strings.Contains(log.String(), "context deadline exceeded") {
		t.Errorf("log %q, want the deadline", log.String())
	}
}

func TestHookContextEndsWhenTheConnectionCloses(t *testing.T) {
	started, ended := make(chan struct{}), make(chan error, 1)
	ext := hookExt(map[string]HookHandler{"wait": func(ctx context.Context, call *HookCall) (*HookResult, error) {
		close(started)
		<-ctx.Done()
		ended <- ctx.Err()
		return nil, ctx.Err()
	}})
	log := captureHookLog(t)
	socket, _, _ := startServe(t, ext)
	h := openHook(t, socket)
	h.send(protocol.HookCall{Hook: "wait", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, BudgetMS: 60000}, nil)
	<-started
	h.conn.Close()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("ctx.Err() = %v, want canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the handler's context did not end when core closed the connection")
	}
	time.Sleep(50 * time.Millisecond)
	if log.String() != "" {
		t.Errorf("a closed connection logged %q", log.String())
	}
}

func TestShutdownEndsHookHandlers(t *testing.T) {
	var started sync.WaitGroup
	started.Add(2)
	ended := make(chan struct{}, 2)
	ext := hookExt(map[string]HookHandler{"wait": func(ctx context.Context, call *HookCall) (*HookResult, error) {
		started.Done()
		<-ctx.Done()
		ended <- struct{}{}
		return nil, ctx.Err()
	}})
	log := captureHookLog(t)
	socket, stdin, done := startServe(t, ext)
	a, b := openHook(t, socket), openHook(t, socket)
	a.send(protocol.HookCall{Hook: "wait", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil)
	b.send(protocol.HookCall{Hook: "wait", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate}, nil)
	started.Wait()
	idle := openHook(t, socket)
	stdin.Close()
	for range 2 {
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			t.Fatal("a handler was still running 5s after shutdown")
		}
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after its hook handlers ended")
	}
	idle.wantClosed()
	if log.String() != "" {
		t.Errorf("shutdown logged %q", log.String())
	}
}

func TestHookConnectionRejectsMalformedCalls(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(t *testing.T, conn net.Conn)
	}{
		{"a frame of another type", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, protocol.HookCall{Type: "call", ID: "x", Hook: "ok"}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a negative body_bytes", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, protocol.HookCall{Type: protocol.TypeHookCall, ID: "x", Hook: "ok", BodyBytes: -1}); err != nil {
				t.Fatal(err)
			}
		}},
		{"a body of another size", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, protocol.HookCall{Type: protocol.TypeHookCall, ID: "x", Hook: "ok", BodyBytes: 5}); err != nil {
				t.Fatal(err)
			}
			if err := protocol.WriteRaw(conn, []byte("abc")); err != nil {
				t.Fatal(err)
			}
		}},
		{"a body cut short", func(t *testing.T, conn net.Conn) {
			if err := protocol.WriteFrame(conn, protocol.HookCall{Type: protocol.TypeHookCall, ID: "x", Hook: "ok", BodyBytes: 5}); err != nil {
				t.Fatal(err)
			}
			_, _ = conn.Write([]byte{0, 0, 0, 5, 'a'})
			conn.(*net.UnixConn).CloseWrite()
		}},
		{"a frame that is not JSON", func(t *testing.T, conn net.Conn) {
			_, _ = conn.Write([]byte{0, 0, 0, 3, 'n', 'o', 'p'})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureHookLog(t)
			socket, _, _ := startServe(t, hookExt(map[string]HookHandler{"ok": func(context.Context, *HookCall) (*HookResult, error) { return Continue(), nil }}))
			h := openHook(t, socket)
			tc.write(t, h.conn)
			h.wantClosed()
		})
	}
}
