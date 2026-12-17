package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
)

const compactionSummary = "The user asked for the files; ls showed a.txt."

var codexV2Headers = map[string]string{
	"User-Agent": "codex_cli_rs/0.150.0 (Linux; x86_64)", "Originator": "codex_cli_rs", "Version": "0.150.0", "Session_id": "s-1",
}

func compactionV2Body(model string, stream bool, tail ...string) string {
	input := `{"type":"message","role":"user","content":[{"type":"input_text","text":"List the files."}]},` +
		`{"type":"function_call","call_id":"call_1","name":"shell","arguments":"{\"command\":[\"ls\"]}"},` +
		`{"type":"function_call_output","call_id":"call_1","output":"a.txt"},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"There is one file, a.txt."}]}`
	for _, item := range tail {
		input += "," + item
	}
	s := "false"
	if stream {
		s = "true"
	}
	return `{"model":"` + model + `","stream":` + s + `,"instructions":"You are a coding agent.","input":[` + input + `],` +
		`"tools":[{"type":"function","name":"shell","parameters":{"type":"object","properties":{}}}],` +
		`"tool_choice":"auto","parallel_tool_calls":false,"reasoning":{"effort":"high"},"store":false,"include":["reasoning.encrypted_content"]}`
}

func sseData(t *testing.T, body string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, frame := range strings.Split(body, "\n\n") {
		for _, line := range strings.Split(frame, "\n") {
			data, ok := strings.CutPrefix(line, "data: ")
			if !ok {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatalf("event %q: %v", data, err)
			}
			out = append(out, m)
		}
	}
	return out
}

func compactionItems(t *testing.T, output any) []map[string]any {
	t.Helper()
	list, _ := output.([]any)
	var out []map[string]any
	for _, v := range list {
		if m, _ := v.(map[string]any); m["type"] == "compaction" {
			out = append(out, m)
		}
	}
	return out
}

func requireCompactionStream(t *testing.T, body string) map[string]any {
	t.Helper()
	var done []map[string]any
	var completed map[string]any
	var types []string
	for _, ev := range sseData(t, body) {
		typ, _ := ev["type"].(string)
		types = append(types, typ)
		switch typ {
		case "response.output_item.done":
			if item, _ := ev["item"].(map[string]any); item["type"] == "compaction" {
				done = append(done, item)
			}
		case "response.completed":
			completed = ev
		}
	}
	if len(done) != 1 || completed == nil || types[0] != "response.created" || types[len(types)-1] != "response.completed" {
		t.Fatalf("stream events %v from %s; want response.created, one compaction output_item.done, response.completed", types, body)
	}
	resp, _ := completed["response"].(map[string]any)
	if got := compactionItems(t, resp["output"]); len(got) != 1 || got[0]["encrypted_content"] != done[0]["encrypted_content"] {
		t.Errorf("completed output %v; want the streamed compaction item", resp["output"])
	}
	usage, _ := resp["usage"].(map[string]any)
	if usage["input_tokens"] == nil || usage["output_tokens"] == nil {
		t.Errorf("completed response has no usage: %v", resp)
	}
	return done[0]
}

func requireCompactionResponse(t *testing.T, body string) map[string]any {
	t.Helper()
	var resp struct {
		Object string `json:"object"`
		Status string `json:"status"`
		Output any    `json:"output"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil {
		t.Fatalf("reply %s: %v", body, err)
	}
	items := compactionItems(t, resp.Output)
	if resp.Object != "response" || resp.Status != "completed" || len(items) != 1 {
		t.Fatalf("reply %s; want a completed response whose one output item is a compaction", body)
	}
	return items[0]
}

type compactionAccount struct {
	name     string
	marker   string
	model    string
	manifest string
	account  map[string]any
	upstream func() [][]byte
}

func compactionAccounts(t *testing.T) []compactionAccount {
	t.Helper()
	var accounts []compactionAccount

	var mu sync.Mutex
	var chatBodies [][]byte
	chat := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"object":"list","data":[{"id":"gpt-4.1","object":"model"}]}`)
			return
		}
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		chatBodies = append(chatBodies, body)
		mu.Unlock()
		text := compactionSummary
		if !strings.Contains(string(body), "CONTEXT CHECKPOINT COMPACTION") {
			text = "Carrying on."
		}
		io.WriteString(w, `{"id":"chatcmpl_c1","object":"chat.completion","created":1700000000,"model":"gpt-4.1",`+
			`"choices":[{"index":0,"message":{"role":"assistant","content":"`+text+`"},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":144,"completion_tokens":76,"total_tokens":220}}`)
	}))
	t.Cleanup(chat.Close)
	accounts = append(accounts, compactionAccount{
		name: "chat", marker: "CONTEXT CHECKPOINT COMPACTION", model: "gpt-4.1", manifest: filepath.Join(binDir, "pluxy-extension.json"),
		account: map[string]any{"id": "chat-acct", "settings": map[string]any{"base_url": chat.URL + "/v1", "wire_api": "chat"},
			"credential": map[string]any{"kind": "api_key", "api_key": "made-up-compat-chat-key"}},
		upstream: func() [][]byte { mu.Lock(); defer mu.Unlock(); return append([][]byte(nil), chatBodies...) },
	})

	claude := claudetest.New(t)
	claude.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.Contains(string(req.Body), `"compaction":{"type":"summarize"}`) {
			io.WriteString(w, `{"id":"msg_compact1","type":"message","role":"assistant","model":"claude-opus-4-6",`+
				`"content":[{"type":"compaction","content":"`+compactionSummary+`","signature":"EuYBCkQYexample"}],`+
				`"stop_reason":"compaction","stop_sequence":null,`+
				`"usage":{"input_tokens":0,"output_tokens":0,"iterations":[{"type":"compaction","input_tokens":144,"output_tokens":276}]}}`)
			return
		}
		io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-4-6",`+
			`"content":[{"type":"text","text":"Carrying on."}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}
	accounts = append(accounts, compactionAccount{
		name: "claude", marker: `"compaction":{"type":"summarize"}`, model: "claude-opus-4-6", manifest: filepath.Join(binDir, "claude", "pluxy-extension.json"),
		account: map[string]any{"id": "key", "settings": claude.Settings(""),
			"credential": map[string]any{"kind": "api_key", "api_key": claude.IssueKey()}, "models": []string{"claude-opus-4-6"}},
		upstream: func() [][]byte {
			var out [][]byte
			for _, r := range claude.Requests() {
				out = append(out, r.Body)
			}
			return out
		},
	})

	gemini := geminitest.New(t)
	gemini.Generate = func(w http.ResponseWriter, r *http.Request, req geminitest.Request) {
		w.Header().Set("Content-Type", "application/json")
		text := compactionSummary
		if !strings.Contains(string(req.Body), "CONTEXT CHECKPOINT COMPACTION") {
			text = "Carrying on."
		}
		io.WriteString(w, `{"responseId":"gem_compact_1","modelVersion":"gemini-2.5-pro",`+
			`"candidates":[{"content":{"role":"model","parts":[{"text":"`+text+`"}]},"finishReason":"STOP","index":0}],`+
			`"usageMetadata":{"promptTokenCount":144,"candidatesTokenCount":76}}`)
	}
	accounts = append(accounts, compactionAccount{
		name: "gemini", marker: "CONTEXT CHECKPOINT COMPACTION", model: "gemini-2.5-pro", manifest: geminiManifest(t),
		account: map[string]any{"id": "key", "settings": map[string]any{"base_url": gemini.URL},
			"credential": map[string]any{"kind": "api_key", "api_key": gemini.IssueKey()}, "models": []string{"gemini-2.5-pro"}},
		upstream: func() [][]byte {
			var out [][]byte
			for _, r := range gemini.Requests() {
				out = append(out, r.Body)
			}
			return out
		},
	})

	ag := agtest.New(t)
	ag.Generate = func(w http.ResponseWriter, r *http.Request, req agtest.Request) {
		text := compactionSummary
		if !strings.Contains(string(req.Body), "CONTEXT CHECKPOINT COMPACTION") {
			text = "Carrying on."
		}
		agtest.JSONText(w, text)
	}
	agAccess, agRefresh := ag.Grant()
	accounts = append(accounts, compactionAccount{
		name: "antigravity", marker: "CONTEXT CHECKPOINT COMPACTION", model: "gemini-3.8-flash-high", manifest: filepath.Join(binDir, "antigravity", "pluxy-extension.json"),
		account: map[string]any{"id": "ag", "settings": ag.Settings(), "models": []string{"gemini-3.8-flash-high"},
			"credential": map[string]any{"kind": "oauth", "access_token": agAccess, "refresh_token": agRefresh,
				"data": map[string]any{"project_id": agtest.Project}}},
		upstream: func() [][]byte {
			var out [][]byte
			for _, r := range ag.Requests() {
				if strings.HasPrefix(r.Path, "/v1internal:generateContent") || strings.HasPrefix(r.Path, "/v1internal:streamGenerateContent") {
					out = append(out, r.Body)
				}
			}
			return out
		},
	})
	return accounts
}

func TestCodexCompactionV2OnAnyAccount(t *testing.T) {
	t.Parallel()
	for _, acct := range compactionAccounts(t) {
		t.Run(acct.name, func(t *testing.T) {
			base := runCore(t, map[string]any{
				"listen":         "127.0.0.1:0",
				"client_keys":    []string{clientKey},
				"management_key": managementKeyHash,
				"extension":      map[string]any{"manifest": acct.manifest, "accounts": []any{acct.account}},
			})
			trigger := `{"type":"compaction_trigger"}`

			code, reply := clientPost(t, base, "/v1/responses", compactionV2Body(acct.model, true, trigger), codexV2Headers)
			if code != http.StatusOK {
				t.Fatalf("streamed turn: status %d: %s", code, reply)
			}
			streamed := requireCompactionStream(t, reply)

			code, reply = clientPost(t, base, "/v1/responses", compactionV2Body(acct.model, false, trigger), codexV2Headers)
			if code != http.StatusOK {
				t.Fatalf("non-streamed turn: status %d: %s", code, reply)
			}
			whole := requireCompactionResponse(t, reply)
			if whole["encrypted_content"] != streamed["encrypted_content"] {
				t.Errorf("streamed and whole replies carry different summaries: %v and %v", streamed, whole)
			}

			sent := acct.upstream()
			if len(sent) != 2 {
				t.Fatalf("upstream got %d requests, want 2", len(sent))
			}
			for _, body := range sent {
				if strings.Contains(string(body), "compaction_trigger") || !strings.Contains(string(body), acct.marker) {
					t.Errorf("upstream body %s; want the conversation and the compaction request, without the trigger", body)
				}
			}

			item, _ := json.Marshal(streamed)
			code, reply = clientPost(t, base, "/v1/responses",
				compactionV2Body(acct.model, false, string(item), `{"type":"message","role":"user","content":[{"type":"input_text","text":"Now delete it."}]}`), codexV2Headers)
			if code != http.StatusOK {
				t.Fatalf("turn after the compaction: status %d: %s", code, reply)
			}
			sent = acct.upstream()
			last := string(sent[len(sent)-1])
			if len(sent) != 3 || !strings.Contains(last, compactionSummary) || !strings.Contains(last, "Another language model started to solve this problem") ||
				strings.Contains(last, "pluxy.compaction") || strings.Contains(last, "encrypted_content") {
				t.Errorf("upstream turn after the compaction (%d requests): %s; want the summary as a user message and no compaction item", len(sent), last)
			}
		})
	}
}

func TestCodexCompactionV2OverWebSocket(t *testing.T) {
	t.Parallel()
	acct := compactionAccounts(t)[0]
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension":      map[string]any{"manifest": acct.manifest, "accounts": []any{acct.account}},
	})
	c := dialResponses(t, base, "User-Agent", codexV2Headers["User-Agent"], "Originator", codexV2Headers["Originator"])
	var msg map[string]any
	if err := json.Unmarshal([]byte(compactionV2Body(acct.model, true, `{"type":"compaction_trigger"}`)), &msg); err != nil {
		t.Fatal(err)
	}
	msg["type"] = "response.create"
	done := wsTurn(t, c, msg)
	resp, _ := done["response"].(map[string]any)
	if done["type"] != "response.completed" || len(compactionItems(t, resp["output"])) != 1 {
		t.Errorf("socket turn ended with %v; want response.completed with one compaction item", done)
	}
	if got := len(acct.upstream()); got != 1 {
		t.Errorf("upstream got %d requests, want 1", got)
	}
}
