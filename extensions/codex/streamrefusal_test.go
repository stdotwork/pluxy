package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	createdFrame    = `{"type":"response.created","response":{"id":"r","status":"in_progress","model":"gpt-test","output":[]}}`
	inProgressFrame = `{"type":"response.in_progress","response":{"id":"r","status":"in_progress","model":"gpt-test","output":[]}}`
	itemAddedFrame  = `{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`
	textDeltaFrame  = `{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Hi"}`
	overloadedFrame = `{"type":"response.failed","response":{"id":"r","status":"failed","output":[],"error":{"code":"server_is_overloaded","message":"busy"}}}`
)

func failedFrame(errorObject string) string {
	return `{"type":"response.failed","response":{"id":"r","status":"failed","output":[],"error":` + errorObject + `}}`
}

type refusal struct {
	name      string
	frame     string
	code      string
	scope     string
	status    int
	retryable bool
}

var refusals = []refusal{
	{"overloaded", overloadedFrame, llm.CodeUnavailable, llm.ScopeEndpoint, 503, true},
	{"slow down", failedFrame(`{"code":"slow_down","message":"slow"}`), llm.CodeUnavailable, llm.ScopeEndpoint, 503, true},
	{"overloaded error event", `{"type":"error","code":"server_is_overloaded","message":"busy"}`, llm.CodeUnavailable, llm.ScopeEndpoint, 503, true},
	{"slow down error event", `{"type":"error","code":"slow_down","message":"slow"}`, llm.CodeUnavailable, llm.ScopeEndpoint, 503, true},
	{"rate limit", failedFrame(`{"code":"rate_limit_exceeded","message":"Rate limit reached"}`), llm.CodeRateLimit, llm.ScopeModel, 429, true},
	{"rate limit error event", `{"type":"error","code":"rate_limit_exceeded","message":"Rate limit reached"}`, llm.CodeRateLimit, llm.ScopeModel, 429, true},
	{"rate limit type", failedFrame(`{"type":"rate_limit_error","message":"Too many requests"}`), llm.CodeRateLimit, llm.ScopeModel, 429, true},
	{"insufficient quota", failedFrame(`{"code":"insufficient_quota","message":"You exceeded your current quota"}`), llm.CodeQuota, llm.ScopeCredential, 429, true},
	{"insufficient quota error event", `{"type":"error","code":"insufficient_quota","message":"You exceeded your current quota"}`, llm.CodeQuota, llm.ScopeCredential, 429, true},
	{"insufficient quota typed as a rate limit", failedFrame(`{"type":"rate_limit_error","code":"insufficient_quota","message":"quota"}`), llm.CodeQuota, llm.ScopeCredential, 429, true},
	{"model at capacity", failedFrame(`{"code":"model_at_capacity","message":"busy"}`), llm.CodeRateLimit, llm.ScopeModel, 429, true},
	{"server error", failedFrame(`{"code":"server_error","message":"boom"}`), llm.CodeUpstream, llm.ScopeEndpoint, 0, false},
	{"invalid request", failedFrame(`{"type":"invalid_request_error","message":"bad input"}`), llm.CodeInvalidRequest, llm.ScopeRequest, 400, false},
	{"context length", failedFrame(`{"type":"rate_limit_error","code":"context_length_exceeded","message":"too long"}`), llm.CodeInvalidRequest, llm.ScopeRequest, 400, false},
	{"policy", failedFrame(`{"code":"cyber_policy","message":"This request was flagged for possible cybersecurity risk."}`), llm.CodeInvalidRequest, llm.ScopeRequest, 403, false},
	{"unknown", failedFrame(`{"code":"something_new","message":"?"}`), llm.CodeUpstream, "", 0, false},
}

func sseRelay(frames ...string) (*collected, error) {
	var body strings.Builder
	for _, f := range frames {
		body.WriteString("data: " + f + "\n\n")
	}
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
		Body: io.NopCloser(strings.NewReader(body.String()))}
	out := &collected{}
	return out, relay(context.Background(), resp, out, newRepairs())
}

func sessionRelay(t *testing.T, frames ...string) (*collected, error) {
	t.Helper()
	return sessionRelayAfter(t, 0, frames...)
}

func sessionRelayAfter(t *testing.T, silence time.Duration, frames ...string) (*collected, error) {
	t.Helper()
	f := newFakeWS(t)
	f.replies = func(c *websocket.Conn, _ []byte) {
		time.Sleep(silence)
		for _, frame := range frames {
			_ = c.Write(context.Background(), websocket.MessageText, []byte(frame))
		}
	}
	s, acct := wsSessionFor(t, f, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"})
	a, _ := accountOf(acct.Credential)
	req := wsRequest(t, `{"model":"gpt-test","input":[]}`)
	ur, err := buildRequest(req, acct.ID, settingsOf(t, acct), a, true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.dial(context.Background(), req, ur, settingsOf(t, acct), a, &sdk.Stream{})
	if err != nil {
		t.Fatal(err)
	}
	turn := make(chan struct{})
	c.mu.Lock()
	c.turn = turn
	c.mu.Unlock()
	t.Cleanup(func() { close(turn) })
	if err := c.c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	out := &collected{}
	return out, s.relay(context.Background(), c, out, newRepairs())
}

func assertRefusal(t *testing.T, err error, want refusal) {
	t.Helper()
	var e *llm.Error
	if !errors.As(err, &e) {
		t.Fatalf("relay: %v; want an llm.Error", err)
	}
	if e.Code != want.code || e.Scope != want.scope || e.Status != want.status || e.Retryable != want.retryable {
		t.Errorf("code %s, scope %q, status %d, retryable %v; want %s, %q, %d, %v",
			e.Code, e.Scope, e.Status, e.Retryable, want.code, want.scope, want.status, want.retryable)
	}
}

func assertSentNothing(t *testing.T, out *collected) {
	t.Helper()
	if len(out.events) != 0 {
		t.Errorf("sent %+v; want nothing, so core can move the request", out.events)
	}
}

func assertSentStart(t *testing.T, out *collected) {
	t.Helper()
	if len(out.events) == 0 || out.events[0].Type != llm.EventResponseStart {
		t.Errorf("sent %+v; want response.start first", out.events)
	}
}

func TestStreamRefusalBeforeContent(t *testing.T) {
	for _, c := range append(slices.Clone(refusals), refusalsOfTheAccount...) {
		t.Run(c.name, func(t *testing.T) {
			out, err := sseRelay(createdFrame, inProgressFrame, c.frame)
			assertRefusal(t, err, c)
			if c.retryable {
				assertSentNothing(t, out)
			} else {
				assertSentStart(t, out)
			}
		})
	}
}

var refusalsOfTheAccount = []refusal{
	{"usage limit", failedFrame(`{"type":"usage_limit_reached","message":"The usage limit has been reached"}`), llm.CodeQuota, llm.ScopeCredential, 429, true},
	{"credit balance", failedFrame(`{"code":"credit_balance_exhausted","message":"no credit"}`), llm.CodeQuota, llm.ScopeCredential, 0, true},
}

func TestStreamRefusalAfterContent(t *testing.T) {
	for _, c := range append(slices.Clone(refusals), refusalsOfTheAccount...) {
		c.retryable = false
		t.Run(c.name, func(t *testing.T) {
			_, err := sseRelay(createdFrame, itemAddedFrame, textDeltaFrame, c.frame)
			assertRefusal(t, err, c)
		})
	}
	t.Run("an opened item is content", func(t *testing.T) {
		out, err := sseRelay(createdFrame, itemAddedFrame, overloadedFrame)
		assertRefusal(t, err, refusal{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503})
		if len(out.events) != 2 || out.events[1].Type != llm.EventItemStart {
			t.Errorf("sent %+v; want the start and the opened item", out.events)
		}
	})
}

func TestNestedErrorEventKeepsItsReason(t *testing.T) {
	const tooLong = "Your input exceeds the context window of this model. Please adjust your input and try again."
	frame := `{"type":"error","sequence_number":2,"error":{"type":"invalid_request_error","code":"context_length_exceeded","message":"` + tooLong + `","param":"input"}}`
	for _, c := range []struct {
		name  string
		relay func(frames ...string) (*collected, error)
	}{
		{"SSE", sseRelay},
		{"WebSocket", func(frames ...string) (*collected, error) { return sessionRelay(t, frames...) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := c.relay(createdFrame, frame)
			var e *llm.Error
			if !errors.As(err, &e) || e.Message != tooLong || e.ProviderCode != llm.ProviderContextLengthExceeded || e.Status != http.StatusBadRequest {
				t.Errorf("relay: %+v; want a 400 %s saying %q", err, llm.ProviderContextLengthExceeded, tooLong)
			}
		})
	}
}

func TestStreamStartIsHeldUntilContent(t *testing.T) {
	out, err := sseRelay(createdFrame, inProgressFrame, itemAddedFrame, textDeltaFrame)
	if err == nil {
		t.Fatal("relay ended without the stream's end")
	}
	if len(out.events) < 3 || out.events[0].Type != llm.EventResponseStart || out.events[1].Type != llm.EventNative ||
		out.events[2].Type != llm.EventItemStart {
		t.Errorf("sent %+v; want the start, the held native event, then the item, in order", out.events)
	}
}

func TestBrokenStreamBeforeContentIsNotRetryable(t *testing.T) {
	out, err := sseRelay(createdFrame, inProgressFrame)
	assertRefusal(t, err, refusal{code: llm.CodeUpstream, scope: llm.ScopeRequest})
	assertSentStart(t, out)
}

type lockedEvents struct {
	mu     sync.Mutex
	events []llm.Event
}

func (l *lockedEvents) Send(ev llm.Event) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, ev)
	return nil
}

func (l *lockedEvents) count() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}

func TestStreamStartIsReleasedAfterItsTime(t *testing.T) {
	old := bootstrapFor
	bootstrapFor = 20 * time.Millisecond
	t.Cleanup(func() { bootstrapFor = old })
	body, w := io.Pipe()
	resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
	out := &lockedEvents{}
	done := make(chan error, 1)
	go func() { done <- relay(context.Background(), resp, out, newRepairs()) }()
	if _, err := io.WriteString(w, "data: "+createdFrame+"\n\n"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for out.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if out.count() != 1 {
		t.Fatalf("sent %d events while the upstream was quiet; want the start once its time was up", out.count())
	}
	_, _ = io.WriteString(w, "data: "+overloadedFrame+"\n\n")
	_ = w.Close()
	assertRefusal(t, <-done, refusal{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503})
}

func TestStreamStartIsReleasedAtItsBudget(t *testing.T) {
	frames := []string{createdFrame}
	for range bootstrapEvents {
		frames = append(frames, inProgressFrame)
	}
	out, err := sseRelay(append(frames, overloadedFrame)...)
	assertRefusal(t, err, refusal{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503})
	assertSentStart(t, out)
}

func TestSessionRefusalBeforeAnyEvent(t *testing.T) {
	statusFrame := `{"type":"error","status":503,"error":{"code":"server_is_overloaded","message":"busy"}}`
	unlistedStatusFrame := `{"type":"error","status":500,"error":{"code":"slow_down","message":"slow"}}`
	for _, c := range []refusal{
		{name: "response.failed", frame: overloadedFrame, code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503},
		{name: "error frame with a status", frame: statusFrame, code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503},
		{name: "error frame with a 500", frame: unlistedStatusFrame, code: llm.CodeUpstream, scope: llm.ScopeEndpoint, status: 500},
	} {
		want := c
		want.retryable = true
		t.Run(c.name+" first", func(t *testing.T) {
			out, err := sessionRelay(t, c.frame)
			assertRefusal(t, err, want)
			assertSentNothing(t, out)
		})
		t.Run(c.name+" after the held start", func(t *testing.T) {
			out, err := sessionRelay(t, createdFrame, inProgressFrame, c.frame)
			assertRefusal(t, err, want)
			assertSentNothing(t, out)
		})
		t.Run(c.name+" after content", func(t *testing.T) {
			out, err := sessionRelay(t, createdFrame, itemAddedFrame, textDeltaFrame, c.frame)
			assertRefusal(t, err, c)
			assertSentStart(t, out)
		})
	}
	t.Run("an error frame with only a detail", func(t *testing.T) {
		const words = "The 'x' model is not supported when using Codex with a ChatGPT account."
		_, err := sessionRelay(t, `{"type":"error","status":400,"detail":"`+words+`"}`)
		assertRefusal(t, err, refusal{code: llm.CodePermission, scope: llm.ScopeModel, status: 400, retryable: true})
		var e *llm.Error
		if errors.As(err, &e) && e.Message != words {
			t.Errorf("message %q, want %q", e.Message, words)
		}
	})
	t.Run("a rate limit after content", func(t *testing.T) {
		out, err := sessionRelay(t, createdFrame, itemAddedFrame, textDeltaFrame,
			`{"type":"error","status":429,"error":{"type":"rate_limit_error","code":"rate_limit_exceeded","message":"limited"}}`)
		var e *llm.Error
		if !errors.As(err, &e) || e.Retryable {
			t.Errorf("relay: %+v; want an error core may not move once content was sent", err)
		}
		assertSentStart(t, out)
	})
	t.Run("a plain 503 stays not retryable", func(t *testing.T) {
		out, err := sessionRelay(t, createdFrame, `{"type":"error","status":503,"error":{"message":"down"}}`)
		assertRefusal(t, err, refusal{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503})
		assertSentStart(t, out)
	})
}

func TestSessionRefusalOfTheAccountBeforeContent(t *testing.T) {
	for _, c := range refusalsOfTheAccount {
		t.Run(c.name, func(t *testing.T) {
			out, err := sessionRelay(t, createdFrame, inProgressFrame, c.frame)
			assertRefusal(t, err, c)
			assertSentNothing(t, out)
		})
	}
}

func TestRefusalAfterASilentStartIsStillMoved(t *testing.T) {
	old := bootstrapFor
	bootstrapFor = 20 * time.Millisecond
	t.Cleanup(func() { bootstrapFor = old })
	want := refusal{code: llm.CodeUnavailable, scope: llm.ScopeEndpoint, status: 503, retryable: true}
	t.Run("WebSocket", func(t *testing.T) {
		out, err := sessionRelayAfter(t, 100*time.Millisecond, overloadedFrame)
		assertRefusal(t, err, want)
		assertSentNothing(t, out)
	})
	t.Run("SSE", func(t *testing.T) {
		body, w := io.Pipe()
		resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
		go func() {
			time.Sleep(100 * time.Millisecond)
			_, _ = io.WriteString(w, "data: "+overloadedFrame+"\n\n")
			_ = w.Close()
		}()
		out := &collected{}
		assertRefusal(t, relay(context.Background(), resp, out, newRepairs()), want)
		assertSentNothing(t, out)
	})
}
