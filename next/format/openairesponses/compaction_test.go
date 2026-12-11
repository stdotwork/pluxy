package openairesponses

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func nativeRequest(body string) llm.Request {
	return llm.Request{Model: "m", Stream: true, Native: &llm.Native{Format: llm.FormatOpenAIResponses, Body: json.RawMessage(body), Headers: map[string]string{"session-id": "s"}}}
}

func TestCompactionTurn(t *testing.T) {
	user := `{"type":"message","role":"user","content":"hi"}`
	trigger := `{"type":"compaction_trigger"}`
	t.Run("trigger last", func(t *testing.T) {
		req, ok := CompactionTurn(nativeRequest(`{"model":"m","stream":true,"input":[` + user + `,` + trigger + `],"store":false}`))
		if !ok || req.Native.Format != llm.FormatOpenAIResponsesCompact || req.Stream || req.Native.Headers["session-id"] != "s" {
			t.Fatalf("request %+v, ok %v; want a non-streamed compact call that keeps the headers", req.Native, ok)
		}
		if want := `{"model":"m","stream":true,"input":[` + user + `],"store":false}`; string(req.Native.Body) != want {
			t.Errorf("body %s, want %s", req.Native.Body, want)
		}
	})
	for name, body := range map[string]string{
		"trigger not last": `{"model":"m","input":[` + trigger + `,` + user + `]}`,
		"no trigger":       `{"model":"m","input":[` + user + `]}`,
		"empty input":      `{"model":"m","input":[]}`,
		"string input":     `{"model":"m","input":"hi"}`,
		"not an object":    `[1]`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := CompactionTurn(nativeRequest(body)); ok {
				t.Errorf("%s taken for a compaction turn", body)
			}
		})
	}
	t.Run("another format", func(t *testing.T) {
		req := nativeRequest(`{"model":"m","input":[` + trigger + `]}`)
		req.Native.Format = llm.FormatOpenAIChat
		if _, ok := CompactionTurn(req); ok {
			t.Error("a Chat request taken for a compaction turn")
		}
		if _, ok := CompactionTurn(llm.Request{Model: "m"}); ok {
			t.Error("a request with no native body taken for a compaction turn")
		}
	})
}

func compactReply(output string) []byte {
	return []byte(`{"id":"resp_c1","object":"response.compaction","created_at":1700000000,"model":"m","output":` + output +
		`,"usage":{"input_tokens":10,"output_tokens":4,"total_tokens":14}}`)
}

func TestCompactionTurnEvents(t *testing.T) {
	summary := `{"type":"message","role":"user","status":"completed","content":[{"type":"input_text","text":"prefix\nthe summary"}]}`
	own := func(t *testing.T, events []llm.Event) string {
		t.Helper()
		var item struct {
			Type    string `json:"type"`
			ID      string `json:"id"`
			Content string `json:"encrypted_content"`
		}
		var found int
		for _, ev := range events {
			if ev.Type != llm.EventNative {
				continue
			}
			var e struct {
				Item json.RawMessage `json:"item"`
			}
			if json.Unmarshal(ev.Raw, &e) == nil && json.Unmarshal(e.Item, &item) == nil && item.Type == "compaction" {
				found++
			} else if json.Unmarshal(ev.Raw, &item) == nil && item.Type == "compaction" {
				found++
			}
		}
		if found != 1 {
			t.Fatalf("%d compaction items in %+v, want 1", found, events)
		}
		return item.Content
	}

	t.Run("stream", func(t *testing.T) {
		events, err := CompactionTurnEvents(compactReply(`[`+summary+`]`), true)
		if err != nil {
			t.Fatal(err)
		}
		var types []string
		for _, ev := range events {
			types = append(types, ev.Type)
		}
		if strings.Join(types, " ") != "response.start native finish" {
			t.Errorf("events %v, want response.start, native, finish", types)
		}
		content := own(t, events)
		text, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(content, compactionTokenPrefix))
		if err != nil || string(text) != "prefix\nthe summary" || !strings.HasPrefix(content, compactionTokenPrefix) {
			t.Errorf("encrypted_content %q; want the prefix and the summary in base64 (%v)", content, err)
		}
		last := events[len(events)-1]
		if last.Usage == nil || *last.Usage.InputTokens != 10 || *last.Usage.OutputTokens != 4 {
			t.Errorf("finish usage %+v, want 10 in, 4 out", last.Usage)
		}
	})

	t.Run("whole", func(t *testing.T) {
		events, err := CompactionTurnEvents(compactReply(`[`+summary+`]`), false)
		if err != nil {
			t.Fatal(err)
		}
		last := events[len(events)-1]
		if last.Type != llm.EventFinish || !strings.Contains(string(last.Raw), `"status":"completed"`) || !strings.Contains(string(last.Raw), compactionTokenPrefix) {
			t.Errorf("final event %+v; want finish carrying the completed Response with the compaction item", last)
		}
		own(t, events)
	})

	t.Run("a compaction item already there is kept", func(t *testing.T) {
		events, err := CompactionTurnEvents(compactReply(`[{"type":"compaction","id":"cmp_1","encrypted_content":"enc"}]`), true)
		if err != nil {
			t.Fatal(err)
		}
		if got := own(t, events); got != "enc" {
			t.Errorf("encrypted_content %q, want enc", got)
		}
	})

	t.Run("no summary", func(t *testing.T) {
		for _, output := range []string{`[]`, `[{"type":"message","role":"user","content":[{"type":"input_text","text":" "}]}]`} {
			if _, err := CompactionTurnEvents(compactReply(output), true); err == nil {
				t.Errorf("output %s: no error", output)
			}
		}
		if _, err := CompactionTurnEvents([]byte(`nope`), true); err == nil {
			t.Error("a reply that is not JSON: no error")
		}
	})
}

func TestCompactionItemReplays(t *testing.T) {
	events, err := CompactionTurnEvents(compactReply(`[{"type":"message","role":"user","content":[{"type":"input_text","text":"the summary"}]}]`), false)
	if err != nil {
		t.Fatal(err)
	}
	var resp struct {
		Output []json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal(events[len(events)-1].Raw, &resp); err != nil || len(resp.Output) != 1 {
		t.Fatalf("final event %s: %v", events[len(events)-1].Raw, err)
	}
	ours := string(resp.Output[0])
	body := `{"model":"m","input":[{"type":"message","role":"user","content":"hi"},` + ours + `,{"type":"message","role":"user","content":"next"}]}`
	req, err := ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, it := range req.Items {
		if it.Type != llm.ItemTypeMessage {
			t.Fatalf("item %+v is not a message", it)
		}
		texts = append(texts, it.Content[0].Text)
	}
	if strings.Join(texts, "|") != "hi|the summary|next" {
		t.Errorf("messages %q, want hi, the summary, next", texts)
	}
	if strings.Contains(string(req.Native.Body), "compaction") {
		t.Errorf("native body %s still holds the compaction item", req.Native.Body)
	}

	foreign := `{"type":"compaction","id":"cmp_x","encrypted_content":"gAAAAB-opaque"}`
	req, err = ParseRequest([]byte(`{"model":"m","input":[` + foreign + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(req.Items) != 1 || req.Items[0].Type != llm.ItemTypeNative || !strings.Contains(string(req.Native.Body), "gAAAAB-opaque") {
		t.Errorf("an OpenAI compaction item changed: items %+v, body %s", req.Items, req.Native.Body)
	}
}
