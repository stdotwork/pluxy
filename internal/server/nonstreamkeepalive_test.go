package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type keepOpenCore struct {
	*requestsCore
	writeHeaders atomic.Int64
}

type writeHeaderCounter struct {
	http.ResponseWriter
	n *atomic.Int64
}

func (w writeHeaderCounter) WriteHeader(status int) {
	w.n.Add(1)
	w.ResponseWriter.WriteHeader(status)
}

func (w writeHeaderCounter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func newKeepOpenCore(t *testing.T, everyMS int64) *keepOpenCore {
	t.Helper()
	c := &keepOpenCore{requestsCore: newRequestsCore(t)}
	c.g.Config.Routing.NonstreamKeepaliveMS = &everyMS
	h := NewHandler(fixedSource{c.g}, nil)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(writeHeaderCounter{w, &c.writeHeaders}, r)
	}))
	t.Cleanup(s.Close)
	c.URL = s.URL
	return c
}

func (c *keepOpenCore) reply(t *testing.T, path, body string, pre, post []llm.Event) (*http.Response, string) {
	t.Helper()
	h := c.holding(pre, post)
	close(h.release)
	resp, err := c.post(context.Background(), path, body)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	c.waitEmpty(t)
	return resp, string(b)
}

func (c *keepOpenCore) heldReply(t *testing.T, path, body string, pre, post []llm.Event) (*http.Response, string) {
	t.Helper()
	h := c.holding(pre, post)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.post(ctx, path, body)
	if err != nil {
		t.Fatalf("nothing was sent while the upstream was silent: %v", err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	for range 3 {
		if line, err := r.ReadString('\n'); err != nil || line != "\n" {
			t.Fatalf("filler line %q, %v", line, err)
		}
	}
	close(h.release)
	rest, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	c.waitEmpty(t)
	return resp, strings.TrimLeft(string(rest), "\n")
}

func replyJSON(t *testing.T, body string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("not JSON: %v: %q", err, body)
	}
	delete(m, "created")
	delete(m, "created_at")
	delete(m, "completed_at")
	return m
}

const heldMessagesBody = `{"model":"m1","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`

var wholeReply = slices.Concat(replyStart, replyEnd)

func TestNonStreamedKeepAliveHoldsASlowReplyOpen(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, body string
		pre, post        []llm.Event
	}{
		{"chat, no event yet", "/v1/chat/completions", heldChatBody, nil, wholeReply},
		{"chat, reply begun", "/v1/chat/completions", heldChatBody, replyStart, replyEnd},
		{"messages", "/v1/messages", heldMessagesBody, nil, wholeReply},
		{"gemini", "/v1beta/models/m1:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, nil, wholeReply},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, fast := newKeepOpenCore(t, 60_000).reply(t, tc.path, tc.body, tc.pre, tc.post)
			c := newKeepOpenCore(t, 20)
			resp, slow := c.heldReply(t, tc.path, tc.body, tc.pre, tc.post)
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "application/json" || resp.Header.Get(TraceHeader) == "" {
				t.Errorf("status %d, headers %v", resp.StatusCode, resp.Header)
			}
			if got, want := replyJSON(t, slow), replyJSON(t, fast); !reflect.DeepEqual(got, want) {
				t.Errorf("held reply\n %v\nwant the fast one\n %v", got, want)
			}
			if n := c.writeHeaders.Load(); n != 1 {
				t.Errorf("WriteHeader was called %d times", n)
			}
			if e := c.lastEvent(t); e.Failed || e.Status != http.StatusOK {
				t.Errorf("usage event %+v", e)
			}
		})
	}
}

func TestNonStreamedKeepAliveLeavesAFastReplyAsItWas(t *testing.T) {
	start := slices.Clone(replyStart)
	start[0].Response = &llm.ResponseInfo{ID: "r1", Model: "gpt-test", Headers: map[string]string{"x-ratelimit-remaining-requests": "7"}}
	var replies []string
	var headers []http.Header
	for _, every := range []int64{0, 60_000} {
		resp, body := newKeepOpenCore(t, every).reply(t, "/v1/chat/completions", heldChatBody, start, replyEnd)
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "{") {
			t.Fatalf("status %d, body %q", resp.StatusCode, body)
		}
		replyJSON(t, body)
		h := resp.Header.Clone()
		for _, varies := range []string{"Date", TraceHeader, PinHeader} {
			if h.Get(varies) == "" {
				t.Errorf("no %s header: %v", varies, h)
			}
			h.Del(varies)
		}
		replies, headers = append(replies, withoutCreated(body)), append(headers, h)
	}
	if replies[0] != replies[1] || !reflect.DeepEqual(headers[0], headers[1]) {
		t.Errorf("without keep-alive %q %v\nwith it %q %v", replies[0], headers[0], replies[1], headers[1])
	}
	if headers[1].Get("x-ratelimit-remaining-requests") != "7" || headers[1].Get(ProviderHeader) != "test-ext" {
		t.Errorf("headers %v", headers[1])
	}
}

func withoutCreated(body string) string {
	before, after, found := strings.Cut(body, `"created":`)
	if !found {
		return body
	}
	return before + strings.TrimLeft(after, "0123456789")
}

func TestNonStreamedKeepAliveErrorAfterTheReplyBegan(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, body, kind string
		pre                    []llm.Event
	}{
		{"chat, first event", "/v1/chat/completions", heldChatBody, "", nil},
		{"chat, later event", "/v1/chat/completions", heldChatBody, "", replyStart},
		{"messages, first event", "/v1/messages", heldMessagesBody, "error", nil},
		{"messages, later event", "/v1/messages", heldMessagesBody, "error", replyStart},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newKeepOpenCore(t, 20)
			resp, body := c.heldReply(t, tc.path, tc.body, tc.pre, replyRefused)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status %d", resp.StatusCode)
			}
			got := replyJSON(t, body)
			e, _ := got["error"].(map[string]any)
			if e == nil || e["message"] != "refused by the test" || e["type"] != "invalid_request_error" {
				t.Errorf("body %s", body)
			}
			if kind, _ := got["type"].(string); kind != tc.kind {
				t.Errorf("type %q, want %q: %s", kind, tc.kind, body)
			}
			if n := c.writeHeaders.Load(); n != 1 {
				t.Errorf("WriteHeader was called %d times", n)
			}
			if ev := c.lastEvent(t); !ev.Failed || ev.Status != http.StatusOK || ev.ErrorCode != llm.CodeInvalidRequest {
				t.Errorf("usage event %+v", ev)
			}
		})
	}
}

func TestNonStreamedKeepAliveErrorBeforeTheIntervalKeepsItsStatus(t *testing.T) {
	c := newKeepOpenCore(t, 60_000)
	limited := []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Scope: llm.ScopeRequest, Status: 429, RetryAfterMS: 2000, Message: "slow down"}}}
	resp, body := c.reply(t, "/v1/chat/completions", heldChatBody, nil, limited)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "2" || !strings.HasPrefix(body, "{") {
		t.Errorf("status %d, headers %v, body %q", resp.StatusCode, resp.Header, body)
	}
	if ev := c.lastEvent(t); !ev.Failed || ev.Status != http.StatusTooManyRequests {
		t.Errorf("usage event %+v", ev)
	}
}

func TestNonStreamedKeepAliveClientGoingAwayCancels(t *testing.T) {
	c := newKeepOpenCore(t, 20)
	c.holding(nil, wholeReply)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := c.post(ctx, "/v1/chat/completions", heldChatBody)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if line, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil || line != "\n" {
		t.Fatalf("filler line %q, %v", line, err)
	}
	cancel()
	c.waitEmpty(t)
	if ev := c.lastEvent(t); !ev.Failed || ev.ErrorCode != llm.CodeCancelled || ev.Status != http.StatusOK {
		t.Errorf("usage event %+v", ev)
	}
}

func TestNonStreamedKeepAliveSendsNothing(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, body, contentType, start string
		everyMS                        int64
	}{
		{"turned off", heldChatBody, "application/json", "{", 0},
		{"streamed request", heldChatStreamBody, "text/event-stream", "data: ", 10},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newKeepOpenCore(t, tc.everyMS)
			h := c.holding(nil, wholeReply)
			type result struct {
				resp *http.Response
				err  error
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			done := make(chan result, 1)
			go func() {
				resp, err := c.post(ctx, "/v1/chat/completions", tc.body)
				done <- result{resp, err}
			}()
			waitEntered(t, h, 1)
			select {
			case r := <-done:
				t.Fatalf("a reply began while the upstream was silent: %+v", r)
			case <-time.After(150 * time.Millisecond):
			}
			close(h.release)
			r := <-done
			if r.err != nil {
				t.Fatal(r.err)
			}
			defer r.resp.Body.Close()
			b, err := io.ReadAll(r.resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if r.resp.Header.Get("Content-Type") != tc.contentType || !strings.HasPrefix(string(b), tc.start) {
				t.Errorf("headers %v, body %q", r.resp.Header, b)
			}
		})
	}
}

func TestNonStreamedKeepAliveSendsTheHeadersDecidedBeforeIt(t *testing.T) {
	t.Parallel()
	start := slices.Clone(replyStart)
	start[0].Response = &llm.ResponseInfo{ID: "r1", Model: "gpt-test", Headers: map[string]string{"x-ratelimit-remaining-requests": "7"}}
	c := newKeepOpenCore(t, 500)
	h := c.holding(start, replyEnd)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := make(chan *http.Response, 1)
	go func() {
		resp, err := c.post(ctx, "/v1/chat/completions", heldChatBody)
		if err != nil {
			t.Error(err)
		}
		got <- resp
	}()
	<-h.entered
	resp := <-got
	close(h.release)
	if resp == nil {
		return
	}
	defer resp.Body.Close()
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get(PinHeader) == "" || resp.Header.Get(ProviderHeader) != "test-ext" || resp.Header.Get("x-ratelimit-remaining-requests") != "7" {
		t.Errorf("headers %v, want the routing and rate-limit headers decided before the filler", resp.Header)
	}
	c.waitEmpty(t)
}

func TestNonStreamedKeepAliveLateErrorIsTheClientsOwnErrorBody(t *testing.T) {
	t.Parallel()
	overloaded := []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Status: 529, Message: "Overloaded"}}}
	for _, tc := range []struct {
		name, path, body string
		check            func(map[string]any) bool
	}{
		{"chat", "/v1/chat/completions", heldChatBody, func(m map[string]any) bool {
			e, _ := m["error"].(map[string]any)
			return e != nil && e["message"] == "Overloaded" && m["choices"] == nil
		}},
		{"responses", "/v1/responses", `{"model":"m1","input":"hi"}`, func(m map[string]any) bool {
			e, _ := m["error"].(map[string]any)
			return e != nil && e["message"] == "Overloaded" && m["output"] == nil
		}},
		{"messages", "/v1/messages", heldMessagesBody, func(m map[string]any) bool {
			e, _ := m["error"].(map[string]any)
			return m["type"] == "error" && e != nil && e["type"] == "overloaded_error" && e["message"] == "Overloaded"
		}},
		{"gemini", "/v1beta/models/m1:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, func(m map[string]any) bool {
			e, _ := m["error"].(map[string]any)
			return e != nil && e["message"] == "Overloaded" && e["status"] != nil && m["candidates"] == nil
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newKeepOpenCore(t, 20)
			resp, body := c.heldReply(t, tc.path, tc.body, nil, overloaded)
			if resp.StatusCode != http.StatusOK {
				t.Errorf("status %d, want the 200 the filler committed", resp.StatusCode)
			}
			if got := replyJSON(t, body); !tc.check(got) {
				t.Errorf("late overload body %s, want the format's own error object and no reply", body)
			}
			if ev := c.lastEvent(t); !ev.Failed || ev.ErrorCode != llm.CodeUnavailable {
				t.Errorf("usage event %+v, want the request recorded as failed with the upstream's code", ev)
			}
		})
	}
}

type timingOut struct {
	ctx   context.Context
	after time.Duration
}

func (s timingOut) Next() llm.Event {
	select {
	case <-s.ctx.Done():
		return llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled, Message: "the request was cancelled"}}
	case <-time.After(s.after):
		return llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Retryable: true, Scope: llm.ScopeEndpoint, Message: "the upstream sent nothing in time"}}
	}
}

func (timingOut) Close() {}

func silentFor(d time.Duration) func(context.Context) route.Stream {
	return func(ctx context.Context) route.Stream { return timingOut{ctx, d} }
}

func answering(ctx context.Context) route.Stream { return &sliceStream{evs: wholeReply} }

func heldBy(h *hold, pre, post []llm.Event) func(context.Context) route.Stream {
	return func(ctx context.Context) route.Stream { return &held{ctx: ctx, h: h, pre: pre, post: post} }
}

func newFailoverCore(t *testing.T, everyMS int64, replies map[string]func(context.Context) route.Stream, ids ...string) *keepOpenCore {
	t.Helper()
	return newRoutedKeepOpenCore(t, everyMS, route.Config{}, replies, ids...)
}

func newRoutedKeepOpenCore(t *testing.T, everyMS int64, cfg route.Config, replies map[string]func(context.Context) route.Stream, ids ...string) *keepOpenCore {
	t.Helper()
	c := newKeepOpenCore(t, everyMS)
	attempt := func(ctx context.Context, _ string, a protocol.Account, _ llm.Request) route.Stream {
		return replies[a.ID](ctx)
	}
	var accounts []route.Account
	for _, id := range ids {
		accounts = append(accounts, route.Account{ID: id, Extension: "test-ext", Kind: protocol.CredentialOAuth})
	}
	cfg.Strategy = route.StrategyFillFirst
	router, err := route.New(cfg, accounts, attempt, c.state)
	if err != nil {
		t.Fatal(err)
	}
	c.g.Router, c.g.Attempt = router, attempt
	return c
}

func (c *keepOpenCore) whole(t *testing.T) (*http.Response, string, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sent := time.Now()
	resp, err := c.post(ctx, "/v1/chat/completions", heldChatBody)
	headed := time.Since(sent)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	c.waitEmpty(t)
	return resp, string(b), headed
}

func TestNonStreamedKeepAliveWaitsForFailoverBeforeCommittingTheStatus(t *testing.T) {
	t.Parallel()
	c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": silentFor(300 * time.Millisecond), "b": answering}, "a", "b")
	resp, body, _ := c.whole(t)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "{") {
		t.Fatalf("a timed out, then b answered: status %d, body %q; want b's answer with nothing sent before it", resp.StatusCode, body)
	}
	if got := replyJSON(t, body); got["choices"] == nil {
		t.Errorf("body %s, want b's answer", body)
	}
	if resp.Header.Get(PinHeader) != c.state.PublicID("b") || resp.Header.Get(AttemptsHeader) != "2" {
		t.Errorf("headers %v, want b's routing headers after two attempts", resp.Header)
	}
}

func TestNonStreamedKeepAliveWhenEveryAccountTimesOut(t *testing.T) {
	t.Parallel()
	t.Run("each within the interval", func(t *testing.T) {
		c := newFailoverCore(t, 800, map[string]func(context.Context) route.Stream{"a": silentFor(500 * time.Millisecond), "b": silentFor(500 * time.Millisecond)}, "a", "b")
		resp, body, _ := c.whole(t)
		if resp.StatusCode != http.StatusGatewayTimeout || !strings.HasPrefix(body, "{") {
			t.Fatalf("a and b each timed out within the interval, together past it: status %d, body %q; want 504 with the error and no blank line before it", resp.StatusCode, body)
		}
		if resp.Header.Get(PinHeader) != c.state.PublicID("b") || resp.Header.Get(AttemptsHeader) != "2" {
			t.Errorf("headers %v, want the routing headers of the last account tried", resp.Header)
		}
		if e := c.lastEvent(t); !e.Failed || e.Status != http.StatusGatewayTimeout || e.ErrorCode != llm.CodeExtensionTimeout {
			t.Errorf("usage event %+v", e)
		}
	})
	t.Run("the last one past the interval", func(t *testing.T) {
		const first = 300 * time.Millisecond
		c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": silentFor(first), "b": silentFor(200 * time.Millisecond)}, "a", "b")
		resp, body, headed := c.whole(t)
		if headed < first {
			t.Errorf("the status came %v after the request, before a timed out", headed)
		}
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "\n") {
			t.Fatalf("status %d, body %q; want 200 and blank lines while b, the last account, was silent", resp.StatusCode, body)
		}
		e, _ := replyJSON(t, strings.TrimLeft(body, "\n"))["error"].(map[string]any)
		if p, _ := e["pluxy"].(map[string]any); p == nil || len(p["tried"].([]any)) != 2 {
			t.Errorf("body %s, want the timeout naming both accounts tried", body)
		}
	})
}

func TestNonStreamedKeepAliveStartsOnlyAfterFailover(t *testing.T) {
	t.Parallel()
	const first = 300 * time.Millisecond
	h := newHold()
	c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": silentFor(first), "b": heldBy(h, nil, wholeReply)}, "a", "b")
	resp, body, headed := c.heldOpen(t, h)
	if headed < first {
		t.Errorf("the status came %v after the request, before a timed out", headed)
	}
	if resp.StatusCode != http.StatusOK || replyJSON(t, body)["choices"] == nil {
		t.Errorf("status %d, body %q", resp.StatusCode, body)
	}
}

func TestNonStreamedKeepAliveHoldsTheLastAttemptOpen(t *testing.T) {
	t.Parallel()
	t.Run("one account that times out", func(t *testing.T) {
		c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": silentFor(200 * time.Millisecond)}, "a")
		resp, body, _ := c.whole(t)
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "\n") {
			t.Fatalf("status %d, body %q; want 200 and blank lines while the only account was silent", resp.StatusCode, body)
		}
		got := replyJSON(t, strings.TrimLeft(body, "\n"))
		if e, _ := got["error"].(map[string]any); e == nil || e["message"] != "the upstream sent nothing in time" {
			t.Errorf("body %s, want the timeout as an error body", body)
		}
	})
	t.Run("a slow answer from the last account", func(t *testing.T) {
		h := newHold()
		down := func(context.Context) route.Stream {
			return &sliceStream{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "unreachable"}}}}
		}
		c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": down, "b": heldBy(h, nil, wholeReply)}, "a", "b")
		resp, body, _ := c.heldOpen(t, h)
		if resp.StatusCode != http.StatusOK || replyJSON(t, body)["choices"] == nil {
			t.Errorf("status %d, body %q", resp.StatusCode, body)
		}
	})
	t.Run("a reply begun while another account remains", func(t *testing.T) {
		h := newHold()
		c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": heldBy(h, replyStart, replyEnd), "b": answering}, "a", "b")
		resp, body, _ := c.heldOpen(t, h)
		if resp.StatusCode != http.StatusOK || replyJSON(t, body)["choices"] == nil || resp.Header.Get(PinHeader) != c.state.PublicID("a") {
			t.Errorf("status %d, headers %v, body %q", resp.StatusCode, resp.Header, body)
		}
	})
}

func (c *keepOpenCore) heldOpen(t *testing.T, h *hold) (*http.Response, string, time.Duration) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sent := time.Now()
	resp, err := c.post(ctx, "/v1/chat/completions", heldChatBody)
	headed := time.Since(sent)
	if err != nil {
		t.Fatalf("nothing was sent while the last attempt was silent: %v", err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	for range 3 {
		if line, err := r.ReadString('\n'); err != nil || line != "\n" {
			t.Fatalf("filler line %q, %v", line, err)
		}
	}
	close(h.release)
	rest, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	c.waitEmpty(t)
	return resp, strings.TrimLeft(string(rest), "\n"), headed
}

func TestNonStreamedKeepAliveSendsNothingWhileAnotherAccountRemains(t *testing.T) {
	t.Parallel()
	h := newHold()
	c := newFailoverCore(t, 20, map[string]func(context.Context) route.Stream{"a": heldBy(h, nil, wholeReply), "b": answering}, "a", "b")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type result struct {
		resp *http.Response
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := c.post(ctx, "/v1/chat/completions", heldChatBody)
		done <- result{resp, err}
	}()
	waitEntered(t, h, 1)
	select {
	case r := <-done:
		t.Fatalf("a reply began while a was silent and b could still answer: %+v", r)
	case <-time.After(150 * time.Millisecond):
	}
	close(h.release)
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer r.resp.Body.Close()
	b, err := io.ReadAll(r.resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if r.resp.StatusCode != http.StatusOK || !strings.HasPrefix(string(b), "{") {
		t.Errorf("status %d, body %q; want a's answer with nothing before it", r.resp.StatusCode, b)
	}
	c.waitEmpty(t)
}

func TestNonStreamedKeepAliveHoldsAWaitForACoolingAccountOpen(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	limited := func(ctx context.Context) route.Stream {
		if calls.Add(1) == 1 {
			return &sliceStream{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: 3000, Message: "slow down"}}}}
		}
		return answering(ctx)
	}
	c := newRoutedKeepOpenCore(t, 20, route.Config{MaxWaitMS: 2000}, map[string]func(context.Context) route.Stream{"a": limited}, "a")
	if resp, body, _ := c.whole(t); resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("the first request: status %d, body %q; want the 429 that cools the account for longer than max_wait_ms", resp.StatusCode, body)
	}
	time.Sleep(1500 * time.Millisecond)
	resp, body, headed := c.whole(t)
	if headed > time.Second || resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "\n") {
		t.Errorf("the only account cooling for 1.5s more, max_wait_ms 2000: status %d after %v, body %q; want 200 and blank lines while pluxy waits", resp.StatusCode, headed, body)
	}
	if replyJSON(t, strings.TrimLeft(body, "\n"))["choices"] == nil {
		t.Errorf("body %q, want the answer after the wait", body)
	}
}

func TestNonStreamedKeepAliveHoldsAWaitAfterFailoverOpen(t *testing.T) {
	t.Parallel()
	limited := func(ms int64) []llm.Event {
		return []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: ms, Message: "slow down"}}}
	}
	h := newHold()
	var calls atomic.Int64
	limitedOnce := func(ctx context.Context) route.Stream {
		if calls.Add(1) == 1 {
			return &sliceStream{evs: limited(1500)}
		}
		return answering(ctx)
	}
	c := newRoutedKeepOpenCore(t, 20, route.Config{MaxWaitMS: 5000}, map[string]func(context.Context) route.Stream{"a": heldBy(h, nil, limited(60_000)), "b": limitedOnce}, "a", "b")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	type result struct {
		resp *http.Response
		body []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := c.post(ctx, "/v1/chat/completions", heldChatBody)
		if err != nil {
			done <- result{err: err}
			return
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		done <- result{resp, b, err}
	}()
	waitEntered(t, h, 1)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+"/v1/chat/completions", strings.NewReader(heldChatBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set(PinHeader, "b")
	go func() {
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	for calls.Load() == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("the request pinned to b never reached it")
		case <-time.After(time.Millisecond):
		}
	}
	close(h.release)
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if body := string(r.body); r.resp.StatusCode != http.StatusOK || !strings.HasPrefix(body, "\n") || replyJSON(t, strings.TrimLeft(body, "\n"))["choices"] == nil {
		t.Errorf("a refused, then pluxy waited about 1.5s for b: status %d, body %q; want 200 and blank lines while it waits, then b's answer", r.resp.StatusCode, body)
	}
	c.waitEmpty(t)
}
