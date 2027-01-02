package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func usageLimitError() *llm.Error {
	at := time.Now()
	u := &llm.UsageLimit{Model: "gpt-5", Provider: "codex", ResetsAt: at.Add(2 * time.Hour), WindowMinutes: 300, LastError: "usage_limit_reached: limit", At: at}
	return &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: "usage_limit_reached", Message: u.Message(),
		RetryAfterMS: (2 * time.Hour).Milliseconds(), UsageLimit: u}
}

func TestUsageLimitReplies(t *testing.T) {
	for name, f := range map[string]clientFormat{"chat": chatFormat, "responses": responsesFormat, "gemini": geminiFormat, "messages": messagesFormat} {
		e := usageLimitError()
		w := httptest.NewRecorder()
		if st := f.writeError(w, e); st != 429 || w.Code != 429 {
			t.Errorf("%s: status %d", name, w.Code)
		}
		h := w.Header()
		if h.Get("Retry-After") != "" || h.Get("X-Should-Retry") != "false" || h.Get("X-Codex-Primary-Window-Minutes") != "300" ||
			h.Get("X-Codex-Primary-Used-Percent") != "100" || h.Get("X-Codex-Primary-Reset-At") == "" {
			t.Errorf("%s: headers %v", name, h)
		}
		wantUnified := 0
		if name == "messages" {
			wantUnified = 6
		}
		if got := unifiedHeaders(h); len(got) != wantUnified {
			t.Errorf("%s: unified rate-limit headers %v, want %d", name, got, wantUnified)
		}
		var b struct {
			Type  string
			Error map[string]any
		}
		if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b.Error["resets_at"] != float64(e.UsageLimit.ResetsAt.Unix()) || b.Error["reset_seconds"] != 7200.0 {
			t.Errorf("%s: resets_at %v, reset_seconds %v, want the reset 2 hours away", name, b.Error["resets_at"], b.Error["reset_seconds"])
		}
		if name == "messages" {
			msg, _ := b.Error["message"].(string)
			if b.Type != "error" || b.Error["type"] != "rate_limit_error" || b.Error["retryable"] != false || b.Error["resets_at"] == nil ||
				!strings.HasPrefix(msg, "Every codex account for gpt-5 has reached its 5-hour limit. It resets in 2h, at ") {
				t.Errorf("messages body = %s", w.Body)
			}
			continue
		}
		code := any("model_cooldown")
		if name == "gemini" {
			code = 429.0
			if got := fmt.Sprint(b.Error["status"], b.Error["details"]); got != "RESOURCE_EXHAUSTED[map[@type:type.googleapis.com/google.rpc.RetryInfo retryDelay:7200s]]" {
				t.Errorf("Google's clients read the wait from the status and details, got %s", got)
			}
		}
		if b.Error["type"] != "usage_limit_reached" || b.Error["code"] != code || b.Error["retryable"] != false || b.Error["limit_window_minutes"] != 300.0 {
			t.Errorf("%s body = %s", name, w.Body)
		}
	}
	w := httptest.NewRecorder()
	chatFormat.writeError(w, &llm.Error{Code: llm.CodeQuota, Status: 429, RetryAfterMS: 1500})
	if w.Header().Get("Retry-After") != "2" || w.Header().Get("X-Should-Retry") != "" {
		t.Errorf("plain 429 headers = %v", w.Header())
	}
}

func unifiedHeaders(h http.Header) map[string]string {
	out := map[string]string{}
	for k := range h {
		if rest, ok := strings.CutPrefix(strings.ToLower(k), "anthropic-ratelimit-unified-"); ok {
			out[rest] = h.Get(k)
		}
	}
	return out
}

func TestUsageLimitTellsAMessagesClientWhenQuotaReturns(t *testing.T) {
	const messages = `{"model":"m","max_tokens":8,"messages":[{"role":"user","content":"hi"}]`
	for _, tc := range []struct {
		name  string
		reset time.Duration
		told  bool
	}{{"reset hours away", 2 * time.Hour, true}, {"reset minutes away", 4 * time.Minute, false}} {
		for _, call := range []struct{ name, path, body string }{
			{"messages", "/v1/messages", messages + `}`},
			{"stream", "/v1/messages", messages + `,"stream":true}`},
			{"count_tokens", "/v1/messages/count_tokens", messages + `}`},
		} {
			t.Run(tc.name+" "+call.name, func(t *testing.T) {
				attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
					return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeQuota, Status: 429, Retryable: true,
						Scope: llm.ScopeCredential, RetryAfterMS: tc.reset.Milliseconds(), QuotaWindowMinutes: 7 * 24 * 60, Message: "used up",
						Headers: map[string]string{"anthropic-ratelimit-unified-7d-utilization": "1"}}}}}
				}
				router, err := route.New(route.Config{}, []route.Account{{ID: "a"}}, attempt, nil)
				if err != nil {
					t.Fatal(err)
				}
				cfg := &Config{ClientKeys: []string{"k"}}
				if err := cfg.CORS.prepare(); err != nil {
					t.Fatal(err)
				}
				src := &swapSource{}
				src.g.Store(&Generation{Config: cfg, Router: router, Attempt: attempt, Count: attempt})
				srv := httptest.NewServer(NewHandler(src, nil))
				t.Cleanup(srv.Close)
				req, _ := http.NewRequest("POST", srv.URL+call.path, strings.NewReader(call.body))
				req.Header.Set("X-Api-Key", "k")
				before := time.Now()
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != 429 {
					t.Fatalf("status %d, headers %v", resp.StatusCode, resp.Header)
				}
				got := unifiedHeaders(resp.Header)
				if !tc.told {
					if want := map[string]string{"7d-utilization": "1"}; !maps.Equal(got, want) {
						t.Errorf("unified headers on the retryable 429: %v, want only the account's own %v", got, want)
					}
					return
				}
				reset, err := strconv.ParseInt(got["reset"], 10, 64)
				if err != nil || reset < before.Add(tc.reset).Unix() || reset > time.Now().Add(tc.reset).Unix() {
					t.Errorf("reset = %q, want Unix seconds %v from now", got["reset"], tc.reset)
				}
				want := map[string]string{"status": "rejected", "reset": got["reset"], "overage-status": "rejected",
					"representative-claim": "seven_day", "7d-status": "rejected", "7d-reset": got["reset"]}
				if !maps.Equal(got, want) {
					t.Errorf("unified headers = %v, want %v", got, want)
				}
			})
		}
	}
}

func TestUsageLimitEndsChatStreamWithDone(t *testing.T) {
	for _, e := range []*llm.Error{usageLimitError(), {Code: llm.CodeQuota, Status: 429, Message: "used up"}} {
		var buf bytes.Buffer
		sw := openaichat.NewStreamWriter(&buf, false)
		_ = sw.Write(llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "gpt-5"}})
		_ = sw.Write(llm.Event{Type: llm.EventError, Error: e})
		done := strings.HasSuffix(buf.String(), "data: [DONE]\n\n")
		if done != (e.UsageLimit != nil) {
			t.Errorf("usage limit %v: stream ends with [DONE] = %v:\n%s", e.UsageLimit != nil, done, buf.String())
		}
	}
}

func TestNearQuotaResetReplies(t *testing.T) {
	for name, f := range map[string]clientFormat{"chat": chatFormat, "responses": responsesFormat, "gemini": geminiFormat, "messages": messagesFormat} {
		reset := time.Now().Add(4 * time.Minute)
		w := httptest.NewRecorder()
		f.writeError(w, &llm.Error{Code: llm.CodeQuota, Status: 429, Message: "used up", RetryAfterMS: (4 * time.Minute).Milliseconds(), QuotaResetsAt: reset})
		if w.Code != 429 || w.Header().Get("Retry-After") != "240" || w.Header().Get("X-Should-Retry") != "" {
			t.Errorf("%s: status %d, headers %v", name, w.Code, w.Header())
		}
		var b struct {
			Error map[string]any
		}
		if err := json.Unmarshal(w.Body.Bytes(), &b); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b.Error["resets_at"] != float64(reset.Unix()) || b.Error["reset_seconds"] != 240.0 || b.Error["message"] != "used up" {
			t.Errorf("%s body = %s", name, w.Body)
		}
	}
	w := httptest.NewRecorder()
	chatFormat.writeError(w, &llm.Error{Code: llm.CodeQuota, Status: 429, Message: "used up", RetryAfterMS: 1500})
	if strings.Contains(w.Body.String(), "reset") {
		t.Errorf("a quota error without a known reset names one: %s", w.Body)
	}
}

type wsErrorMessage struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Error   map[string]any    `json:"error"`
	raw     []byte
}

func sendWebSocketError(t *testing.T, e *llm.Error) wsErrorMessage {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = (&wsSocket{conn: c, ctx: r.Context()}).sendError(e)
		_, _, _ = c.Read(r.Context())
	}))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var m wsErrorMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	m.raw = data
	return m
}

func TestNearQuotaResetOnWebSocketKeepsTheUpstreamError(t *testing.T) {
	reset := time.Now().Add(4 * time.Minute)
	e := &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: "usage_limit_reached", Message: "used up",
		RetryAfterMS: (4 * time.Minute).Milliseconds(), QuotaResetsAt: reset,
		Raw: json.RawMessage(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus"}}`)}
	m := sendWebSocketError(t, e)
	if m.Status != 429 || m.Headers["Retry-After"] != "240" || m.Error["plan_type"] != "plus" ||
		m.Error["resets_at"] != float64(reset.Unix()) || m.Error["reset_seconds"] != 240.0 {
		t.Errorf("message = %s, want the upstream's error with the reset and Retry-After 240", m.raw)
	}
}

func TestQuotaResetOnWebSocketLeavesRetryAfterOutWhenWaitingCannotHelp(t *testing.T) {
	at := time.Now()
	reset := at.Add(4 * time.Minute)
	e := &llm.Error{Code: llm.CodeQuota, Status: 429, ProviderCode: "usage_limit_reached", Message: "used up",
		RetryAfterMS: (4 * time.Minute).Milliseconds(), QuotaResetsAt: reset,
		Exhausted: &llm.Exhausted{At: at, Until: at.Add(3 * time.Hour)},
		Raw:       json.RawMessage(`{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`)}
	m := sendWebSocketError(t, e)
	if _, ok := m.Headers["Retry-After"]; ok || m.Headers["X-Should-Retry"] != "false" {
		t.Errorf("message = %s, want no Retry-After and X-Should-Retry false, as over HTTP, when no account serves for hours", m.raw)
	}
	w := httptest.NewRecorder()
	chatFormat.writeError(w, e)
	if w.Header().Get("Retry-After") != "" || w.Header().Get("X-Should-Retry") != "false" {
		t.Errorf("HTTP headers = %v, want the same rule as the WebSocket", w.Header())
	}
}

func retryableFarError(until time.Duration, retryable bool) *llm.Error {
	at := time.Now()
	x := &llm.Exhausted{At: at, Retryable: retryable}
	if until > 0 {
		x.Until = at.Add(until)
	}
	return &llm.Error{Code: llm.CodeRateLimit, Status: 429, ProviderCode: "model_cooldown", Message: "every account is cooling down",
		RetryAfterMS: until.Milliseconds(), Exhausted: x}
}

func TestRetryableQuotaModeRepliesAllowRetryOnEveryFormat(t *testing.T) {
	for name, f := range map[string]clientFormat{"chat": chatFormat, "responses": responsesFormat, "gemini": geminiFormat, "messages": messagesFormat} {
		for _, tc := range []struct {
			what                 string
			e                    *llm.Error
			wantRetry, wantAfter string
		}{
			{"retryable, reset 3 hours away", retryableFarError(3*time.Hour, true), "true", "10800"},
			{"retryable, reset 90 seconds away", retryableFarError(90*time.Second, true), "true", "90"},
			{"retryable, a person must act", retryableFarError(0, false), "false", ""},
			{"usage-limit, reset 3 hours away", retryableFarError(3*time.Hour, false), "false", ""},
		} {
			w := httptest.NewRecorder()
			f.writeError(w, tc.e)
			if w.Code != 429 || w.Header().Get("X-Should-Retry") != tc.wantRetry || w.Header().Get("Retry-After") != tc.wantAfter {
				t.Errorf("%s, %s: status %d, X-Should-Retry %q, Retry-After %q; want 429, %q and %q", name, tc.what, w.Code,
					w.Header().Get("X-Should-Retry"), w.Header().Get("Retry-After"), tc.wantRetry, tc.wantAfter)
			}
			if strings.Contains(w.Body.String(), "resets_at") {
				t.Errorf("%s, %s: body names a reset: %s", name, tc.what, w.Body)
			}
		}
	}
}

func TestRetryableQuotaModeClampsAnAbsurdlyFarReset(t *testing.T) {
	e := retryableFarError(0, true)
	e.Exhausted.Until = time.Unix(1<<62, 0)
	w := httptest.NewRecorder()
	chatFormat.writeError(w, e)
	if got, want := w.Header().Get("Retry-After"), strconv.FormatInt(int64(sdk.MaxRetryAfter/time.Second), 10); got != want {
		t.Errorf("Retry-After = %q, want %q (sdk.MaxRetryAfter)", got, want)
	}
}

func TestServerErrorGetsNoRetryHeadersInRetryableMode(t *testing.T) {
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint, Message: "upstream returned 500"}}}}
	}
	cfg := route.Config{QuotaResponseMode: route.QuotaRetryable}
	router, err := route.New(cfg, []route.Account{{ID: "a"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}, Routing: cfg}, Router: router, Attempt: attempt}}, nil))
	t.Cleanup(srv.Close)
	for range 2 {
		req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
		req.Header.Set("Authorization", "Bearer k")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.Header.Get("X-Should-Retry") == "true" {
			t.Errorf("status %d, headers %v, want no X-Should-Retry true on a server error", resp.StatusCode, resp.Header)
		}
	}
}

func TestRetryableQuotaModeRepliesAllowRetryOnWebSocket(t *testing.T) {
	m := sendWebSocketError(t, retryableFarError(3*time.Hour, true))
	if m.Status != 429 || m.Headers["Retry-After"] != "10800" || m.Headers["X-Should-Retry"] != "true" {
		t.Errorf("retryable, reset 3 hours away: message %s, want 429, Retry-After 10800 and X-Should-Retry true", m.raw)
	}
}

func TestLongModelLimitOverShortQuotaStopsTheClientOnEveryTransport(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		message bool
	}{{"", true}, {route.QuotaUsageLimit, true}, {route.QuotaRetryable, false}} {
		t.Run("mode "+tc.mode, func(t *testing.T) {
			attempt := func(_ context.Context, _ string, _ protocol.Account, req llm.Request) route.Stream {
				e := llm.Error{Code: llm.CodeQuota, Status: 429, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: (4 * time.Minute).Milliseconds(), Message: "used up"}
				if req.Model == "m" {
					e = llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeModel, RetryAfterMS: (3 * time.Hour).Milliseconds(), Message: "slow down"}
				}
				return &events{evs: []llm.Event{{Type: llm.EventError, Error: &e}}}
			}
			router, err := route.New(route.Config{QuotaResponseMode: tc.mode}, []route.Account{{ID: "a"}}, attempt, nil)
			if err != nil {
				t.Fatal(err)
			}
			cfg := &Config{ClientKeys: []string{"k"}, Routing: route.Config{QuotaResponseMode: tc.mode}}
			if err := cfg.CORS.prepare(); err != nil {
				t.Fatal(err)
			}
			src := &swapSource{}
			src.g.Store(&Generation{Config: cfg, Router: router, Attempt: attempt})
			srv := httptest.NewServer(NewHandler(src, nil))
			t.Cleanup(srv.Close)
			chat := func(model string) *http.Response {
				req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`))
				req.Header.Set("Authorization", "Bearer k")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				return resp
			}
			chat("m")
			chat("other")
			resp := chat("m")
			if resp.StatusCode != 429 || resp.Header.Get("X-Should-Retry") != "false" || resp.Header.Get("Retry-After") != "" {
				t.Fatalf("HTTP: status %d, headers %v, want 429, X-Should-Retry false and no Retry-After", resp.StatusCode, resp.Header)
			}

			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{
				HTTPHeader: http.Header{"Authorization": {"Bearer k"}}})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create","model":"m","input":[{"role":"user","content":"hi"}]}`)); err != nil {
				t.Fatal(err)
			}
			_, data, err := c.Read(ctx)
			if !tc.message {
				if err != nil || !strings.Contains(string(data), `"type":"response.failed"`) || !strings.Contains(string(data), `"code":"rate_limit_exceeded"`) {
					t.Fatalf("WebSocket message %s (%v), want a response.failed the client retries", data, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("WebSocket: %v, want an error message as over HTTP", err)
			}
			var m wsErrorMessage
			if err := json.Unmarshal(data, &m); err != nil {
				t.Fatal(err)
			}
			if _, ok := m.Headers["Retry-After"]; m.Status != 429 || ok || m.Headers["X-Should-Retry"] != "false" {
				t.Errorf("WebSocket message %s, want 429, X-Should-Retry false and no Retry-After", data)
			}
		})
	}
}

func TestAccountAPersonMustFixStopsTheClientOnEveryTransportInEveryMode(t *testing.T) {
	for _, refusal := range []llm.Error{
		{Code: llm.CodeAuth, Status: 401, Retryable: true, Scope: llm.ScopeCredential, Message: "sign in again"},
		{Code: llm.CodeAccountClosed, Status: 403, Retryable: true, Scope: llm.ScopeCredential, Message: "account closed"},
	} {
		for _, mode := range []string{route.QuotaUsageLimit, route.QuotaRetryable} {
			t.Run(refusal.Code+" mode "+mode, func(t *testing.T) {
				attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
					e := refusal
					return &events{evs: []llm.Event{{Type: llm.EventError, Error: &e}}}
				}
				router, err := route.New(route.Config{QuotaResponseMode: mode}, []route.Account{{ID: "a"}}, attempt, nil)
				if err != nil {
					t.Fatal(err)
				}
				cfg := &Config{ClientKeys: []string{"k"}, Routing: route.Config{QuotaResponseMode: mode}}
				if err := cfg.CORS.prepare(); err != nil {
					t.Fatal(err)
				}
				src := &swapSource{}
				src.g.Store(&Generation{Config: cfg, Router: router, Attempt: attempt})
				srv := httptest.NewServer(NewHandler(src, nil))
				t.Cleanup(srv.Close)
				chat := func() *http.Response {
					req, _ := http.NewRequest("POST", srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`))
					req.Header.Set("Authorization", "Bearer k")
					resp, err := http.DefaultClient.Do(req)
					if err != nil {
						t.Fatal(err)
					}
					resp.Body.Close()
					return resp
				}
				for range 3 {
					chat()
				}
				resp := chat()
				if resp.Header.Get("X-Should-Retry") != "false" {
					t.Fatalf("HTTP: status %d, headers %v, want X-Should-Retry false once no account can serve until a person acts", resp.StatusCode, resp.Header)
				}

				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{
					HTTPHeader: http.Header{"Authorization": {"Bearer k"}}})
				if err != nil {
					t.Fatal(err)
				}
				defer c.CloseNow()
				if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create","model":"m","input":[{"role":"user","content":"hi"}]}`)); err != nil {
					t.Fatal(err)
				}
				_, data, err := c.Read(ctx)
				if err != nil {
					t.Fatalf("WebSocket: %v, want an error message as over HTTP", err)
				}
				var m wsErrorMessage
				if err := json.Unmarshal(data, &m); err != nil {
					t.Fatal(err)
				}
				if m.Status != resp.StatusCode || m.Headers["X-Should-Retry"] != "false" {
					t.Errorf("WebSocket message %s, want status %d and X-Should-Retry false, as over HTTP", data, resp.StatusCode)
				}
			})
		}
	}
}

func TestPinnedQuotaFailureDoesNotExhaustOtherAccounts(t *testing.T) {
	const side = "side-project"
	const body = `{"model":"m","messages":[{"role":"user","content":"hi"}]}`
	state := route.NewState()
	var attempts []string
	attempt := func(_ context.Context, _ string, a protocol.Account, _ llm.Request) route.Stream {
		attempts = append(attempts, a.ID)
		if a.ID == side {
			return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeQuota, Status: 429,
				Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: time.Hour.Milliseconds(), QuotaWindowMinutes: 300}}}}
		}
		return &events{evs: []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{Model: "m"}}, {Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}}}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: side}, {ID: "work"}}, attempt, state)
	if err != nil {
		t.Fatal(err)
	}
	var records []usage.Event
	src := &swapSource{}
	src.g.Store(&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: attempt,
		Listening: func() bool { return true }, Finished: func(e usage.Event) { records = append(records, e) }})
	h := NewHandler(src, nil)
	public := state.PublicID(side)
	for i, pin := range []string{side, public} {
		w := postEndpoint(h, "/v1/chat/completions", body, map[string]string{PinHeader: pin})
		if w.Code != 429 || w.Header().Get("X-Should-Retry") != "false" || !strings.Contains(w.Body.String(), "pinned account") ||
			strings.Contains(w.Body.String(), side) || strings.Contains(w.Body.String(), "Every account") {
			t.Errorf("pinned request %d: %d %s", i, w.Code, w.Body)
		}
		if len(records) != i+1 {
			t.Fatalf("got %d records after request %d", len(records), i+1)
		}
		e := records[i]
		if !e.Failed || e.Status != 429 || e.RetryAt == nil || e.PinnedAccount != public || !strings.Contains(e.Error, "pinned account") {
			t.Errorf("pinned failure: %+v", e)
		}
	}
	if e := records[0]; e.Account != side || e.Attempts != 1 || len(e.Tried) != 1 || e.Why != route.WhyPinned {
		t.Errorf("upstream refusal: %+v", e)
	}
	if e := records[1]; e.Account != "" || e.Attempts != 0 || len(e.Tried) != 0 || e.CostUSD != nil || len(e.LeftOut) != 1 || e.LeftOut[0].Account != public {
		t.Errorf("blocked before any attempt: %+v", e)
	}
	w := postEndpoint(h, "/v1/chat/completions", body, nil)
	if w.Code != 200 || strings.Join(attempts, ",") != side+",work" {
		t.Fatalf("unpinned control: %d %s, attempts %v", w.Code, w.Body, attempts)
	}
}
