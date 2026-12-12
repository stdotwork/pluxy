package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
)

func startClaudeWebSearchFailoverCore(t *testing.T, srv *claudetest.Server, keyA, keyB string) string {
	t.Helper()
	settings := srv.Settings("")
	return runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"management_key": managementKeyHash,
		"client_keys":    []string{clientKey},
		"routing":        map[string]any{"strategy": "round-robin", "session_affinity": map[string]any{"enabled": false}},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "claude", "pluxy-extension.json"),
			"accounts": []any{
				map[string]any{
					"id": "credential-a", "settings": settings, "models": []string{"claude-opus-4-6"},
					"credential": map[string]any{"kind": "api_key", "api_key": keyA},
				},
				map[string]any{
					"id": "credential-b", "settings": settings, "models": []string{"claude-opus-4-6"},
					"credential": map[string]any{"kind": "api_key", "api_key": keyB},
				},
			},
		},
	})
}

func writeClaudeWebSearchReply(w http.ResponseWriter, encrypted string) {
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"msg_search_a","type":"message","role":"assistant","model":"claude-opus-4-6",`+
		`"content":[`+
		`{"type":"server_tool_use","id":"srvtoolu_a","name":"web_search","input":{"query":"pluxy web search replay"}},`+
		`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_a","content":[`+
		`{"type":"web_search_result","title":"Search result","url":"https://example.com/result","encrypted_content":"`+encrypted+`","page_age":"1 day"}]},`+
		`{"type":"text","text":"The search result is available."}],`+
		`"stop_reason":"end_turn","stop_sequence":null,"usage":{"input_tokens":12,"output_tokens":8}}`)
}

func writeClaudeTextReply(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"id":"msg_replay","type":"message","role":"assistant","model":"claude-opus-4-6",`+
		`"content":[{"type":"text","text":%q}],"stop_reason":"end_turn","stop_sequence":null,`+
		`"usage":{"input_tokens":12,"output_tokens":8}}`, text)
}

func writeClaudeCitedTextReply(w http.ResponseWriter, text, url, title, encryptedIndex string) {
	w.Header().Set("Content-Type", "application/json")
	b, _ := json.Marshal(map[string]any{
		"id":    "msg_replay",
		"type":  "message",
		"role":  "assistant",
		"model": "claude-opus-4-6",
		"content": []any{map[string]any{
			"type": "text",
			"text": text,
			"citations": []any{map[string]any{
				"type":            "web_search_result_location",
				"url":             url,
				"title":           title,
				"encrypted_index": encryptedIndex,
				"cited_text":      text,
			}},
		}},
		"stop_reason":   "end_turn",
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 12, "output_tokens": 8},
	})
	_, _ = w.Write(b)
}

func writeClaudeCredentialError(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	b, _ := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "invalid_request_error", "message": message}})
	w.Write(b)
}

func claudeRequestKey(r *http.Request) string {
	return r.Header.Get("X-Api-Key")
}

func TestVerifyWebSearchReplayForeignCitationsDoNotFailCredentialFailover(t *testing.T) {
	const (
		badIndex      = "encrypted-index-minted-for-a"
		replyText     = "The cited answer remains usable."
		citationURL   = "https://example.com/result"
		citationTitle = "Search result"
	)
	srv := claudetest.New(t)
	keyA, keyB := srv.IssueKey(), srv.IssueKey()
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		if claudeRequestKey(r) == keyB && strings.Contains(string(req.Body), badIndex) {
			writeClaudeCredentialError(w, "messages.1.content.1.citations.0: Invalid `encrypted_index` in `text` block")
			return
		}
		writeClaudeCitedTextReply(w, replyText, citationURL, citationTitle, "encrypted-index-reply")
	}
	base := startClaudeWebSearchFailoverCore(t, srv, keyA, keyB)

	body, err := json.Marshal(map[string]any{
		"model":  "claude-opus-4-6",
		"stream": false,
		"tools":  []any{map[string]any{"type": "web_search"}},
		"input": []any{
			map[string]any{"type": "message", "role": "user", "content": "Find the pluxy result."},
			map[string]any{"type": "message", "role": "assistant", "content": []any{
				map[string]any{
					"type": "output_text", "text": "The result is cited below.",
					"annotations": []any{map[string]any{
						"type": "web_search_result_location", "url": citationURL,
						"title": citationTitle, "encrypted_index": badIndex, "cited_text": "result",
					}},
				},
			}},
			map[string]any{"type": "message", "role": "user", "content": "Continue from the earlier answer."},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for turn, wantAccount := range []string{"a", "b"} {
		code, reply := clientPost(t, base, "/v1/responses", string(body), nil)
		if code != http.StatusOK || !strings.Contains(reply, replyText) {
			t.Fatalf("turn %d on credential %s: status %d, body %s", turn+1, wantAccount, code, reply)
		}
		var resp struct {
			Output []struct {
				Type    string `json:"type"`
				Content []struct {
					Type        string `json:"type"`
					Text        string `json:"text"`
					Annotations []struct {
						Type       string `json:"type"`
						URL        string `json:"url"`
						Title      string `json:"title"`
						StartIndex int    `json:"start_index"`
						EndIndex   int    `json:"end_index"`
					} `json:"annotations"`
				} `json:"content"`
			} `json:"output"`
		}
		if err := json.Unmarshal([]byte(reply), &resp); err != nil {
			t.Fatalf("turn %d on credential %s: decode reply: %v: %s", turn+1, wantAccount, err, reply)
		}
		var found bool
		for _, item := range resp.Output {
			if item.Type != "message" {
				continue
			}
			for _, part := range item.Content {
				if part.Type != "output_text" {
					continue
				}
				for _, ann := range part.Annotations {
					if ann.Type == "url_citation" && ann.URL == citationURL && ann.Title == citationTitle &&
						ann.StartIndex == 0 && ann.EndIndex == len([]rune(replyText)) {
						found = true
					}
				}
			}
		}
		if !found {
			t.Fatalf("turn %d on credential %s: reply dropped citation annotations: %s", turn+1, wantAccount, reply)
		}
	}
	requests := srv.Requests()
	if len(requests) != 2 {
		t.Fatalf("upstream got %d Messages requests, want 2", len(requests))
	}
	if gotA, gotB := requests[0].Header.Get("X-Api-Key"), requests[1].Header.Get("X-Api-Key"); gotA != keyA || gotB != keyB {
		t.Fatalf("upstream credentials = %q then %q, want A then B", gotA, gotB)
	}
	if strings.Contains(string(requests[1].Body), badIndex) {
		t.Fatalf("the request sent credential A's encrypted_index to credential B: %s", requests[1].Body)
	}
}

// A web_search_call's encrypted result from credential A: when the next turn is routed to
// credential B, Claude refuses that result and the conversation cannot continue.
func TestVerifyWebSearchReplayForeignSearchResultsDoNotFailCredentialFailover(t *testing.T) {
	const encryptedA = "encrypted-content-minted-for-a"
	srv := claudetest.New(t)
	keyA, keyB := srv.IssueKey(), srv.IssueKey()
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		key := claudeRequestKey(r)
		body := string(req.Body)
		replay := strings.Contains(body, `"web_search_tool_result"`)
		switch {
		case !replay:
			if key != keyA {
				writeClaudeCredentialError(w, "the first turn did not reach credential A")
				return
			}
			writeClaudeWebSearchReply(w, encryptedA)
		case key == keyA:
			if !strings.Contains(body, encryptedA) {
				writeClaudeCredentialError(w, "the replay on credential A lost its search result")
				return
			}
			writeClaudeTextReply(w, "The search result is still here.")
		case key == keyB:
			if strings.Contains(body, encryptedA) {
				writeClaudeCredentialError(w, "messages.1.content.1: Invalid `encrypted_content` in `search_result` block")
				return
			}
			writeClaudeTextReply(w, "The conversation continued after failover.")
		default:
			http.Error(w, "unexpected credential", http.StatusUnauthorized)
		}
	}
	base := startClaudeWebSearchFailoverCore(t, srv, keyA, keyB)

	firstBody, _ := json.Marshal(map[string]any{
		"model":  "claude-opus-4-6",
		"stream": false,
		"tools":  []any{map[string]any{"type": "web_search"}},
		"input": []any{map[string]any{
			"type": "message", "role": "user",
			"content": []any{map[string]any{"type": "input_text", "text": "Search for the pluxy result."}},
		}},
	})
	code, reply := clientPost(t, base, "/v1/responses", string(firstBody), nil)
	if code != http.StatusOK {
		t.Fatalf("first turn: status %d, body %s", code, reply)
	}
	var first struct {
		Output []json.RawMessage `json:"output"`
	}
	if err := json.Unmarshal([]byte(reply), &first); err != nil {
		t.Fatalf("first reply: %v: %s", err, reply)
	}
	var searchRaw json.RawMessage
	var search map[string]any
	for _, raw := range first.Output {
		var item map[string]any
		if json.Unmarshal(raw, &item) == nil && item["type"] == "web_search_call" {
			searchRaw, search = raw, item
			break
		}
	}
	results, _ := search["results"].([]any)
	if search == nil || len(results) != 1 || !strings.Contains(string(searchRaw), encryptedA) {
		t.Fatalf("first reply has no web_search_call with its encrypted result: %s", reply)
	}

	input := []any{map[string]any{
		"type": "message", "role": "user",
		"content": []any{map[string]any{"type": "input_text", "text": "Search for the pluxy result."}},
	}}
	for _, item := range first.Output {
		input = append(input, item)
	}
	input = append(input, map[string]any{
		"type": "message", "role": "user",
		"content": []any{map[string]any{"type": "input_text", "text": "Continue using the earlier search."}},
	})
	replayBody, _ := json.Marshal(map[string]any{
		"model":  "claude-opus-4-6",
		"stream": false,
		"tools":  []any{map[string]any{"type": "web_search"}},
		"input":  input,
	})

	code, reply = clientPost(t, base, "/v1/responses", string(replayBody), nil)
	if code != http.StatusOK || !strings.Contains(reply, "The conversation continued after failover.") {
		requests := srv.Requests()
		t.Fatalf("replay after failover: status %d, body %s; upstream requests %d", code, reply, len(requests))
	}
	code, reply = clientPost(t, base, "/v1/responses", string(replayBody), nil)
	if code != http.StatusOK || !strings.Contains(reply, "The search result is still here.") {
		t.Fatalf("replay on the minting credential: status %d, body %s", code, reply)
	}
	requests := srv.Requests()
	if len(requests) != 3 {
		t.Fatalf("upstream got %d Messages requests, want 3", len(requests))
	}
	if gotA, gotB, gotA2 := requests[0].Header.Get("X-Api-Key"), requests[1].Header.Get("X-Api-Key"), requests[2].Header.Get("X-Api-Key"); gotA != keyA || gotB != keyB || gotA2 != keyA {
		t.Fatalf("upstream credentials = %q, %q, %q; want A, B, A", gotA, gotB, gotA2)
	}
}

func TestVerifyWebSearchReplayNativeMessagesHistoryDoesNotFailCredentialFailover(t *testing.T) {
	srv := claudetest.New(t)
	keyA, keyB := srv.IssueKey(), srv.IssueKey()
	owners := map[string]string{keyA: "credential-a", keyB: "credential-b"}
	encrypted := func(kind, key string) string { return kind + "-minted-for-" + owners[key] }
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		key := claudeRequestKey(r)
		body := string(req.Body)
		for _, other := range []string{keyA, keyB} {
			if other == key {
				continue
			}
			switch {
			case strings.Contains(body, encrypted("content", other)):
				writeClaudeCredentialError(w, "messages.1.content.1: Invalid `encrypted_content` in `search_result` block")
				return
			case strings.Contains(body, encrypted("index", other)):
				writeClaudeCredentialError(w, "messages.1.content.2.citations.0: Invalid `encrypted_index` in `text` block")
				return
			}
		}
		if !strings.Contains(body, "Continue from the search.") {
			w.Header().Set("Content-Type", "application/json")
			b, _ := json.Marshal(map[string]any{
				"id": "msg_native", "type": "message", "role": "assistant", "model": "claude-opus-4-6",
				"content": []any{
					map[string]any{"type": "server_tool_use", "id": "srvtoolu_native", "name": "web_search", "input": map[string]any{"query": "pluxy"}},
					map[string]any{"type": "web_search_tool_result", "tool_use_id": "srvtoolu_native", "content": []any{
						map[string]any{"type": "web_search_result", "url": "https://example.com/result", "title": "Result", "encrypted_content": encrypted("content", key), "page_age": "1 day"},
					}},
					map[string]any{"type": "text", "text": "The search found it.", "citations": []any{
						map[string]any{"type": "web_search_result_location", "url": "https://example.com/result", "title": "Result", "encrypted_index": encrypted("index", key), "cited_text": "found"},
					}},
				},
				"stop_reason": "end_turn", "stop_sequence": nil, "usage": map[string]any{"input_tokens": 12, "output_tokens": 8},
			})
			w.Write(b)
			return
		}
		writeClaudeTextReply(w, "The conversation continued.")
	}
	base := startClaudeWebSearchFailoverCore(t, srv, keyA, keyB)
	messagesHeaders := map[string]string{"Anthropic-Version": "2023-06-01"}

	firstBody := `{"model":"claude-opus-4-6","max_tokens":64,"messages":[{"role":"user","content":"Search for pluxy."}]}`
	code, reply := clientPost(t, base, "/v1/messages", firstBody, messagesHeaders)
	if code != http.StatusOK {
		t.Fatalf("first turn: status %d, body %s", code, reply)
	}
	var first struct {
		Content []json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal([]byte(reply), &first); err != nil || len(first.Content) != 3 {
		t.Fatalf("first reply: %v: %s", err, reply)
	}
	history, _ := json.Marshal(map[string]any{
		"model": "claude-opus-4-6", "max_tokens": 64,
		"messages": []any{
			map[string]any{"role": "user", "content": "Search for pluxy."},
			map[string]any{"role": "assistant", "content": first.Content},
			map[string]any{"role": "user", "content": "Continue from the search."},
		},
	})

	code, reply = clientPost(t, base, "/v1/messages", string(history), messagesHeaders)
	if code != http.StatusOK || !strings.Contains(reply, "The conversation continued.") {
		t.Fatalf("history on the other credential: status %d, body %s", code, reply)
	}
	code, reply = clientPost(t, base, "/v1/messages", string(history), messagesHeaders)
	if code != http.StatusOK || !strings.Contains(reply, "The conversation continued.") {
		t.Fatalf("history on the minting credential: status %d, body %s", code, reply)
	}

	requests := srv.Requests()
	if len(requests) != 3 {
		t.Fatalf("upstream got %d Messages requests, want 3", len(requests))
	}
	if gotA, gotB, gotA2 := requests[0].Header.Get("X-Api-Key"), requests[1].Header.Get("X-Api-Key"), requests[2].Header.Get("X-Api-Key"); gotA != keyA || gotB != keyB || gotA2 != keyA {
		t.Fatalf("upstream credentials = %q, %q, %q; want A, B, A", gotA, gotB, gotA2)
	}
	onB := string(requests[1].Body)
	for _, left := range []string{encrypted("content", keyA), encrypted("index", keyA), "web_search_tool_result", "server_tool_use"} {
		if strings.Contains(onB, left) {
			t.Errorf("the request to credential B still holds %q: %s", left, onB)
		}
	}
	if !strings.Contains(onB, "The search found it.") {
		t.Errorf("the request to credential B lost the answer text: %s", onB)
	}
	onA := string(requests[2].Body)
	for _, kept := range []string{encrypted("content", keyA), encrypted("index", keyA)} {
		if !strings.Contains(onA, kept) {
			t.Errorf("the request back to credential A lost %q: %s", kept, onA)
		}
	}
}

func TestVerifyWebSearchReplayRefusedHistoryIsSentAgainWithoutSearch(t *testing.T) {
	srv := claudetest.New(t)
	keyA, keyB := srv.IssueKey(), srv.IssueKey()
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		if strings.Contains(string(req.Body), "encrypted_") {
			writeClaudeCredentialError(w, "messages.1.content.1: Invalid `encrypted_content` in `search_result` block")
			return
		}
		writeClaudeTextReply(w, "The conversation continued.")
	}
	base := startClaudeWebSearchFailoverCore(t, srv, keyA, keyB)

	history := `{"model":"claude-opus-4-6","max_tokens":64,"messages":[{"role":"user","content":"Search for pluxy."},{"role":"assistant","content":[` +
		`{"type":"server_tool_use","id":"srvtoolu_old","name":"web_search","input":{"query":"pluxy"}},` +
		`{"type":"web_search_tool_result","tool_use_id":"srvtoolu_old","content":[{"type":"web_search_result","url":"https://example.com","title":"Result","encrypted_content":"minted-before-the-restart"}]},` +
		`{"type":"text","text":"The search found it.","citations":[{"type":"web_search_result_location","url":"https://example.com","title":"Result","encrypted_index":"index-before-the-restart","cited_text":"found"}]}]},` +
		`{"role":"user","content":"Continue from the search."}]}`
	code, reply := clientPost(t, base, "/v1/messages", history, map[string]string{"Anthropic-Version": "2023-06-01"})
	if code != http.StatusOK || !strings.Contains(reply, "The conversation continued.") {
		t.Fatalf("history with search content nobody recorded: status %d, body %s", code, reply)
	}
	requests := srv.Requests()
	if len(requests) != 2 {
		t.Fatalf("upstream got %d Messages requests, want the refused one and one more", len(requests))
	}
	if first, second := requests[0].Header.Get("X-Api-Key"), requests[1].Header.Get("X-Api-Key"); first != second {
		t.Fatalf("the second request went to another credential: %q then %q", first, second)
	}
	if !strings.Contains(string(requests[0].Body), "minted-before-the-restart") {
		t.Fatalf("the first request did not carry the search content: %s", requests[0].Body)
	}
	for _, left := range []string{"encrypted_", "web_search_tool_result", "server_tool_use"} {
		if strings.Contains(string(requests[1].Body), left) {
			t.Errorf("the second request still holds %q: %s", left, requests[1].Body)
		}
	}
	if !strings.Contains(string(requests[1].Body), "The search found it.") {
		t.Errorf("the second request lost the answer text: %s", requests[1].Body)
	}
}
