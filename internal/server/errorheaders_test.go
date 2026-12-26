package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestRetryAfterOnUnavailable(t *testing.T) {
	formats := map[string]clientFormat{"chat": chatFormat, "responses": responsesFormat, "messages": messagesFormat, "gemini": geminiFormat}
	for name, f := range formats {
		for _, status := range []int{http.StatusTooManyRequests, http.StatusServiceUnavailable, 529} {
			w := httptest.NewRecorder()
			if got := f.writeError(w, &llm.Error{Code: llm.CodeUnavailable, Status: status, RetryAfterMS: 1500}); got != status {
				t.Fatalf("%s: status = %d, want %d", name, got, status)
			}
			if got := w.Header().Get("Retry-After"); got != "2" {
				t.Errorf("%s %d: Retry-After = %q, want 2", name, status, got)
			}
			w = httptest.NewRecorder()
			f.writeError(w, &llm.Error{Code: llm.CodeUnavailable, Status: status})
			if got := w.Header().Get("Retry-After"); got != "" {
				t.Errorf("%s %d with no wait: Retry-After = %q, want none", name, status, got)
			}
		}
		w := httptest.NewRecorder()
		f.writeError(w, &llm.Error{Code: llm.CodeUpstream, Status: http.StatusBadGateway, RetryAfterMS: 1500})
		if got := w.Header().Get("Retry-After"); got != "" {
			t.Errorf("%s 502: Retry-After = %q, want none", name, got)
		}
	}
}

func TestClientKeyRefusalSaysDoNotRetry(t *testing.T) {
	h := NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}}}, nil)
	sent := 0
	for _, c := range []struct{ method, path string }{
		{http.MethodPost, "/v1/chat/completions"},
		{http.MethodPost, "/v1/responses"},
		{http.MethodPost, "/v1/messages"},
		{http.MethodPost, "/v1/messages/count_tokens"},
		{http.MethodPost, "/v1beta/models/m:generateContent"},
		{http.MethodPost, "/v1/responses/compact"},
		{http.MethodGet, "/v1/models"},
		{http.MethodGet, "/v1beta/models"},
		{http.MethodGet, "/v1/responses"},
	} {
		for _, key := range []string{"", "wrong"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest(c.method, c.path, strings.NewReader("{}"))
			r.RemoteAddr = "[2001:db8:" + strconv.Itoa(sent) + "::1]:1234"
			sent++
			if key != "" {
				r.Header.Set("Authorization", "Bearer "+key)
			}
			h.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized || w.Header().Get("X-Should-Retry") != "false" {
				t.Errorf("%s %s key %q: status %d, X-Should-Retry %q; want 401 and false", c.method, c.path, key, w.Code, w.Header().Get("X-Should-Retry"))
			}
		}
	}
	w := httptest.NewRecorder()
	chatFormat.writeError(w, &llm.Error{Code: llm.CodeAuth, Status: http.StatusUnauthorized, ProviderCode: "invalid_api_key", Message: "missing or invalid API key"})
	if got := w.Header().Get("X-Should-Retry"); got != "" {
		t.Errorf("an upstream's 401: X-Should-Retry = %q, want none", got)
	}
}

func exhaustedError(code string, status int, wait time.Duration) *llm.Error {
	at := time.Now()
	x := &llm.Exhausted{At: at}
	if wait > 0 {
		x.Until = at.Add(wait)
	}
	return &llm.Error{Code: code, Status: status, Message: "no account can serve the request", RetryAfterMS: wait.Milliseconds(), Exhausted: x}
}

func TestExhaustedReplySaysWhetherToRetry(t *testing.T) {
	formats := map[string]clientFormat{"chat": chatFormat, "responses": responsesFormat, "messages": messagesFormat, "gemini": geminiFormat}
	for name, f := range formats {
		for _, c := range []struct {
			what string
			e    *llm.Error
			stop bool
		}{
			{"soonest in 6831s", exhaustedError(llm.CodeRateLimit, http.StatusTooManyRequests, 6831*time.Second), true},
			{"every account needs a sign-in", exhaustedError(llm.CodeNotFound, http.StatusNotFound, 0), true},
			{"no provider runs", exhaustedError(llm.CodeExtensionUnavailable, http.StatusServiceUnavailable, 0), true},
			{"soonest in 30s", exhaustedError(llm.CodeRateLimit, http.StatusTooManyRequests, 30*time.Second), false},
			{"soonest in 5m", exhaustedError(llm.CodeQuota, http.StatusTooManyRequests, 5*time.Minute), false},
		} {
			w := httptest.NewRecorder()
			status := f.writeError(w, c.e)
			plain := *c.e
			plain.Exhausted = nil
			want := httptest.NewRecorder()
			wantStatus := f.writeError(want, &plain)
			if status != wantStatus || w.Code != want.Code || w.Body.String() != want.Body.String() {
				t.Errorf("%s, %s: reply %d %s, want %d %s as without the mark", name, c.what, w.Code, w.Body, want.Code, want.Body)
			}
			retry, after := w.Header().Get("X-Should-Retry"), w.Header().Get("Retry-After")
			switch {
			case c.stop && (retry != "false" || after != ""):
				t.Errorf("%s, %s: X-Should-Retry %q, Retry-After %q; want false and none", name, c.what, retry, after)
			case !c.stop && (retry != "" || after != want.Header().Get("Retry-After") || after == ""):
				t.Errorf("%s, %s: X-Should-Retry %q, Retry-After %q; want none and %q", name, c.what, retry, after, want.Header().Get("Retry-After"))
			}
		}
	}
}

type swapSource struct{ g atomic.Pointer[Generation] }

func (s *swapSource) Acquire() (*Generation, func()) { return s.g.Load(), func() {} }

func TestClientKeyRefusalOnOpenWebSocket(t *testing.T) {
	src := &swapSource{}
	src.g.Store(&Generation{Config: &Config{ClientKeys: []string{"k"}}})
	srv := httptest.NewServer(NewHandler(src, nil))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer k"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	src.g.Store(&Generation{Config: &Config{ClientKeys: []string{"other"}}})
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	_, data, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	if m.Status != http.StatusUnauthorized || m.Headers["X-Should-Retry"] != "false" {
		t.Errorf("message = %s, want status 401 with X-Should-Retry false in headers", data)
	}
}

func TestAnAccountWaitingForItsHomeAnswers503WithRetryAfterInEachFormat(t *testing.T) {
	formats := map[string]clientFormat{"chat": chatFormat, "responses": responsesFormat, "messages": messagesFormat, "gemini": geminiFormat}
	for name, f := range formats {
		w := httptest.NewRecorder()
		e := route.WaitingForHomeError("the account is waiting for your home to send a new sign-in")
		if status := f.writeError(w, e); status != http.StatusServiceUnavailable {
			t.Fatalf("%s: status = %d, want 503", name, status)
		}
		if got := w.Header().Get("Retry-After"); got != "10" {
			t.Errorf("%s: Retry-After = %q, want 10", name, got)
		}
		if got := w.Header().Get("X-Should-Retry"); got != "" {
			t.Errorf("%s: X-Should-Retry = %q, want none", name, got)
		}
		var body struct {
			Type  string `json:"type"`
			Error struct {
				Type, Status, Message string
				Code                  any
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !strings.Contains(body.Error.Message, "waiting for your home") {
			t.Fatalf("%s: body %s, want an error that says the account waits for the home", name, w.Body)
		}
		switch name {
		case "messages":
			if body.Type != "error" || body.Error.Type != "overloaded_error" && body.Error.Type != "api_error" {
				t.Errorf("%s: body %s, want Anthropic's error shape", name, w.Body)
			}
		case "gemini":
			if body.Error.Status != "UNAVAILABLE" {
				t.Errorf("%s: body %s, want Google's UNAVAILABLE status", name, w.Body)
			}
		default:
			if body.Error.Code != "waiting_for_home" || body.Error.Type != "server_error" {
				t.Errorf("%s: body %s, want code waiting_for_home and type server_error", name, w.Body)
			}
		}
	}
}

func TestATimedOutPaidRequestTellsTheClientNotToRetry(t *testing.T) {
	for _, kind := range []string{protocol.CredentialAPIKey, protocol.CredentialOAuth} {
		silent := func(context.Context) route.Stream {
			return &sliceStream{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionTimeout,
				Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: true, Message: "nothing came"}}}}
		}
		c := newRoutedKeepOpenCore(t, 0, route.Config{}, map[string]func(context.Context) route.Stream{"a": silent}, "a")
		if err := c.g.Router.SetAccounts([]route.Account{{ID: "a", Extension: "test-ext", Kind: kind}}, func(a, b *route.Account) bool { return false }); err != nil {
			t.Fatal(err)
		}
		resp, body, _ := c.whole(t)
		paid := kind == protocol.CredentialAPIKey
		if resp.StatusCode != http.StatusGatewayTimeout || (resp.Header.Get("X-Should-Retry") == "false") != paid ||
			strings.Contains(body, `"code":"paid_timeout"`) != paid || !strings.Contains(body, "nothing came") {
			t.Errorf("%s: status %d, headers %v, body %s", kind, resp.StatusCode, resp.Header, body)
		}
	}
}
