package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/internal/hooks"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type serverConn struct {
	net.Conn
	id int
}

func (c *serverConn) answer(call protocol.HookCall) {
	_ = protocol.WriteFrame(c, protocol.HookResult{Type: protocol.TypeHookResult, ID: call.ID, Action: protocol.HookContinue})
}

type fakeHook struct {
	ln       net.Listener
	socket   string
	handle   func(c *serverConn, call protocol.HookCall)
	mu       sync.Mutex
	accepted int
	hookOps  int
	ended    int
	calls    map[int]int
}

func newFakeHook(t *testing.T, handle func(c *serverConn, call protocol.HookCall)) *fakeHook {
	t.Helper()
	dir, err := os.MkdirTemp("", "hp")
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeHook{socket: filepath.Join(dir, "s"), handle: handle, calls: map[int]int{}}
	f.ln, err = net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := f.ln.Accept()
			if err != nil {
				return
			}
			go f.serve(conn)
		}
	}()
	t.Cleanup(func() {
		f.ln.Close()
		os.RemoveAll(dir)
	})
	return f
}

func (f *fakeHook) serve(conn net.Conn) {
	f.mu.Lock()
	f.accepted++
	id := f.accepted
	f.mu.Unlock()
	defer func() {
		conn.Close()
		f.mu.Lock()
		f.ended++
		f.mu.Unlock()
	}()
	var first protocol.Call
	if protocol.ReadFrame(conn, &first) != nil || first.Op != protocol.OpHook {
		return
	}
	f.mu.Lock()
	f.hookOps++
	f.mu.Unlock()
	sc := &serverConn{Conn: conn, id: id}
	for {
		var call protocol.HookCall
		if protocol.ReadFrame(conn, &call) != nil {
			return
		}
		if call.BodyBytes > 0 {
			if _, err := protocol.ReadRaw(conn, call.BodyBytes); err != nil {
				return
			}
		}
		f.mu.Lock()
		f.calls[id]++
		f.mu.Unlock()
		f.handle(sc, call)
	}
}

func (f *fakeHook) counts() (accepted, hookOps, ended int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accepted, f.hookOps, f.ended
}

func (f *fakeHook) totalCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		n += c
	}
	return n
}

func (f *fakeHook) callsOn(id int) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[id]
}

func (f *fakeHook) extension(t *testing.T) *Extension {
	t.Helper()
	e := &Extension{socket: f.socket}
	e.hooks = newHookPool(e)
	t.Cleanup(e.hooks.close)
	return e
}

func hookCall(id string) protocol.HookCall {
	return protocol.HookCall{Hook: "gate", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, Request: protocol.HookRequest{ID: id}}
}

func poll(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type outcome struct {
	res     protocol.HookResult
	err     *hooks.Error
	elapsed time.Duration
}

func (o outcome) String() string {
	if o.err == nil {
		return fmt.Sprintf("action %q after %v", o.res.Action, o.elapsed)
	}
	kind := map[hooks.Failure]string{hooks.Failed: "failed", hooks.Overloaded: "overloaded", hooks.TimedOut: "timed out"}[o.err.Kind]
	return fmt.Sprintf("%s after %v: %v", kind, o.elapsed, o.err)
}

func callAsync(ext *Extension, id string, budget time.Duration) <-chan outcome {
	ch := make(chan outcome, 1)
	go func() {
		start := time.Now()
		res, _, err := ext.Hook(context.Background(), budget, hookCall(id), nil)
		ch <- outcome{res, err, time.Since(start)}
	}()
	return ch
}

func holdUntil(release <-chan struct{}) func(c *serverConn, call protocol.HookCall) {
	return func(c *serverConn, call protocol.HookCall) {
		switch call.Request.ID {
		case "hold":
			<-release
		case "stuck":
			_, _ = io.Copy(io.Discard, c.Conn)
			return
		}
		c.answer(call)
	}
}

func fillConnections(t *testing.T, f *fakeHook, ext *Extension, n int) []<-chan outcome {
	t.Helper()
	var held []<-chan outcome
	for range n {
		held = append(held, callAsync(ext, "hold", time.Minute))
	}
	poll(t, "every connection to hold a call", func() bool {
		open, idle, waiting := ext.hooks.stats()
		a, _, _ := f.counts()
		return open == n && idle == 0 && waiting == 0 && a == n
	})
	return held
}

func TestHookPoolNeverOpensMoreThanHookConnections(t *testing.T) {
	release := make(chan struct{})
	f := newFakeHook(t, holdUntil(release))
	ext := f.extension(t)
	extra := 10
	var all []<-chan outcome
	for range HookConnections + extra {
		all = append(all, callAsync(ext, "hold", time.Minute))
	}
	poll(t, "the pool to fill and the rest to wait", func() bool {
		open, _, waiting := ext.hooks.stats()
		return open == HookConnections && waiting == extra
	})
	time.Sleep(200 * time.Millisecond)
	if a, _, _ := f.counts(); a != HookConnections {
		t.Fatalf("the program accepted %d connections with %d callers, want %d", a, HookConnections+extra, HookConnections)
	}
	close(release)
	for i, ch := range all {
		if o := <-ch; o.err != nil || o.res.Action != protocol.HookContinue {
			t.Fatalf("call %d: %+v", i, o)
		}
	}
	if a, _, _ := f.counts(); a != HookConnections {
		t.Errorf("the program accepted %d connections in all, want the %d reused", a, HookConnections)
	}
	if open, idle, waiting := ext.hooks.stats(); open != HookConnections || idle != HookConnections || waiting != 0 {
		t.Errorf("pool at rest: open %d idle %d waiting %d", open, idle, waiting)
	}
}

func TestHookCallerWaitsUpToItsBudgetForAFreeConnection(t *testing.T) {
	release := make(chan struct{}, 1)
	f := newFakeHook(t, func(c *serverConn, call protocol.HookCall) {
		if call.Request.ID == "hold" {
			<-release
		}
		c.answer(call)
	})
	ext := f.extension(t)
	held := fillConnections(t, f, ext, HookConnections)
	defer func() {
		close(release)
		for _, ch := range held {
			<-ch
		}
	}()

	waiter := callAsync(ext, "hold", 5*time.Second)
	held = append(held, waiter)
	poll(t, "the caller to wait", func() bool { _, _, w := ext.hooks.stats(); return w == 1 })
	time.Sleep(150 * time.Millisecond)
	if n := f.totalCalls(); n != HookConnections {
		t.Fatalf("the program got %d calls while every connection was busy, want %d", n, HookConnections)
	}
	release <- struct{}{}
	poll(t, "the waiting call to reach the program once a connection came free", func() bool { return f.totalCalls() == HookConnections+1 })
	if open, idle, waiting := ext.hooks.stats(); open != HookConnections || idle != 0 || waiting != 0 {
		t.Fatalf("after the waiter got the freed connection: open %d idle %d waiting %d", open, idle, waiting)
	}

	budget := 250 * time.Millisecond
	o := <-callAsync(ext, "quick", budget)
	if o.err == nil || o.err.Kind != hooks.Overloaded {
		t.Fatalf("with every connection busy: %+v, want an overload", o)
	}
	if o.elapsed < budget-20*time.Millisecond || o.elapsed > budget+2*time.Second {
		t.Errorf("the overload came after %v, want about the caller's budget %v", o.elapsed, budget)
	}
	if _, _, waiting := ext.hooks.stats(); waiting != 0 {
		t.Errorf("%d callers still wait after the overload", waiting)
	}
}

func TestHookQueueHoldsAtMostHookQueueCallersAndRefusesTheRestAtOnce(t *testing.T) {
	release := make(chan struct{})
	f := newFakeHook(t, holdUntil(release))
	ext := f.extension(t)
	held := fillConnections(t, f, ext, HookConnections)
	var waiters []<-chan outcome
	for range HookQueue {
		waiters = append(waiters, callAsync(ext, "quick", time.Minute))
	}
	poll(t, "the queue to fill", func() bool { _, _, w := ext.hooks.stats(); return w == HookQueue })

	o := <-callAsync(ext, "quick", 10*time.Second)
	if o.err == nil || o.err.Kind != hooks.Overloaded {
		t.Fatalf("the caller past the queue: %+v, want an overload", o)
	}
	if o.elapsed > time.Second {
		t.Errorf("the overload past the queue took %v, want it at once", o.elapsed)
	}
	if _, _, w := ext.hooks.stats(); w != HookQueue {
		t.Errorf("%d callers wait, want %d", w, HookQueue)
	}

	close(release)
	for i, ch := range append(held, waiters...) {
		if o := <-ch; o.err != nil {
			t.Fatalf("call %d: %+v", i, o.err)
		}
	}
	if a, _, _ := f.counts(); a != HookConnections {
		t.Errorf("the program accepted %d connections, want %d", a, HookConnections)
	}
}

func TestHookCallPastItsBudgetTimesOutAndItsConnectionIsClosedAndReplaced(t *testing.T) {
	f := newFakeHook(t, holdUntil(nil))
	ext := f.extension(t)
	budget := 200 * time.Millisecond
	o := <-callAsync(ext, "stuck", budget)
	if o.err == nil || o.err.Kind != hooks.TimedOut {
		t.Fatalf("a call the program never answers: %+v, want a timeout", o)
	}
	if o.elapsed < budget-20*time.Millisecond || o.elapsed > budget+2*time.Second {
		t.Errorf("the timeout came after %v, want about the budget %v", o.elapsed, budget)
	}
	poll(t, "the program to see its connection closed", func() bool { _, _, ended := f.counts(); return ended == 1 })
	if open, idle, _ := ext.hooks.stats(); open != 0 || idle != 0 {
		t.Errorf("after the timeout the pool holds open %d idle %d, want the closed connection gone", open, idle)
	}
	o = <-callAsync(ext, "quick", 10*time.Second)
	if o.err != nil || o.res.Action != protocol.HookContinue {
		t.Fatalf("the call after the timeout: %v", o)
	}
	if a, _, _ := f.counts(); a != 2 {
		t.Errorf("the program accepted %d connections, want 2: the timed-out one replaced", a)
	}
	if open, idle, _ := ext.hooks.stats(); open != 1 || idle != 1 {
		t.Errorf("pool at rest: open %d idle %d", open, idle)
	}
}

type delayedCancelConn struct{ net.Conn }

func (c delayedCancelConn) SetDeadline(d time.Time) error {
	if !d.IsZero() && d.Before(time.Now()) {
		time.Sleep(time.Millisecond)
	}
	return c.Conn.SetDeadline(d)
}

func TestHookConnectionCancellationCannotInterruptNextCall(t *testing.T) {
	for _, first := range []string{protocol.TypeHookCall, protocol.TypeRouteCall} {
		t.Run(first, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { cancelDuringReply(t, first) })
		})
	}
}

func cancelDuringReply(t *testing.T, first string) {
	client, server := net.Pipe()
	ext := &Extension{}
	ext.hooks = newHookPool(ext)
	ext.hooks.open = 1
	ext.hooks.put(&hookConn{conn: delayedCancelConn{client}}, true)
	defer ext.hooks.close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var wg sync.WaitGroup
	defer wg.Wait()
	defer server.Close()
	wg.Go(func() {
		var call struct{ Type, ID string }
		if err := protocol.ReadFrame(server, &call); err != nil || call.Type != first {
			t.Errorf("received %q, want %q: %v", call.Type, first, err)
			return
		}
		cancel()
		if first == protocol.TypeRouteCall {
			_ = protocol.WriteFrame(server, protocol.RouteResult{Type: protocol.TypeRouteResult, ID: call.ID})
		} else {
			_ = protocol.WriteFrame(server, protocol.HookResult{Type: protocol.TypeHookResult, ID: call.ID, Action: protocol.HookContinue})
		}
		var next protocol.HookCall
		if err := protocol.ReadFrame(server, &next); err != nil || next.Request.ID != "next" {
			t.Errorf("expected the next hook on the same connection, got %q: %v", next.Request.ID, err)
			return
		}
		time.Sleep(2 * time.Millisecond)
		(&serverConn{Conn: server}).answer(next)
	})

	var err *hooks.Error
	if first == protocol.TypeRouteCall {
		_, err = ext.Route(ctx, time.Second, protocol.RouteCall{Router: "pick", Kind: protocol.RouterStrategy})
	} else {
		_, _, err = ext.Hook(ctx, time.Second, hookCall("first"), nil)
	}
	if err != nil {
		t.Fatalf("completed reply during cancellation: %v", err)
	}
	res, _, err := ext.Hook(t.Context(), time.Second, hookCall("next"), nil)
	if err != nil || res.Action != protocol.HookContinue {
		t.Fatalf("independent call on the same connection: %q, %v", res.Action, err)
	}
}

func TestHookWaitersGetAFreshConnectionWhenABusyOneTimesOut(t *testing.T) {
	f := newFakeHook(t, holdUntil(nil))
	ext := f.extension(t)
	var stuck []<-chan outcome
	for range HookConnections {
		stuck = append(stuck, callAsync(ext, "stuck", 400*time.Millisecond))
	}
	poll(t, "every connection to be busy", func() bool { open, _, _ := ext.hooks.stats(); return open == HookConnections })
	var waiters []<-chan outcome
	for range 5 {
		waiters = append(waiters, callAsync(ext, "quick", 10*time.Second))
	}
	for i, ch := range stuck {
		if o := <-ch; o.err == nil || o.err.Kind != hooks.TimedOut {
			t.Fatalf("stuck call %d: %+v", i, o)
		}
	}
	for i, ch := range waiters {
		if o := <-ch; o.err != nil || o.res.Action != protocol.HookContinue {
			t.Fatalf("waiting call %d: %+v", i, o)
		}
	}
	if open, _, waiting := ext.hooks.stats(); open > HookConnections || waiting != 0 {
		t.Errorf("pool at rest: open %d waiting %d", open, waiting)
	}
}

func TestHookConnectionClosedMidCallIsNotUsedAgain(t *testing.T) {
	f := newFakeHook(t, func(c *serverConn, call protocol.HookCall) {
		if call.Request.ID == "drop" {
			c.Close()
			return
		}
		c.answer(call)
	})
	ext := f.extension(t)
	o := <-callAsync(ext, "drop", time.Second)
	if o.err == nil || o.err.Kind != hooks.Failed {
		t.Fatalf("a call whose connection the program closed: %+v, want a failure", o)
	}
	if open, idle, _ := ext.hooks.stats(); open != 0 || idle != 0 {
		t.Fatalf("the closed connection stayed in the pool: open %d idle %d", open, idle)
	}
	for range 3 {
		if o := <-callAsync(ext, "quick", time.Second); o.err != nil {
			t.Fatalf("a call after the closed connection: %+v", o.err)
		}
	}
	if a, _, _ := f.counts(); a != 2 {
		t.Errorf("the program accepted %d connections, want 2", a)
	}
	if f.callsOn(1) != 1 {
		t.Errorf("the closed connection got %d calls, want only the one it was closed on", f.callsOn(1))
	}
}

func TestHookConnectionTheProgramClosedWhileIdleIsNotUsedAgain(t *testing.T) {
	f := newFakeHook(t, func(c *serverConn, call protocol.HookCall) {
		c.answer(call)
		if call.Request.ID == "answer-then-close" {
			c.Close()
		}
	})
	ext := f.extension(t)
	if o := <-callAsync(ext, "answer-then-close", time.Second); o.err != nil {
		t.Fatalf("the first call: %+v", o.err)
	}
	poll(t, "the program's close to be seen", func() bool { _, _, ended := f.counts(); return ended == 1 })
	if o := <-callAsync(ext, "quick", time.Second); o.err != nil || o.res.Action != protocol.HookContinue {
		t.Fatalf("the call after the program closed the idle connection: %+v", o.err)
	}
}

func TestHookPoolWarmsOneConnection(t *testing.T) {
	f := newFakeHook(t, holdUntil(nil))
	ext := f.extension(t)
	ext.hooks.warm()
	poll(t, "the program to see the hook connection", func() bool { _, ops, _ := f.counts(); return ops == 1 })
	if open, idle, waiting := ext.hooks.stats(); open != 1 || idle != 1 || waiting != 0 {
		t.Fatalf("after warming: open %d idle %d waiting %d", open, idle, waiting)
	}
	ext.hooks.warm()
	if o := <-callAsync(ext, "quick", time.Second); o.err != nil {
		t.Fatal(o.err)
	}
	time.Sleep(100 * time.Millisecond)
	if a, ops, _ := f.counts(); a != 1 || ops != 1 {
		t.Errorf("the program accepted %d connections (%d for hooks), want the warm one reused", a, ops)
	}
}

func TestHookPoolRefusesCallsOnceClosed(t *testing.T) {
	f := newFakeHook(t, holdUntil(nil))
	ext := f.extension(t)
	if o := <-callAsync(ext, "quick", time.Second); o.err != nil {
		t.Fatal(o.err)
	}
	ext.hooks.close()
	o := <-callAsync(ext, "quick", time.Second)
	if o.err == nil || o.err.Kind != hooks.Failed || !strings.Contains(o.err.Error(), "stopped") {
		t.Errorf("a call on a closed pool: %+v", o.err)
	}
}

func TestExtensionWithoutHooksAnswersAHookCallWithAFailure(t *testing.T) {
	e := &Extension{manifest: &Manifest{ID: "acme/none"}}
	_, _, err := e.Hook(context.Background(), time.Second, hookCall("x"), nil)
	if err == nil || err.Kind != hooks.Failed || !strings.Contains(err.Error(), "acme/none") {
		t.Errorf("%+v", err)
	}
}

func hooksFake(mode string) {
	_ = os.WriteFile("pid", []byte(strconv.Itoa(os.Getpid())), 0o644)
	switch mode {
	case "hooks-sdk":
		err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Hooks: map[string]sdk.HookHandler{
			"gate": func(_ context.Context, call *sdk.HookCall) (*sdk.HookResult, error) {
				if ms, _ := strconv.Atoi(call.Request.Headers["sleep_ms"]); ms > 0 {
					time.Sleep(time.Duration(ms) * time.Millisecond)
				}
				return sdk.Continue(), nil
			},
		}})
		if err != nil {
			os.Exit(1)
		}
		syscall.Exit(0)
	case "hooks-no-op":
		if err := sdk.Serve(sdk.Extension{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0"}); err != nil {
			os.Exit(1)
		}
		syscall.Exit(0)
	}
	minor, ops := 41, []string{protocol.OpGenerate, protocol.OpHook}
	switch mode {
	case "hooks-describe-minor-40":
		minor = 40
	case "hooks-describe-without-op":
		ops = []string{protocol.OpGenerate}
	}
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	var logMu sync.Mutex
	for {
		conn, err := ln.Accept()
		if err != nil {
			syscall.Exit(0)
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{
					Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info:  &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor, Operations: ops},
				})
			case protocol.OpHook:
				logMu.Lock()
				f, err := os.OpenFile("conns", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if err == nil {
					_, _ = f.WriteString("hook\n")
					f.Close()
				}
				logMu.Unlock()
				for {
					var hc protocol.HookCall
					if protocol.ReadFrame(conn, &hc) != nil {
						return
					}
					_ = protocol.WriteFrame(conn, protocol.HookResult{Type: protocol.TypeHookResult, ID: hc.ID, Action: protocol.HookContinue})
				}
			}
		}()
	}
}

func hooksPackage(t *testing.T, mode string, decls ...map[string]any) string {
	t.Helper()
	dir := testenv.Dir(t)
	program := testenv.Program(t, dir, "ext")
	if len(decls) == 0 {
		decls = []map[string]any{{"id": "gate", "phase": "request", "mode": "gate", "on_error": "pass"}}
	}
	b, _ := json.Marshal(map[string]any{
		"manifest_version": 2,
		"id":               "hosttest/" + mode,
		"version":          "0.0.0",
		"title":            "Host test hooks",
		"summary":          "A program the host tests start.",
		"protocol":         []int{protocol.Version},
		"programs":         map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program},
		"contributes":      map[string]any{"hooks": decls},
	})
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func startHooks(t *testing.T, mode string) (*Extension, string) {
	t.Helper()
	dir := hooksPackage(t, mode)
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(ext.Stop)
	return ext, dir
}

func TestStartWarmsOneHookConnectionTheProgramSees(t *testing.T) {
	ext, dir := startHooks(t, "hooks-count")
	if open, idle, waiting := ext.hooks.stats(); open != 1 || idle != 1 || waiting != 0 {
		t.Fatalf("right after Start: open %d idle %d waiting %d, want one idle connection", open, idle, waiting)
	}
	poll(t, "the program to log the hook connection", func() bool {
		b, _ := os.ReadFile(filepath.Join(dir, "conns"))
		return strings.Count(string(b), "hook\n") == 1
	})
	res, _, err := ext.Hook(context.Background(), time.Second, hookCall("x"), nil)
	if err != nil || res.Action != protocol.HookContinue {
		t.Fatalf("first call: %+v %v", res, err)
	}
	time.Sleep(100 * time.Millisecond)
	if b, _ := os.ReadFile(filepath.Join(dir, "conns")); strings.Count(string(b), "hook\n") != 1 {
		t.Errorf("the program saw %q, want only the warm connection after one call", b)
	}
	if open, idle, _ := ext.hooks.stats(); open != 1 || idle != 1 {
		t.Errorf("after the call: open %d idle %d", open, idle)
	}
}

func TestStartedProgramServesHooksAndTimesOutAtTheBudget(t *testing.T) {
	ext, _ := startHooks(t, "hooks-sdk")
	if open, idle, _ := ext.hooks.stats(); open != 1 || idle != 1 {
		t.Fatalf("right after Start: open %d idle %d, want one idle connection", open, idle)
	}
	res, _, err := ext.Hook(context.Background(), time.Second, hookCall("x"), nil)
	if err != nil || res.Action != protocol.HookContinue {
		t.Fatalf("a call: %+v %v", res, err)
	}
	slow := hookCall("slow")
	slow.Request.Headers = map[string]string{"sleep_ms": "1500"}
	start := time.Now()
	_, _, err = ext.Hook(context.Background(), 150*time.Millisecond, slow, nil)
	if err == nil || err.Kind != hooks.TimedOut {
		t.Fatalf("a call past its budget: %v", err)
	}
	if took := time.Since(start); took < 130*time.Millisecond || took > 2*time.Second {
		t.Errorf("the call ended after %v, want about 150ms", took)
	}
	res, _, err = ext.Hook(context.Background(), time.Second, hookCall("x"), nil)
	if err != nil || res.Action != protocol.HookContinue {
		t.Fatalf("the call after the timeout: %+v %v", res, err)
	}
}

func TestStartRefusesAProgramThatDeclaresHooksButDoesNotServeThem(t *testing.T) {
	for _, mode := range []string{"hooks-no-op", "hooks-describe-without-op", "hooks-describe-minor-40"} {
		t.Run(mode, func(t *testing.T) {
			dir := hooksPackage(t, mode)
			ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
			if err == nil {
				ext.Stop()
				t.Fatal("Start accepted a program that does not serve the hooks its manifest declares")
			}
			for _, want := range []string{"hosttest/" + mode, "declares hooks", "does not serve them", `"hook"`, "protocol_minor 41"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error %q lacks %q", err, want)
				}
			}
			b, rerr := os.ReadFile(filepath.Join(dir, "pid"))
			if rerr != nil {
				t.Fatalf("the program left no pid: %v", rerr)
			}
			pid, _ := strconv.Atoi(string(b))
			poll(t, "the refused program to be stopped", func() bool { return !testenv.ProcessExists(pid) })
		})
	}
}

func TestStartTakesHooksOfProtocol46OnlyFromAProgramThatReportsIt(t *testing.T) {
	for name, decl := range map[string]map[string]any{
		"the field native":  {"id": "gate", "phase": "request", "mode": "gate", "on_error": "pass", "fields": []string{"native"}},
		"formats on a gate": {"id": "gate", "phase": "request", "mode": "gate", "on_error": "pass", "formats": []string{"anthropic.messages"}},
	} {
		t.Run(name, func(t *testing.T) {
			ext, err := Start(filepath.Join(hooksPackage(t, "hooks-count", decl), ManifestFile), Options{Log: io.Discard})
			if err == nil {
				ext.Stop()
				t.Fatal("Start accepted a program of protocol 0.41 whose hook needs 0.46")
			}
			for _, want := range []string{"hosttest/hooks-count", "protocol_minor 46"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error %q lacks %q", err, want)
				}
			}
			ext, err = Start(filepath.Join(hooksPackage(t, "hooks-sdk", decl), ManifestFile), Options{Log: io.Discard})
			if err != nil {
				t.Fatalf("a program of protocol 0.%d: %v", protocol.Minor, err)
			}
			ext.Stop()
		})
	}
}

func TestStartAcceptsAProgramWithoutHooksWhenNoneAreDeclared(t *testing.T) {
	dir := fakePackage(t, "serve")
	ext, err := Start(filepath.Join(dir, ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	defer ext.Stop()
	if ext.hooks != nil {
		t.Error("a program with no hooks got a hook pool")
	}
}

func TestManagedHookCallDoesNotWaitForTheProgramToRestart(t *testing.T) {
	dir := hooksPackage(t, "hooks-sdk")
	var slow atomic.Bool
	policy := DefaultPolicy()
	policy.RestartBackoff = 50 * time.Millisecond
	g, err := Prepare(filepath.Join(dir, ManifestFile), 1, policy, Options{Log: io.Discard, StartTimeout: 5 * time.Second,
		beforeProgramStart: func() {
			if slow.Load() {
				time.Sleep(3 * time.Second)
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(g.Stop)
	if _, _, e := g.Hook(context.Background(), time.Second, hookCall("x"), nil); e != nil {
		t.Fatalf("a call on a running program: %v", e)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(raw))
	slow.Store(true)
	if err := testenv.KillProcess(pid); err != nil {
		t.Fatal(err)
	}
	poll(t, "core to see the program exit", func() bool { return g.State() == StateCrashed })
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	_, _, e := g.Hook(context.Background(), 100*time.Millisecond, hookCall("x"), nil)
	if e == nil {
		t.Fatal("a call while the program is down succeeded")
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the call waited %v for the program to restart, want an answer within its 100ms budget", took)
	}
}
