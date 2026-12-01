package hooks

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/contrib"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type seen struct {
	call   protocol.HookCall
	body   []byte
	budget time.Duration
}

type replyFunc func(ctx context.Context, s seen) (protocol.HookResult, []byte, *Error)

type fakeCaller struct {
	mu    sync.Mutex
	seen  []seen
	reply replyFunc
}

func (f *fakeCaller) Hook(ctx context.Context, budget time.Duration, call protocol.HookCall, body []byte) (protocol.HookResult, []byte, *Error) {
	s := seen{call: call, body: slices.Clone(body), budget: budget}
	f.mu.Lock()
	f.seen = append(f.seen, s)
	reply := f.reply
	f.mu.Unlock()
	if reply == nil {
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	return reply(ctx, s)
}

func (f *fakeCaller) calls() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.seen)
}

func (f *fakeCaller) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.seen)
}

func (f *fakeCaller) answer(r protocol.HookResult, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = func(context.Context, seen) (protocol.HookResult, []byte, *Error) { return r, body, nil }
}

func (f *fakeCaller) fail(kind Failure) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reply = func(context.Context, seen) (protocol.HookResult, []byte, *Error) {
		return protocol.HookResult{}, nil, Errorf(kind, "the fake caller failed with kind %d", kind)
	}
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func newPackage(t *testing.T, c Caller, decls ...Decl) (*Package, *clock) {
	t.Helper()
	p, err := New("acme/guard", "Acme guard", decls, c)
	if err != nil {
		t.Fatal(err)
	}
	clk := &clock{t: time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)}
	p.now = clk.now
	return p, clk
}

func ptr(n int) *int { return &n }

func requestGate(onError string) Decl {
	return Decl{ID: "check", Phase: protocol.HookPhaseRequest, Mode: protocol.HookGate, OnError: onError}
}

func requestObserve(fields ...string) Decl {
	return Decl{ID: "watch", Phase: protocol.HookPhaseRequest, Mode: protocol.HookObserve, Fields: fields}
}

func requestTransform(formats ...string) Decl {
	return Decl{ID: "edit", Phase: protocol.HookPhaseRequest, Mode: protocol.HookTransform, Formats: formats}
}

func attemptGate(onError string) Decl {
	return Decl{ID: "pick", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookGate, OnError: onError}
}

func attemptTransform() Decl {
	return Decl{ID: "head", Phase: protocol.HookPhaseAttempt, Mode: protocol.HookTransform}
}

func replyTap() Decl {
	return Decl{ID: "tap", Phase: protocol.HookPhaseReply, Mode: protocol.HookObserve}
}

func clientRequest() context.Context {
	return contrib.WithInfo(context.Background(), &contrib.Info{ID: "req-1", Entry: contrib.EntryGenerate, Format: llm.FormatOpenAIChat})
}

func runRequest(t *testing.T, ctx context.Context, p *Package, req *llm.Request) *llm.Error {
	t.Helper()
	steps := p.Steps()
	if len(steps.Request) != 1 {
		t.Fatalf("the package has %d request steps, want 1", len(steps.Request))
	}
	return steps.Request[0].Request(ctx, &contrib.Request{Entry: contrib.EntryGenerate, Format: llm.FormatOpenAIChat, LLM: req})
}

func runBody(t *testing.T, ctx context.Context, p *Package, format string, body []byte) ([]byte, *llm.Error) {
	t.Helper()
	steps := p.Steps()
	if len(steps.Body) != 1 {
		t.Fatalf("the package has %d body steps, want 1", len(steps.Body))
	}
	b := &contrib.Body{Entry: contrib.EntryGenerate, Format: format, Bytes: slices.Clone(body)}
	e := steps.Body[0].Body(ctx, b)
	return b.Bytes, e
}

func runAttempt(t *testing.T, ctx context.Context, p *Package, a *contrib.Attempt) *llm.Error {
	t.Helper()
	steps := p.Steps()
	if len(steps.Attempt) != 1 {
		t.Fatalf("the package has %d attempt steps, want 1", len(steps.Attempt))
	}
	return steps.Attempt[0].Attempt(ctx, a)
}

func statusOf(p *Package, hook string) HookStatus {
	for _, h := range p.Status().Hooks {
		if h.Hook == hook {
			return h
		}
	}
	return HookStatus{}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond)
	}
}

func simpleRequest() *llm.Request {
	return &llm.Request{Model: "m", Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hello"}}}}}
}
