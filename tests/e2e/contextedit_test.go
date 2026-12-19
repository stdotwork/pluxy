package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestTranslatedContextEditingClearsOldToolResults(t *testing.T) {
	t.Parallel()
	const (
		old  = "OLD-TOOL-RESULT-one-with-enough-text-to-clear"
		kept = "KEPT-TOOL-RESULT-the-newest"
	)
	over := contextEditBody(1, false, old, "OLD-TOOL-RESULT-two", "OLD-TOOL-RESULT-three", kept)
	under := contextEditBody(0, true, old, kept)

	baseURL, takeBody := contextEditUpstream(t, "/v1/chat/completions", func(w http.ResponseWriter, r *http.Request, body []byte) {
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") || strings.Contains(string(body), `"stream":true`) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-test\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"ok\"},\"finish_reason\":null}]}\n\n")
			io.WriteString(w, "data: {\"id\":\"chatcmpl-1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"gpt-test\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
			io.WriteString(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"gpt-test","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":1,"total_tokens":21}}`)
	})

	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "translated-1",
				"models":     []string{"gpt-test"},
				"settings":   map[string]any{"base_url": baseURL},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})

	t.Run("over the trigger", func(t *testing.T) {
		status, client := postMessages(t, base, over, false)
		upstream := takeBody()
		if status != http.StatusOK {
			t.Fatalf("status %d %s", status, client)
		}
		if strings.Contains(upstream, old) || strings.Contains(upstream, "OLD-TOOL-RESULT-two") || strings.Contains(upstream, "OLD-TOOL-RESULT-three") || !strings.Contains(upstream, kept) || strings.Count(upstream, "[tool result removed]") != 3 {
			t.Fatalf("upstream = %s, want the three older results replaced and the newest kept", upstream)
		}
		uses, tokens := appliedEdits(t, client)
		if uses != 3 || tokens <= 0 {
			t.Fatalf("client applied edits cleared_tool_uses=%d cleared_input_tokens=%d\n%s", uses, tokens, client)
		}
	})
	t.Run("under the trigger", func(t *testing.T) {
		status, client := postMessages(t, base, under, false)
		upstream := takeBody()
		if status != http.StatusOK {
			t.Fatalf("status %d %s", status, client)
		}
		if !strings.Contains(upstream, old) || !strings.Contains(upstream, kept) || strings.Contains(upstream, "[tool result removed]") {
			t.Fatalf("upstream = %s, want both results untouched", upstream)
		}
		if strings.Contains(client, "applied_edits") || strings.Contains(client, "context_management") {
			t.Fatalf("an edit that did not fire was reported: %s", client)
		}
	})
	t.Run("stream", func(t *testing.T) {
		status, client := postMessages(t, base, over, true)
		upstream := takeBody()
		if status != http.StatusOK {
			t.Fatalf("status %d %s", status, client)
		}
		if strings.Contains(upstream, old) || !strings.Contains(upstream, kept) {
			t.Fatalf("upstream = %s, want the older result cleared on a streamed call", upstream)
		}
		if !strings.Contains(client, "message_delta") || !strings.Contains(client, `"type":"clear_tool_uses_20250919"`) {
			t.Fatalf("stream = %s, want applied edits on message_delta", client)
		}
		uses, tokens := appliedEdits(t, client)
		if uses != 3 || tokens <= 0 {
			t.Fatalf("stream applied edits cleared_tool_uses=%d cleared_input_tokens=%d", uses, tokens)
		}
	})
}

func TestMessagesWireReportsTheEditsThatRan(t *testing.T) {
	t.Parallel()
	const old = "OLD-TOOL-RESULT-messages-wire-should-be-cleared"
	const kept = "KEPT-TOOL-RESULT-messages-wire"
	baseURL, takeBody := contextEditUpstream(t, "/v1/messages", func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"gpt-test","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":3,"output_tokens":1}}`)
	})
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":     "translated-messages",
				"models": []string{"gpt-test"},
				"settings": map[string]any{
					"base_url": baseURL,
					"wire_api": "messages",
				},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	status, client := postMessages(t, base, contextEditBody(1, false, old, kept), false)
	if status != http.StatusOK {
		t.Fatalf("status %d %s", status, client)
	}
	got := takeBody()
	if strings.Contains(got, old) || !strings.Contains(got, kept) || !strings.Contains(got, "[tool result removed]") {
		t.Fatalf("upstream = %s, want the older result cleared", got)
	}
	uses, tokens := appliedEdits(t, client)
	if uses != 1 || tokens <= 0 {
		t.Fatalf("client applied edits cleared_tool_uses=%d cleared_input_tokens=%d\n%s", uses, tokens, client)
	}
}

func contextEditBody(trigger int, defaults bool, results ...string) string {
	var msgs []string
	msgs = append(msgs, `{"role":"user","content":"go"}`)
	for i, result := range results {
		id := "toolu_" + string(rune('a'+i))
		msgs = append(msgs, `{"role":"assistant","content":[{"type":"tool_use","id":"`+id+`","name":"read","input":{"n":`+strconv.Itoa(i)+`}}]}`)
		msgs = append(msgs, `{"role":"user","content":[{"type":"tool_result","tool_use_id":"`+id+`","content":"`+result+`"}]}`)
	}
	edit := `{"type":"clear_tool_uses_20250919"}`
	if !defaults {
		edit = `{"type":"clear_tool_uses_20250919","trigger":{"type":"input_tokens","value":` + strconv.Itoa(trigger) + `},"keep":{"type":"tool_uses","value":1}}`
	}
	return `{"model":"gpt-test","max_tokens":16,"context_management":{"edits":[` + edit + `]},"messages":[` + strings.Join(msgs, ",") + `]}`
}

func postMessages(t *testing.T, base, body string, stream bool) (int, string) {
	t.Helper()
	if stream {
		body = strings.Replace(body, `"max_tokens":16`, `"max_tokens":16,"stream":true`, 1)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/v1/messages", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+clientKey)
	req.Header.Set("Anthropic-Version", "2023-06-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(raw)
}

func contextEditUpstream(t *testing.T, path string, reply func(http.ResponseWriter, *http.Request, []byte)) (string, func() string) {
	t.Helper()
	var mu sync.Mutex
	var seen string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"object":"list","data":[{"id":"gpt-test","object":"model"}]}`)
	})
	mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		seen = string(body)
		mu.Unlock()
		reply(w, r, body)
	})
	up := httptest.NewServer(mux)
	t.Cleanup(up.Close)
	return up.URL + "/v1", func() string {
		mu.Lock()
		defer mu.Unlock()
		got := seen
		seen = ""
		return got
	}
}

func appliedEdits(t *testing.T, client string) (int, int64) {
	t.Helper()
	var found struct {
		Uses   int
		Tokens int64
		OK     bool
	}
	try := func(raw string) {
		var wrap struct {
			ContextManagement *struct {
				Applied []struct {
					Type               string `json:"type"`
					ClearedToolUses    int    `json:"cleared_tool_uses"`
					ClearedInputTokens int64  `json:"cleared_input_tokens"`
				} `json:"applied_edits"`
			} `json:"context_management"`
		}
		if json.Unmarshal([]byte(raw), &wrap) != nil || wrap.ContextManagement == nil || len(wrap.ContextManagement.Applied) == 0 {
			return
		}
		ed := wrap.ContextManagement.Applied[0]
		if ed.Type != "clear_tool_uses_20250919" {
			return
		}
		found.Uses, found.Tokens, found.OK = ed.ClearedToolUses, ed.ClearedInputTokens, true
	}
	try(client)
	if !found.OK {
		for _, line := range strings.Split(client, "\n") {
			line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "data:"))
			try(line)
		}
	}
	if !found.OK {
		t.Fatalf("reply has no clear_tool_uses applied edit:\n%s", client)
	}
	return found.Uses, found.Tokens
}
