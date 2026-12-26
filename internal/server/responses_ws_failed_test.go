package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func failedTurnFrames(t *testing.T, evs []llm.Event) ([]map[string]any, websocket.StatusCode) {
	t.Helper()
	return failedTurnFramesIn(t, route.Config{}, evs)
}

func failedTurnFramesIn(t *testing.T, cfg route.Config, evs []llm.Event) ([]map[string]any, websocket.StatusCode) {
	t.Helper()
	return failedTurnFramesFor(t, "", cfg, evs)
}

func failedTurnFramesFor(t *testing.T, userAgent string, cfg route.Config, evs []llm.Event) ([]map[string]any, websocket.StatusCode) {
	t.Helper()
	attempt := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		return &events{evs: evs}
	}
	router, err := route.New(cfg, []route.Account{{ID: "a1"}}, attempt, nil)
	if err != nil {
		t.Fatal(err)
	}
	g := &Generation{Config: &Config{ClientKeys: []string{"k"}, Routing: cfg}, Router: router, Attempt: attempt}
	srv := httptest.NewServer(NewHandler(fixedSource{g}, nil))
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/v1/responses", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer k"}, "User-Agent": {userAgent}}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create","model":"m","input":[{"role":"user","content":"hi"}]}`)); err != nil {
		t.Fatal(err)
	}
	var frames []map[string]any
	for {
		_, data, err := c.Read(ctx)
		if err != nil {
			return frames, websocket.CloseStatus(err)
		}
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatalf("frame %q: %v", data, err)
		}
		frames = append(frames, m)
	}
}

func frameTypes(frames []map[string]any) []string {
	var types []string
	for _, f := range frames {
		types = append(types, f["type"].(string))
	}
	return types
}

func TestWebSocketTurnThatFailsMidReplyTellsTheClientWhy(t *testing.T) {
	frames, closed := failedTurnFrames(t, []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
		{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		{Type: llm.EventTextDelta, Index: 0, Delta: "hi"},
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionCrashed, Message: "the extension ended"}},
	})
	last := frames[len(frames)-1]
	if last["type"] != "response.failed" {
		t.Fatalf("frames %v, want the last to be response.failed", frameTypes(frames))
	}
	created := frames[0]["response"].(map[string]any)["id"]
	resp := last["response"].(map[string]any)
	e := resp["error"].(map[string]any)
	if resp["id"] != created || resp["status"] != "failed" || resp["object"] != "response" {
		t.Errorf("response = %v, want the id %v of response.created and status failed", resp, created)
	}
	if e["code"] != "server_error" || !strings.Contains(e["message"].(string), "the extension ended") ||
		!strings.Contains(e["message"].(string), llm.CodeExtensionCrashed) {
		t.Errorf("error = %v, want code server_error and a message with the reason and pluxy's code", e)
	}
	if closed != websocket.StatusInternalError {
		t.Errorf("close status = %d, want 1011", closed)
	}
}

func TestWebSocketTurnThatFailsBeforeItsFirstEventGetsResponseFailed(t *testing.T) {
	frames, closed := failedTurnFrames(t, []llm.Event{
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Status: 502, Message: "bad gateway"}},
	})
	if len(frames) != 1 || frames[0]["type"] != "response.failed" {
		t.Fatalf("frames %v, want only response.failed", frameTypes(frames))
	}
	resp := frames[0]["response"].(map[string]any)
	e := resp["error"].(map[string]any)
	if id, _ := resp["id"].(string); !strings.HasPrefix(id, "resp_") || e["code"] != "server_error" {
		t.Errorf("response = %v, want a response id and code server_error", resp)
	}
	if closed != websocket.StatusInternalError {
		t.Errorf("close status = %d, want 1011", closed)
	}
}

func TestWebSocketTurnThatIsRateLimitedFailsWithACodeTheClientRetries(t *testing.T) {
	frames, _ := failedTurnFrames(t, []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Status: 429, Message: "slow down"}},
	})
	last := frames[len(frames)-1]
	if last["type"] != "response.failed" || last["response"].(map[string]any)["error"].(map[string]any)["code"] != "rate_limit_exceeded" {
		t.Errorf("frames %v, last %v, want response.failed with code rate_limit_exceeded", frameTypes(frames), last)
	}
}

func TestWebSocketTurnAfterAServerErrorGetsResponseFailedInRetryableMode(t *testing.T) {
	frames, closed := failedTurnFramesIn(t, route.Config{QuotaResponseMode: route.QuotaRetryable}, []llm.Event{
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Status: 500, Scope: llm.ScopeEndpoint, Message: "upstream returned 500"}},
	})
	if len(frames) != 1 || frames[0]["type"] != "response.failed" || closed != websocket.StatusInternalError {
		t.Errorf("frames %v, close status %d, want only response.failed and 1011, as when the mode is not retryable", frameTypes(frames), closed)
	}
}

func TestWebSocketTurnAfterAShortRateLimitGetsResponseFailedInRetryableMode(t *testing.T) {
	frames, _ := failedTurnFramesIn(t, route.Config{QuotaResponseMode: route.QuotaRetryable}, []llm.Event{
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeRateLimit, Status: 429, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: (60 * time.Second).Milliseconds(), Message: "slow down"}},
	})
	if len(frames) != 1 || frames[0]["type"] != "response.failed" {
		t.Errorf("frames %v, want only response.failed", frameTypes(frames))
	}
}

func TestWebSocketTurnDuringALongOutageStopsTheClientUnlessTheModeIsRetryable(t *testing.T) {
	for mode, want := range map[string]string{route.QuotaUsageLimit: "error", route.QuotaRetryable: "response.failed"} {
		frames, _ := failedTurnFramesIn(t, route.Config{QuotaResponseMode: mode}, []llm.Event{
			{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Status: 503, Retryable: true, Scope: llm.ScopeEndpoint, RetryAfterMS: time.Hour.Milliseconds(), Message: "maintenance"}},
		})
		if len(frames) != 1 || frames[0]["type"] != want {
			t.Errorf("mode %s: frames %v, want only %s", mode, frames, want)
		}
	}
}

func TestWebSocketTurnRefusedForItsContentTellsTheClientNotToRetry(t *testing.T) {
	const words = "This request has been flagged for possible cybersecurity risk."
	frames, _ := failedTurnFrames(t, []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "m"}},
		{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusForbidden, Scope: llm.ScopeRequest, ProviderCode: "cyber_policy", Message: words}},
	})
	last := frames[len(frames)-1]
	e, _ := last["response"].(map[string]any)["error"].(map[string]any)
	if last["type"] != "response.failed" || e["code"] != "cyber_policy" || e["message"] != words {
		t.Errorf("last frame %v, want response.failed with the provider's own code and words", last)
	}
}

func TestAFailureThatMayBePaidForTwiceStopsEveryResponsesClient(t *testing.T) {
	lost := &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, Scope: llm.ScopeEndpoint, ProviderCode: llm.ProviderConnectionLost, Message: "lost"}
	silent := &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: true, Message: "nothing came"}
	for _, failure := range []*llm.Error{lost, silent} {
		evs := []llm.Event{{Type: llm.EventError, Error: failure}}
		for agent, want := range map[string]int{"": failure.Status, codexUserAgent: http.StatusBadRequest} {
			frames, _ := failedTurnFramesFor(t, agent, route.Config{}, evs)
			if len(frames) != 1 || frames[0]["type"] != "error" || frames[0]["status"] != float64(want) {
				t.Errorf("%s, client %q, WebSocket: frames %v, want one error with status %d", failure.Message, agent, frames, want)
			}
			c := newRoutedKeepOpenCore(t, 0, route.Config{}, map[string]func(context.Context) route.Stream{"a": func(context.Context) route.Stream { return &events{evs: evs} }}, "a")
			if err := c.g.Router.SetAccounts([]route.Account{{ID: "a", Extension: "test-ext"}}, func(_, _ *route.Account) bool { return false }); err != nil {
				t.Fatal(err)
			}
			resp, body := c.streamed(t, "/v1/responses", streamedResponsesBody, agent, nil)
			if resp.StatusCode != want || !strings.Contains(body, failure.Message) {
				t.Errorf("%s, client %q, HTTP: status %d, body %s; want %d", failure.Message, agent, resp.StatusCode, body, want)
			}
		}
	}
}

func TestAnOpenedStreamThatMayBePaidForTwiceStopsCodex(t *testing.T) {
	openStreamsAfter(t, 20*time.Millisecond)
	h := newHold()
	silent := []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUnavailable, Status: http.StatusServiceUnavailable, Scope: llm.ScopeEndpoint, ProviderCode: llm.ProviderConnectionLost, Message: "lost"}}}
	c := newFailoverCore(t, 0, map[string]func(context.Context) route.Stream{"a": heldBy(h, nil, silent)}, "a")
	_, body := c.streamed(t, "/v1/responses", streamedResponsesBody, codexUserAgent, func() { close(h.release) })
	if !strings.Contains(body, "event: response.failed\n") || !strings.Contains(body, `"code":"invalid_prompt"`) || !strings.Contains(body, "lost") {
		t.Errorf("body %q, want response.failed with the code Codex does not retry", body)
	}
}
