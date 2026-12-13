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

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
)

func TestResponsesWebSocketTurnMovesOnWhenItsSocketStaysSilent(t *testing.T) {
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
	if m["type"] != "response.completed" || took > 5*time.Second {
		t.Fatalf("turn ended with %v after %v; want it answered by sk-b within a few seconds", m, took.Round(time.Millisecond))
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
	if !slices.Equal(sent, []string{"sk-a", "sk-b"}) {
		t.Errorf("the turn went to %v; want it sent once on sk-a's silent socket, then to sk-b", sent)
	}
}

func sseChunk(w http.ResponseWriter, data string) {
	fmt.Fprintf(w, "data: %s\n\n", data)
	w.(http.Flusher).Flush()
}

const chatHead = `"id":"chatcmpl-e","object":"chat.completion.chunk","created":1700000000,"model":"gpt-test"`

func TestOpenAICompatibleStreamErrorBeforeContentMovesOn(t *testing.T) {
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
