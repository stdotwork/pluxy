package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

type allOutReply struct {
	status  int
	headers http.Header
	error   map[string]any
	raw     string
}

type quotaClient struct {
	name string
	ask  func(t *testing.T, base string) allOutReply
}

func askHTTP(path, body string) func(t *testing.T, base string) allOutReply {
	return func(t *testing.T, base string) allOutReply {
		t.Helper()
		resp := postPath(t, context.Background(), base, path, clientKey, body)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var b struct {
			Error map[string]any `json:"error"`
		}
		_ = json.Unmarshal(raw, &b)
		return allOutReply{status: resp.StatusCode, headers: resp.Header, error: b.Error, raw: string(raw)}
	}
}

func askResponsesWebSocket(t *testing.T, base string) allOutReply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"/v1/responses",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + clientKey}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := conn.Write(ctx, websocket.MessageText, []byte(`{"type":"response.create","model":"plain","input":[{"role":"user","content":"hi"}]}`)); err != nil {
		t.Fatal(err)
	}
	_, frame, err := conn.Read(ctx)
	if err != nil {
		return allOutReply{raw: "the socket closed without a message: " + err.Error()}
	}
	var m struct {
		Type    string            `json:"type"`
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Error   map[string]any    `json:"error"`
	}
	if err := json.Unmarshal(frame, &m); err != nil || m.Type != "error" {
		t.Fatalf("WebSocket message %s, want an error message", frame)
	}
	h := http.Header{}
	for k, v := range m.Headers {
		h.Set(k, v)
	}
	return allOutReply{status: m.Status, headers: h, error: m.Error, raw: string(frame)}
}

var quotaClients = []quotaClient{
	{"openai chat", askHTTP("/v1/chat/completions", `{"model":"plain","messages":[{"role":"user","content":"hi"}]}`)},
	{"openai chat streamed", askHTTP("/v1/chat/completions", `{"model":"plain","stream":true,"messages":[{"role":"user","content":"hi"}]}`)},
	{"claude messages", askHTTP("/v1/messages", `{"model":"plain","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)},
	{"gemini generate", askHTTP("/v1beta/models/plain:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`)},
	{"responses", askHTTP("/v1/responses", `{"model":"plain","input":"hi"}`)},
	{"responses websocket", askResponsesWebSocket},
}

func quotaOutCore(t *testing.T, routing map[string]any, resetIn time.Duration) (base string, resetAt time.Time) {
	t.Helper()
	exhausted := filepath.Join(t.TempDir(), "exhausted")
	resetAt = time.Now().Add(resetIn).Truncate(time.Second)
	writeResetAt(t, exhausted, resetAt)
	base = startTestextCore(t, routing,
		map[string]any{"id": "a", "settings": map[string]any{"exhausted_file": exhausted}},
		map[string]any{"id": "b", "settings": map[string]any{"exhausted_file": exhausted}},
	)
	return base, resetAt
}

func toldReset(t *testing.T, r allOutReply, resetAt time.Time) {
	t.Helper()
	if at, ok := r.error["resets_at"].(float64); !ok || int64(at) < resetAt.Unix()-1 || int64(at) > resetAt.Unix() {
		t.Errorf("resets_at = %v, want %d: %s", r.error["resets_at"], resetAt.Unix(), r.raw)
	}
	s, ok := r.error["reset_seconds"].(float64)
	if left := time.Until(resetAt).Seconds(); !ok || s < left-5 || s > left+5 {
		t.Errorf("reset_seconds = %v, want about %.0f: %s", r.error["reset_seconds"], left, r.raw)
	}
}

func TestEveryAccountOutTellsTheClientWhenQuotaReturns(t *testing.T) {
	t.Parallel()
	cooldown := regexp.MustCompile(`It resets in (3h|2h59m), at \d\d:\d\d \S+`)
	for _, c := range quotaClients {
		t.Run(c.name, func(t *testing.T) {
			base, resetAt := quotaOutCore(t, nil, 3*time.Hour)
			for i := range 2 {
				r := c.ask(t, base)
				if r.status != http.StatusTooManyRequests || r.headers.Get("X-Should-Retry") != "false" || r.headers.Get("Retry-After") != "" {
					t.Errorf("request %d: status %d, headers %v, want 429, X-Should-Retry false and no Retry-After", i+1, r.status, r.headers)
				}
				toldReset(t, r, resetAt)
				if c.name == "claude messages" {
					if msg, _ := r.error["message"].(string); r.error["type"] != "rate_limit_error" || !cooldown.MatchString(msg) {
						t.Errorf("request %d: error %v, want a rate_limit_error whose message says when the limit resets", i+1, r.error)
					}
					continue
				}
				code := any("model_cooldown")
				if c.name == "gemini generate" {
					code = float64(http.StatusTooManyRequests)
				}
				if r.error["type"] != "usage_limit_reached" || r.error["code"] != code {
					t.Errorf("request %d: error %v, want type usage_limit_reached and code %v", i+1, r.error, code)
				}
			}
		})
	}
}

func TestEveryAccountOutNearItsResetSaysWhenToRetry(t *testing.T) {
	t.Parallel()
	for _, c := range quotaClients {
		t.Run(c.name, func(t *testing.T) {
			base, resetAt := quotaOutCore(t, nil, 4*time.Minute)
			for i := range 2 {
				r := c.ask(t, base)
				wait, err := strconv.ParseInt(r.headers.Get("Retry-After"), 10, 64)
				if left := time.Until(resetAt).Seconds(); r.status != http.StatusTooManyRequests || err != nil ||
					float64(wait) < left-5 || float64(wait) > left+5 || r.headers.Get("X-Should-Retry") != "" {
					t.Errorf("request %d: status %d, headers %v, want 429 with Retry-After about %.0f", i+1, r.status, r.headers, left)
				}
				toldReset(t, r, resetAt)
				if r.error["type"] == "usage_limit_reached" {
					t.Errorf("request %d: error %v, want the retryable reply", i+1, r.error)
				}
			}
		})
	}
}

func TestRetryableQuotaModeLeavesTheResetOutAndLetsTheClientRetry(t *testing.T) {
	t.Parallel()
	for _, c := range quotaClients {
		t.Run(c.name, func(t *testing.T) {
			base, resetAt := quotaOutCore(t, map[string]any{"quota_response_mode": "retryable"}, 3*time.Hour)
			for i := range 2 {
				r := c.ask(t, base)
				_, at := r.error["resets_at"]
				_, secs := r.error["reset_seconds"]
				wait, err := strconv.ParseInt(r.headers.Get("Retry-After"), 10, 64)
				if left := time.Until(resetAt).Seconds(); r.status != http.StatusTooManyRequests || at || secs || r.error["type"] == "usage_limit_reached" ||
					err != nil || float64(wait) < left-5 || float64(wait) > left+5 || r.headers.Get("X-Should-Retry") != "true" ||
					r.headers.Get("X-Codex-Primary-Reset-At") != "" {
					t.Errorf("request %d: status %d, headers %v, body %s, want the plain 429 without the reset, X-Should-Retry true and Retry-After about %.0f", i+1, r.status, r.headers, r.raw, left)
				}
			}
		})
	}
}
