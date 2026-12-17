package e2e

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const openRouterDetails = `[{"type":"reasoning.text","text":"Let me look.","signature":"EqQBCkgsig","format":"anthropic-claude-v1","index":0},` +
	`{"type":"reasoning.encrypted","data":"c2VjcmV0","format":"anthropic-claude-v1","index":1}]`

const openRouterModel = "anthropic/claude-sonnet-4.5"

func openRouterToolTurn(w http.ResponseWriter, stream, late bool) {
	toolCall := `{"index":0,"id":"call_1","type":"function","function":{"name":"lookup","arguments":"{}"}}`
	if !stream {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"gen-1","object":"chat.completion","created":1700000000,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"Checking.","reasoning":"Let me look.","reasoning_details":%s,"tool_calls":[%s]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`,
			openRouterModel, openRouterDetails, toolCall)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	f := w.(http.Flusher)
	chunk := func(delta, finish string) {
		fmt.Fprintf(w, `data: {"id":"gen-1","object":"chat.completion.chunk","created":1700000000,"model":%q,"choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`+"\n\n", openRouterModel, delta, finish)
		f.Flush()
	}
	detail := func(text, d string) string {
		return `{"role":"assistant","reasoning":` + text + `,"reasoning_details":[` + d + `]}`
	}
	chunk(detail(`"Let me"`, `{"type":"reasoning.text","text":"Let me","format":"anthropic-claude-v1","index":0}`), "null")
	chunk(detail(`" look."`, `{"type":"reasoning.text","text":" look.","format":"anthropic-claude-v1","index":0}`), "null")
	signed := []string{
		detail(`null`, `{"type":"reasoning.text","text":"","signature":"EqQBCkgsig","format":"anthropic-claude-v1","index":0}`),
		detail(`null`, `{"type":"reasoning.encrypted","data":"c2VjcmV0","format":"anthropic-claude-v1","index":1}`),
	}
	if !late {
		for _, d := range signed {
			chunk(d, "null")
		}
	}
	chunk(`{"content":"Checking."}`, "null")
	if late {
		for _, d := range signed {
			chunk(d, "null")
		}
	}
	chunk(`{"tool_calls":[`+toolCall+`]}`, "null")
	chunk(`{}`, `"tool_calls"`)
	fmt.Fprint(w, "data: [DONE]\n\n")
	f.Flush()
}

func openRouterUpstream(t *testing.T, late bool) *upstream {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request, body []byte) {
		var req struct {
			Stream   bool                         `json:"stream"`
			Messages []map[string]json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		for _, m := range req.Messages {
			if string(m["role"]) != `"assistant"` || len(m["tool_calls"]) == 0 {
				continue
			}
			var got, want any
			_ = json.Unmarshal(m["reasoning_details"], &got)
			_ = json.Unmarshal([]byte(openRouterDetails), &want)
			if !reflect.DeepEqual(got, want) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":{"message":"messages.1.content.0: Invalid signature in thinking block","code":400}}`)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"id":"gen-2","object":"chat.completion","created":1700000000,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"It is 42."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24}}`, openRouterModel)
			return
		}
		openRouterToolTurn(w, req.Stream, late)
	}
	return u
}

func openRouterCore(t *testing.T, u *upstream) string {
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": []any{map[string]any{
			"id":         "openrouter",
			"models":     []string{openRouterModel},
			"proxy_url":  newHTTPProxy(t, false).URL("http"),
			"settings":   map[string]any{"base_url": "http://" + net.JoinHostPort("openrouter.ai", port(t, u.URL)) + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
		}}},
	})
}

func messagesBlocks(t *testing.T, reply string, stream bool) []map[string]any {
	t.Helper()
	if !stream {
		var whole struct {
			Content []map[string]any `json:"content"`
		}
		if err := json.Unmarshal([]byte(reply), &whole); err != nil {
			t.Fatalf("reply %s: %v", reply, err)
		}
		return whole.Content
	}
	var blocks []map[string]any
	inputs := map[int]string{}
	for _, ev := range parseSSEStream(t, []byte(reply)) {
		var data struct {
			Index        int            `json:"index"`
			ContentBlock map[string]any `json:"content_block"`
			Delta        map[string]any `json:"delta"`
		}
		_ = json.Unmarshal([]byte(ev.Data), &data)
		switch ev.Event {
		case "content_block_start":
			blocks = append(blocks, data.ContentBlock)
		case "content_block_delta":
			b := blocks[data.Index]
			switch data.Delta["type"] {
			case "text_delta":
				b["text"] = fmt.Sprint(b["text"]) + fmt.Sprint(data.Delta["text"])
			case "thinking_delta":
				b["thinking"] = fmt.Sprint(b["thinking"]) + fmt.Sprint(data.Delta["thinking"])
			case "signature_delta":
				b["signature"] = data.Delta["signature"]
			case "input_json_delta":
				inputs[data.Index] += fmt.Sprint(data.Delta["partial_json"])
			}
		}
	}
	for i, in := range inputs {
		var v any
		if err := json.Unmarshal([]byte(in), &v); err != nil {
			t.Fatalf("tool input %q: %v", in, err)
		}
		blocks[i]["input"] = v
	}
	return blocks
}

func TestOpenRouterReasoningDetailsSurviveAToolTurnFromAMessagesClient(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name         string
		stream, late bool
	}{{"whole", false, false}, {"streamed", true, false}, {"signature after the text", true, true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			base := openRouterCore(t, openRouterUpstream(t, c.late))
			first := fmt.Sprintf(`{"model":%q,"max_tokens":1024,"stream":%v,"thinking":{"type":"enabled","budget_tokens":1024},`+
				`"tools":[{"name":"lookup","description":"Looks it up","input_schema":{"type":"object"}}],"messages":[{"role":"user","content":"What is it?"}]}`, openRouterModel, c.stream)
			code, reply := clientPost(t, base, "/v1/messages", first, nil)
			if code != http.StatusOK {
				t.Fatalf("first turn: %d %s", code, reply)
			}
			blocks := messagesBlocks(t, reply, c.stream)
			var signed, toolUse bool
			for _, b := range blocks {
				switch b["type"] {
				case "thinking":
					if sig, _ := b["signature"].(string); strings.HasPrefix(sig, "openrouter#") {
						signed = true
					}
				case "tool_use":
					toolUse = true
				}
			}
			if !signed || !toolUse {
				t.Fatalf("blocks = %v, want a thinking block signed with the tagged details and a tool_use", blocks)
			}
			assistant, err := json.Marshal(blocks)
			if err != nil {
				t.Fatal(err)
			}
			second := fmt.Sprintf(`{"model":%q,"max_tokens":1024,"thinking":{"type":"enabled","budget_tokens":1024},`+
				`"tools":[{"name":"lookup","description":"Looks it up","input_schema":{"type":"object"}}],"messages":[`+
				`{"role":"user","content":"What is it?"},{"role":"assistant","content":%s},`+
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"42"}]}]}`, openRouterModel, assistant)
			code, reply = clientPost(t, base, "/v1/messages", second, nil)
			if code != http.StatusOK || !strings.Contains(reply, "It is 42.") {
				t.Fatalf("tool turn: %d %s", code, reply)
			}
		})
	}
}

func TestOpenRouterReasoningDetailsStayOutOfAResponsesReply(t *testing.T) {
	t.Parallel()
	base := openRouterCore(t, openRouterUpstream(t, false))
	code, reply := clientPost(t, base, "/v1/responses", fmt.Sprintf(`{"model":%q,"input":"What is it?","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`, openRouterModel), nil)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, reply)
	}
	if strings.Contains(reply, "openrouter#") || strings.Contains(reply, `"encrypted_content":"`) {
		t.Errorf("reply = %s, want no OpenRouter details in encrypted_content", reply)
	}
}

func TestOpenRouterThinkingWithoutItsDetailsIsNotReplayedAsBareReasoning(t *testing.T) {
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, _ *http.Request, body []byte) {
		var req struct {
			Messages []map[string]json.RawMessage `json:"messages"`
		}
		if err := json.Unmarshal(body, &req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		for _, m := range req.Messages {
			var details []json.RawMessage
			_ = json.Unmarshal(m["reasoning_details"], &details)
			if string(m["role"]) == `"assistant"` && len(details) == 0 && (len(m["reasoning_content"]) > 2 || len(m["reasoning"]) > 2) {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, `{"error":{"message":"messages.1.content.0: Invalid signature in thinking block","code":400}}`)
				return
			}
		}
		fmt.Fprintf(w, `{"id":"gen-3","object":"chat.completion","created":1700000000,"model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"It is 42."},"finish_reason":"stop"}],"usage":{"prompt_tokens":20,"completion_tokens":4,"total_tokens":24}}`, openRouterModel)
	}
	base := openRouterCore(t, u)
	turn := fmt.Sprintf(`{"model":%q,"max_tokens":1024,"thinking":{"type":"enabled","budget_tokens":1024},`+
		`"tools":[{"name":"lookup","description":"Looks it up","input_schema":{"type":"object"}}],"messages":[`+
		`{"role":"user","content":"What is it?"},`+
		`{"role":"assistant","content":[{"type":"thinking","thinking":"Let me look.","signature":"EqQBCkgIBBABGAIiQClaudeOwnSignature"},{"type":"tool_use","id":"call_1","name":"lookup","input":{}}]},`+
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":"42"}]}]}`, openRouterModel)
	code, reply := clientPost(t, base, "/v1/messages", turn, nil)
	if code != http.StatusOK || !strings.Contains(reply, "It is 42.") {
		t.Fatalf("tool turn: %d %s", code, reply)
	}
}
