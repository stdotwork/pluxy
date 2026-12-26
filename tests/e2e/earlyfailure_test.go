package e2e

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/extensions/xai/xaitest"
)

func TestResponsesWebSocketTurnOnAPaidKeyIsSentOnceWhenItsSocketStaysSilent(t *testing.T) {
	u := newWSUpstream(t)
	u.silent = map[string]bool{"sk-a": true}
	base := startWSCoreAccounts(t, u, true, func(i int, acct map[string]any) {
		acct["timeouts"] = map[string]any{"header_ms": 300}
		if i == 0 {
			acct["priority"] = 10
		}
	}, "sk-a", "sk-b")

	c := dialResponses(t, base)
	start := time.Now()
	m := wsTurn(t, c, wsCreate("one", ""))
	took := time.Since(start)
	headers, _ := m["headers"].(map[string]any)
	if m["type"] != "error" || m["status"] != 504.0 || headers["X-Should-Retry"] != "false" || took > 5*time.Second {
		t.Fatalf("turn ended with %v after %v; want a 504 error within a few seconds that tells the client not to retry", m, took.Round(time.Millisecond))
	}
	var sent []string
	for _, conn := range u.connections() {
		for range conn.messages {
			sent = append(sent, conn.key)
		}
	}
	u.mu.Lock()
	sent = append(sent, u.postKeys...)
	u.mu.Unlock()
	if !slices.Equal(sent, []string{"sk-a"}) {
		t.Errorf("the turn went to %v; want it sent once, on sk-a's silent socket", sent)
	}
}

func sseChunk(w http.ResponseWriter, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
	w.(http.Flusher).Flush()
}

const chatHead = `"id":"chatcmpl-e","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test"`

func TestOpenAICompatibleStreamErrorBeforeContentMovesOn(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		if keyOf(r) == "sk-a" {
			sseChunk(w, `{`+chatHead+`,"choices":[{"index":0,"delta":{"role":"assistant","content":""},"finish_reason":null}]}`)
			sseChunk(w, `{"error":{"code":429,"message":"Rate limit exceeded upstream"}}`)
			return
		}
		sseChunk(w, `{`+chatHead+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"from-b"},"finish_reason":"stop"}]}`)
		sseChunk(w, "[DONE]")
	}
	for _, stream := range []bool{true, false} {
		t.Run(fmt.Sprintf("client stream %v", stream), func(t *testing.T) {
			u.mu.Lock()
			u.auth = nil
			u.mu.Unlock()
			base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			resp := post(t, ctx, base, clientKey, fmt.Sprintf(`{"model":"gpt-test","stream":%v,"messages":[{"role":"user","content":"hi"}]}`, stream))
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "from-b") || !slices.Equal(usedKeys(u), []string{"sk-a", "sk-b"}) {
				t.Errorf("sk-a's stream refused with a 429 before any content: status %d, keys %v, body %.300s; want 200 from sk-b", resp.StatusCode, usedKeys(u), b)
			}
		})
	}
}

func TestStreamErrorAfterContentIsNotRetried(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		sseChunk(w, `{`+chatHead+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"partial"},"finish_reason":null}]}`)
		sseChunk(w, `{"error":{"code":503,"message":"overloaded"}}`)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if keys := usedKeys(u); !slices.Equal(keys, []string{"sk-a"}) || !strings.Contains(string(b), "partial") {
		t.Errorf("sk-a failed after its text reached the client: keys %v, body %.300s; want sk-a alone, with its partial text", keys, b)
	}
}

func TestClaudeOverloadInTheStreamMovesOn(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	keyA, keyB := srv.IssueKey(), srv.IssueKey()
	srv.Messages = func(w http.ResponseWriter, r *http.Request, _ claudetest.Request) {
		if r.Header.Get("X-Api-Key") != keyA {
			claudetest.StreamText(w, "from-", "b")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "event: message_start\ndata: "+`{"type":"message_start","message":{"id":"msg_a","type":"message","role":"assistant","model":"claude-test","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":11,"output_tokens":1}}}`+"\n\n")
		fmt.Fprint(w, "event: ping\ndata: {\"type\":\"ping\"}\n\n")
		fmt.Fprint(w, "event: error\ndata: "+`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`+"\n\n")
	}
	account := func(id, key string, priority int) map[string]any {
		return map[string]any{"id": id, "settings": srv.Settings(""), "priority": priority,
			"credential": map[string]any{"kind": "api_key", "api_key": key}, "models": []string{"claude-opus-4-6"}}
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{account("a", keyA, 10), account("b", keyB, 0)},
		},
	})
	code, body := postClaudeCode(t, base)
	var keys []string
	for _, r := range srv.Requests() {
		keys = append(keys, r.Header.Get("X-Api-Key"))
	}
	if code != http.StatusOK || !strings.Contains(body, "from-") || !slices.Equal(keys, []string{keyA, keyB}) {
		t.Errorf("account a's stream opened and then said overloaded_error: status %d, keys %v, body %.300s; want 200 from account b", code, keys, body)
	}
}

func TestXAIStreamErrorBeforeContentMovesOn(t *testing.T) {
	t.Parallel()
	srv := xaitest.New(t)
	keyA, keyB := srv.Key(), srv.Key()
	srv.Generate = func(w http.ResponseWriter, r *http.Request, _ xaitest.Request) {
		if r.Header.Get("Authorization") != "Bearer "+keyA {
			xaitest.StreamText(w, "from-", "b")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		sseChunk(w, `{"type":"response.created","sequence_number":0,"response":{"id":"resp_a","object":"response","status":"in_progress","model":"grok-4.6","output":[]}}`)
		sseChunk(w, `{"type":"error","sequence_number":1,"code":"rate_limit_exceeded","message":"Too many requests"}`)
	}
	account := func(id, key string, priority int) map[string]any {
		return map[string]any{"id": id, "models": []string{"grok-4.6"}, "priority": priority,
			"settings":   map[string]any{"base_url": srv.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": key}}
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"),
			"accounts": []any{account("a", keyA, 10), account("b", keyB, 0)},
		},
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"grok-4.6","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var keys []string
	for _, r := range srv.Requests() {
		if r.Path == "/v1/responses" {
			keys = append(keys, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		}
	}
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), "from-") || !slices.Equal(keys, []string{keyA, keyB}) {
		t.Errorf("account a's stream opened and then said rate_limit_exceeded: status %d, keys %v, body %.300s; want 200 from account b", resp.StatusCode, keys, b)
	}
}

func TestXAIStreamRefusalsKeepTheirMeaning(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, frame string
		status      int
		keys        int
	}{
		{"a content policy refusal fails the request alone", `{"type":"response.failed","sequence_number":1,"response":{"id":"resp_a","status":"failed","error":{"code":"content_policy_violation","message":"Content violates usage guidelines"}}}`, http.StatusForbidden, 1},
		{"a spending limit moves to the next account", `{"type":"error","sequence_number":1,"code":"personal-team-blocked:spending-limit","message":"Your team has reached its spending limit"}`, http.StatusOK, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := xaitest.New(t)
			keyA, keyB := srv.Key(), srv.Key()
			srv.Generate = func(w http.ResponseWriter, r *http.Request, _ xaitest.Request) {
				if r.Header.Get("Authorization") != "Bearer "+keyA {
					xaitest.StreamText(w, "from-", "b")
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				sseChunk(w, `{"type":"response.created","sequence_number":0,"response":{"id":"resp_a","object":"response","status":"in_progress","model":"grok-4.6","output":[]}}`)
				sseChunk(w, c.frame)
			}
			account := func(id, key string, priority int) map[string]any {
				return map[string]any{"id": id, "models": []string{"grok-4.6"}, "priority": priority,
					"settings":   map[string]any{"base_url": srv.URL + "/v1"},
					"credential": map[string]any{"kind": "api_key", "api_key": key}}
			}
			base := runCore(t, map[string]any{
				"listen":         "127.0.0.1:0",
				"client_keys":    []string{clientKey},
				"management_key": managementKeyHash,
				"extension": map[string]any{
					"manifest": filepath.Join(binDir, "xai", "pluxy-extension.json"),
					"accounts": []any{account("a", keyA, 10), account("b", keyB, 0)},
				},
			})
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			resp := post(t, ctx, base, clientKey, `{"model":"grok-4.6","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
			b, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			var tried int
			for _, r := range srv.Requests() {
				if r.Path == "/v1/responses" {
					tried++
				}
			}
			if resp.StatusCode != c.status || tried != c.keys {
				t.Errorf("status %d after %d upstream requests, body %.300s; want %d after %d", resp.StatusCode, tried, b, c.status, c.keys)
			}
		})
	}
}

func TestStreamModerationRefusalBansNoAccount(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(string(body), "flagged prompt") {
			sseChunk(w, `{"id":"gen-1","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test","error":{"code":403,"message":"Your chosen model requires moderation and your input was flagged","metadata":{"reasons":["violence"],"flagged_input":"flagged prompt"}},"choices":[{"index":0,"delta":{"content":""},"finish_reason":"error"}]}`)
			return
		}
		sseChunk(w, `{`+chatHead+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"answered"},"finish_reason":"stop"}]}`)
		sseChunk(w, "[DONE]")
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a", "sk-b")
	ask := func(text string) (int, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"`+text+`"}]}`)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		return resp.StatusCode, string(b)
	}
	for i := range 4 {
		if code, body := ask("flagged prompt"); code == http.StatusOK && strings.Contains(body, "answered") {
			t.Fatalf("flagged prompt %d was answered: %.300s", i+1, body)
		}
	}
	if keys := usedKeys(u); !slices.Equal(keys, []string{"sk-a", "sk-a", "sk-a", "sk-a"}) {
		t.Errorf("four flagged prompts went to %v; want each to fail on sk-a alone, not move to sk-b", keys)
	}
	if code, body := ask("a normal prompt"); code != http.StatusOK || !strings.Contains(body, "answered") {
		t.Errorf("a normal prompt after four flagged ones: status %d, body %.300s; want it answered, since no account was at fault", code, body)
	}
}

func TestStreamRateLimitKeepsTheReplysHeaders(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Retry-After", "42")
		sseChunk(w, `{"error":{"code":429,"message":"Rate limit exceeded upstream"}}`)
	}
	base := startCoreAccounts(t, u, map[string]any{"strategy": "fill-first"}, "sk-a")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	resp := post(t, ctx, base, clientKey, `{"model":"gpt-test","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") != "42" {
		t.Errorf("status %d, Retry-After %q, body %.300s; want 429 with the upstream's Retry-After 42", resp.StatusCode, resp.Header.Get("Retry-After"), b)
	}
}
