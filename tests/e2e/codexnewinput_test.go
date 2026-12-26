package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

type codexSocketTurn struct {
	bytes        int
	continued    bool
	conversation []map[string]any
}

type codexSocketUpstream struct {
	*httptest.Server
	mu    sync.Mutex
	posts int
	turns []codexSocketTurn
}

func newCodexSocketUpstream(t *testing.T) *codexSocketUpstream {
	t.Helper()
	u := &codexSocketUpstream{}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, _ := io.ReadAll(r.Body)
			var req struct {
				Input []map[string]any `json:"input"`
			}
			_ = json.Unmarshal(body, &req)
			frames, _ := u.answer(codexSocketTurn{bytes: len(body), conversation: req.Input}, true)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, f := range frames {
				fmt.Fprintf(w, "data: %s\n\n", f)
			}
			return
		}
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(1 << 24)
		previous, held := "", []map[string]any{}
		for {
			_, message, err := c.Read(context.Background())
			if err != nil {
				return
			}
			var req struct {
				Previous string           `json:"previous_response_id"`
				Input    []map[string]any `json:"input"`
			}
			_ = json.Unmarshal(message, &req)
			if req.Previous != "" && req.Previous != previous {
				_ = c.Write(context.Background(), websocket.MessageText, []byte(`{"type":"error","status":400,"error":{"code":"previous_response_not_found","message":"gone"}}`))
				continue
			}
			if req.Previous == "" {
				held = nil
			}
			held = append(held, req.Input...)
			var frames [][]byte
			var output []map[string]any
			frames, output = u.answer(codexSocketTurn{bytes: len(message), continued: req.Previous != "", conversation: append([]map[string]any{}, held...)}, false)
			held = append(held, output...)
			previous = fmt.Sprintf("resp_%d", len(u.sent()))
			for _, f := range frames {
				if c.Write(context.Background(), websocket.MessageText, f) != nil {
					return
				}
			}
		}
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *codexSocketUpstream) sent() []codexSocketTurn {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]codexSocketTurn(nil), u.turns...)
}

func (u *codexSocketUpstream) answer(turn codexSocketTurn, posted bool) ([][]byte, []map[string]any) {
	u.mu.Lock()
	u.turns = append(u.turns, turn)
	n := len(u.turns)
	if posted {
		u.posts++
	}
	u.mu.Unlock()
	sealed := base64.URLEncoding.EncodeToString(append([]byte{0x80, 0, 0, 0}, fmt.Sprintf("%0*d", 57+64-4, n)...))
	output := []map[string]any{
		{"type": "reasoning", "id": fmt.Sprintf("rs_%d", n), "encrypted_content": sealed, "summary": []any{map[string]any{"type": "summary_text", "text": "thinking"}}},
		{"type": "message", "id": fmt.Sprintf("msg_%d", n), "role": "assistant", "status": "completed", "phase": "commentary",
			"content": []any{map[string]any{"type": "output_text", "text": fmt.Sprintf("Looking <%d> & more.", n), "annotations": []any{}}}},
		{"type": "function_call", "id": fmt.Sprintf("fc_%d", n), "status": "completed", "call_id": fmt.Sprintf("call_%d", n), "name": "Bash",
			"arguments": fmt.Sprintf(`{"timeout": 1000, "command": "ls %d && true"}`, n)},
	}
	resp := func(status string) map[string]any {
		return map[string]any{"id": fmt.Sprintf("resp_%d", n), "object": "response", "status": status, "model": "gpt-test", "output": []any{}}
	}
	var frames [][]byte
	add := func(v map[string]any) {
		b, _ := json.Marshal(v)
		frames = append(frames, b)
	}
	add(map[string]any{"type": "response.created", "response": resp("in_progress")})
	for i, item := range output {
		started := map[string]any{"type": item["type"], "id": item["id"], "status": "in_progress"}
		switch item["type"] {
		case "reasoning":
			started["summary"] = []any{}
		case "message":
			started["role"], started["content"] = "assistant", []any{}
		case "function_call":
			started["call_id"], started["name"], started["arguments"] = item["call_id"], item["name"], ""
		}
		add(map[string]any{"type": "response.output_item.added", "output_index": i, "item": started})
		switch item["type"] {
		case "reasoning":
			add(map[string]any{"type": "response.reasoning_summary_text.delta", "output_index": i, "summary_index": 0, "item_id": item["id"], "delta": "thinking"})
		case "message":
			add(map[string]any{"type": "response.output_text.delta", "output_index": i, "content_index": 0, "item_id": item["id"], "delta": fmt.Sprintf("Looking <%d> & more.", n)})
		case "function_call":
			add(map[string]any{"type": "response.function_call_arguments.delta", "output_index": i, "item_id": item["id"], "delta": item["arguments"]})
		}
		add(map[string]any{"type": "response.output_item.done", "output_index": i, "item": item})
	}
	done := resp("completed")
	done["usage"] = map[string]any{"input_tokens": 1000 * n, "output_tokens": 50, "total_tokens": 1000*n + 50, "input_tokens_details": map[string]any{"cached_tokens": 900 * n}}
	add(map[string]any{"type": "response.completed", "response": done})
	return frames, output
}

func codexNewInputCore(t *testing.T, u *codexSocketUpstream, on bool) string {
	t.Helper()
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"logs":           map[string]any{"request_log": true},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "acct-a", "models": []string{"gpt-test"},
				"settings":   map[string]any{"base_url": u.URL + "/v1", "websockets": true, "send_only_new_input": on},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-a"},
			}},
		},
	})
}

func codexClaudeTurns(t *testing.T, base string, turns int) (replies, traces []string) {
	t.Helper()
	messages := []any{map[string]any{"role": "user", "content": strings.Repeat("Please read this file. ", 2000)}}
	for n := range turns {
		body, _ := json.Marshal(map[string]any{"model": "gpt-test", "max_tokens": 1000, "messages": messages, "system": "You are a coding agent.",
			"metadata": map[string]any{"user_id": "user_a_account__session_11111111-2222-3333-4444-555555555555"},
			"tools":    []any{map[string]any{"name": "Bash", "input_schema": map[string]any{"type": "object"}}}})
		resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, string(body))
		reply, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		var m struct {
			Content []map[string]any `json:"content"`
			Usage   json.RawMessage  `json:"usage"`
		}
		if err := json.Unmarshal(reply, &m); err != nil || resp.StatusCode != http.StatusOK || len(m.Content) != 3 {
			t.Fatalf("turn %d: %d %s", n+1, resp.StatusCode, reply)
		}
		content, _ := json.Marshal(m.Content)
		replies = append(replies, string(content)+string(m.Usage))
		traces = append(traces, resp.Header.Get("X-CPA-TRACE-ID"))
		messages = append(messages, map[string]any{"role": "assistant", "content": m.Content},
			map[string]any{"role": "user", "content": []any{map[string]any{"type": "tool_result", "tool_use_id": m.Content[2]["id"], "content": fmt.Sprintf("result %d", n+1)}}})
	}
	return replies, traces
}

func TestCodexSendsOnlyNewInputForAMessagesClient(t *testing.T) {
	t.Parallel()
	const turns = 4
	on, off := newCodexSocketUpstream(t), newCodexSocketUpstream(t)
	base := codexNewInputCore(t, on, true)
	replies, traces := codexClaudeTurns(t, base, turns)
	overHTTP, _ := codexClaudeTurns(t, codexNewInputCore(t, off, false), turns)
	for i := range turns {
		if replies[i] != overHTTP[i] {
			t.Errorf("turn %d: the client got %s, over HTTP %s", i+1, replies[i], overHTTP[i])
		}
	}
	sent, whole := on.sent(), off.sent()
	if on.posts != 0 || off.posts != turns || len(sent) != turns {
		t.Fatalf("%d turns with %d posts; with the setting off %d posts", len(sent), on.posts, off.posts)
	}
	for i, s := range sent {
		if s.continued != (i > 0) || i > 0 && s.bytes*20 > whole[i].bytes {
			t.Errorf("turn %d: continued %v with %d bytes, HTTP %d", i+1, s.continued, s.bytes, whole[i].bytes)
		}
		if len(s.conversation) != len(whole[i].conversation) {
			t.Fatalf("turn %d: the upstream holds %d items, HTTP carries %d", i+1, len(s.conversation), len(whole[i].conversation))
		}
		for j, item := range s.conversation {
			want := whole[i].conversation[j]
			for _, field := range []string{"type", "role", "call_id", "name", "output", "encrypted_content"} {
				if fmt.Sprint(item[field]) != fmt.Sprint(want[field]) {
					t.Errorf("turn %d, item %d: %s is %v, HTTP carries %v", i+1, j, field, item[field], want[field])
				}
			}
		}
	}

	code, body := mcall(t, base, managementKey, http.MethodGet, "/request-log-by-id/"+traces[1], nil)
	log := string(body)
	if code != http.StatusOK || !strings.Contains(log, "URL: ws://") || !strings.Contains(log, `"previous_response_id":"resp_1"`) || !strings.Contains(log, "response.completed") {
		t.Errorf("the request log does not show the continued turn: %d\n%.3000s", code, log)
	}
	var usage struct {
		Events []struct {
			TTFT *int64 `json:"ttft_ms"`
		} `json:"events"`
	}
	if code := manage(t, base, http.MethodGet, "/usage/events", nil, &usage); code != http.StatusOK || len(usage.Events) != turns {
		t.Fatalf("GET /usage/events: %d with %d events", code, len(usage.Events))
	}
	for _, ev := range usage.Events {
		if ev.TTFT == nil {
			t.Error("a usage record has no time to first token")
		}
	}
}
