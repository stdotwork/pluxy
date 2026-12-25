package server

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	streamedChatBody      = `{"model":"m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	streamedMessagesBody  = `{"model":"m1","max_tokens":8,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	streamedResponsesBody = `{"model":"m1","stream":true,"input":[{"role":"user","content":"hi"}]}`
	codexUserAgent        = "codex_cli_rs/0.180.0 (Linux; x86_64)"
)

func openStreamsAfter(t *testing.T, d time.Duration) {
	t.Helper()
	first, every := streamOpensAfter, keepAliveAfter
	streamOpensAfter, keepAliveAfter = d, 20*time.Millisecond
	t.Cleanup(func() { streamOpensAfter, keepAliveAfter = first, every })
}

func (c *requestsCore) streamed(t *testing.T, path, body, userAgent string, whenOpen func()) (*http.Response, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	var got strings.Builder
	if whenOpen != nil {
		for range 6 {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("the open stream ended after %q: %v", got.String(), err)
			}
			got.WriteString(line)
		}
		whenOpen()
	}
	rest, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	c.waitEmpty(t)
	return resp, got.String() + string(rest)
}

func TestASilentStreamOpensWithKeepAlivesTheClientCounts(t *testing.T) {
	openStreamsAfter(t, 20*time.Millisecond)
	for _, tc := range []struct{ name, path, body, userAgent, filler, text string }{
		{"chat", "/v1/chat/completions", streamedChatBody, "x", keepAliveComment, "data: [DONE]"},
		{"messages", "/v1/messages", streamedMessagesBody, "claude-cli/2.1.358", keepAliveComment, "event: message_stop"},
		{"responses", "/v1/responses", streamedResponsesBody, "x", keepAliveComment, "event: response.completed"},
		{"responses for Codex", "/v1/responses", streamedResponsesBody, codexUserAgent, keepAliveCodex, "event: response.completed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newRequestsCore(t)
			h := c.holding(nil, wholeReply)
			resp, body := c.streamed(t, tc.path, tc.body, tc.userAgent, func() { close(h.release) })
			if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get(TraceHeader) == "" {
				t.Errorf("status %d, headers %v", resp.StatusCode, resp.Header)
			}
			if !strings.HasPrefix(body, tc.filler) || !strings.Contains(strings.ReplaceAll(body, tc.filler, ""), tc.text) {
				t.Errorf("body %q, want it to start with %q and then hold the reply", body, tc.filler)
			}
			if e := c.lastEvent(t); e.Failed || e.Status != http.StatusOK {
				t.Errorf("usage event %+v", e)
			}
		})
	}
}

func TestAnErrorAfterAStreamOpenedIsSentInTheStream(t *testing.T) {
	openStreamsAfter(t, 20*time.Millisecond)
	for _, tc := range []struct{ name, path, body, userAgent, want string }{
		{"chat", "/v1/chat/completions", streamedChatBody, "x", `"error":{`},
		{"messages", "/v1/messages", streamedMessagesBody, "x", "event: error\n"},
		{"responses", "/v1/responses", streamedResponsesBody, "x", "event: error\n"},
		{"responses for Codex", "/v1/responses", streamedResponsesBody, codexUserAgent, "event: response.failed\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newRequestsCore(t)
			h := c.holding(nil, replyRefused)
			resp, body := c.streamed(t, tc.path, tc.body, tc.userAgent, func() { close(h.release) })
			if resp.StatusCode != http.StatusOK || !strings.Contains(body, tc.want) || !strings.Contains(body, "refused by the test") {
				t.Errorf("status %d, body %q; want the error in the stream as %q", resp.StatusCode, body, tc.want)
			}
			if e := c.lastEvent(t); !e.Failed || e.Status != http.StatusOK {
				t.Errorf("usage event %+v, want a failed request that was sent a 200", e)
			}
		})
	}
}

func TestAnOpenedStreamStillMovesToAnotherAccount(t *testing.T) {
	openStreamsAfter(t, 20*time.Millisecond)
	h := newHold()
	timedOut := []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeExtensionTimeout, Status: http.StatusGatewayTimeout, Scope: llm.ScopeEndpoint, Retryable: true, Message: "nothing came"}}}
	c := newFailoverCore(t, 0, map[string]func(context.Context) route.Stream{"a": heldBy(h, nil, timedOut), "b": answering}, "a", "b")
	resp, body := c.streamed(t, "/v1/chat/completions", streamedChatBody, "x", func() { close(h.release) })
	if resp.StatusCode != http.StatusOK || !strings.Contains(body, "data: [DONE]") || strings.Contains(body, "nothing came") {
		t.Errorf("status %d, body %q; want b's answer", resp.StatusCode, body)
	}
}

func TestAStreamThatFailsSoonKeepsItsStatus(t *testing.T) {
	openStreamsAfter(t, time.Minute)
	c := newRequestsCore(t)
	h := c.holding(nil, replyRefused)
	close(h.release)
	if resp, body := c.streamed(t, "/v1/messages", streamedMessagesBody, "x", nil); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status %d, body %q; want 400", resp.StatusCode, body)
	}
}

func TestAGeminiStreamIsNotOpenedEarly(t *testing.T) {
	openStreamsAfter(t, 20*time.Millisecond)
	c := newRequestsCore(t)
	h := c.holding(nil, slices.Clone(replyRefused))
	time.AfterFunc(150*time.Millisecond, func() { close(h.release) })
	resp, body := c.streamed(t, "/v1beta/models/m1:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, "x", nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("status %d, body %q; want the error's own status, as Gemini clients take no comments", resp.StatusCode, body)
	}
}
