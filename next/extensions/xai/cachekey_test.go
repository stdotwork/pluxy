package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/geminigenerate"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

type sentRequest struct {
	header http.Header
	body   map[string]any
}

func sendThroughGenerate(t *testing.T, accountID string, req llm.Request) sentRequest {
	t.Helper()
	var sent sentRequest
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sent.header = r.Header.Clone()
		if err := json.Unmarshal(raw, &sent.body); err != nil {
			t.Errorf("upstream body: %v: %s", err, raw)
		}
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"fixture stop"}`)
	})))
	defer srv.Close()
	set, _ := json.Marshal(map[string]any{"base_url": srv.URL})
	call := sdk.Call{Account: protocol.Account{ID: accountID, Settings: set, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "local-fixture"}}, Request: req}
	if err := generate(t.Context(), call, nil); err == nil {
		t.Fatal("refusing upstream unexpectedly succeeded")
	}
	return sent
}

func cacheKeyOf(t *testing.T, accountID string, req llm.Request) string {
	t.Helper()
	sent := sendThroughGenerate(t, accountID, req)
	key, _ := sent.body["prompt_cache_key"].(string)
	conv := sent.header.Get("x-grok-conv-id")
	if key != conv {
		t.Errorf("prompt_cache_key %q and x-grok-conv-id %q differ", key, conv)
	}
	return key
}

func chatRequest(t *testing.T, model, body string) llm.Request {
	t.Helper()
	req, err := openaichat.ParseRequest([]byte(`{"model":"` + model + `",` + body + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func claudeCodeRequest(t *testing.T, body string, headers map[string]string) llm.Request {
	t.Helper()
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Native.Headers = headers
	return req
}

func TestPromptCacheKeyDerivedForChat(t *testing.T) {
	first := cacheKeyOf(t, "acct", chatRequest(t, "grok-4.6", `"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"}]`))
	if first == "" {
		t.Fatal("no prompt_cache_key for a Chat request that carries none")
	}
	turn := `"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"hello"},{"role":"assistant","content":"hi"},{"role":"user","content":"more"}]`
	if got := cacheKeyOf(t, "acct", chatRequest(t, "grok-4.6", turn)); got != first {
		t.Errorf("second turn key %q, want the first turn's %q", got, first)
	}
	for name, other := range map[string]string{
		"account": cacheKeyOf(t, "other", chatRequest(t, "grok-4.6", turn)),
		"model":   cacheKeyOf(t, "acct", chatRequest(t, "grok-4.7", turn)),
		"opening": cacheKeyOf(t, "acct", chatRequest(t, "grok-4.6", `"messages":[{"role":"system","content":"be brief"},{"role":"user","content":"another"}]`)),
	} {
		if other == "" || other == first {
			t.Errorf("a different %s gave key %q, want one unlike %q", name, other, first)
		}
	}
}

func TestPromptCacheKeyDerivedForGemini(t *testing.T) {
	req, err := geminigenerate.ParseRequest("grok-4.6", false, []byte(`{"contents":[{"role":"user","parts":[{"text":"hello"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if key := cacheKeyOf(t, "acct", req); key == "" {
		t.Error("no prompt_cache_key for a Gemini request")
	}
}

func TestPromptCacheKeyForClaudeCode(t *testing.T) {
	body := func(opening string) string {
		return `{"model":"grok-4.6","max_tokens":9,"system":"you are Claude Code","messages":[{"role":"user","content":"` + opening + `"}]}`
	}
	session := map[string]string{"x-claude-code-session-id": "11111111-2222-3333-4444-555555555555"}
	main := cacheKeyOf(t, "acct", claudeCodeRequest(t, body("first"), session))
	if main == "" {
		t.Fatal("no prompt_cache_key for a Claude Code request with a session header")
	}
	if got := cacheKeyOf(t, "acct", claudeCodeRequest(t, body("a different opening"), session)); got != main {
		t.Errorf("same session, other opening: key %q, want %q", got, main)
	}
	sub := map[string]string{"x-claude-code-session-id": session["x-claude-code-session-id"], "x-claude-code-agent-id": "agent-7"}
	if got := cacheKeyOf(t, "acct", claudeCodeRequest(t, body("first"), sub)); got == "" || got == main {
		t.Errorf("sub-agent key %q, want one unlike the main agent's %q", got, main)
	}
	other := map[string]string{"x-claude-code-session-id": "99999999-2222-3333-4444-555555555555"}
	if got := cacheKeyOf(t, "acct", claudeCodeRequest(t, body("first"), other)); got == "" || got == main {
		t.Errorf("other session key %q, want one unlike %q", got, main)
	}
	if got := cacheKeyOf(t, "acct", claudeCodeRequest(t, body("first"), nil)); got == "" || got == main {
		t.Errorf("no session header: key %q, want the conversation's own, unlike %q", got, main)
	}
}

func TestPromptCacheKeyFromClaudeCodeUserID(t *testing.T) {
	withUser := func(id string) llm.Request {
		return claudeCodeRequest(t, `{"model":"grok-4.6","max_tokens":9,"metadata":{"user_id":"`+id+`"},"messages":[{"role":"user","content":"hi"}]}`, nil)
	}
	legacy := cacheKeyOf(t, "acct", withUser("user_abc_account__session_aaaaaaaa-0000-0000-0000-000000000000"))
	again := cacheKeyOf(t, "acct", claudeCodeRequest(t, `{"model":"grok-4.6","max_tokens":9,"metadata":{"user_id":"user_abc_account__session_aaaaaaaa-0000-0000-0000-000000000000"},"messages":[{"role":"user","content":"changed"}]}`, nil))
	if legacy == "" || legacy != again {
		t.Errorf("session in metadata.user_id: keys %q and %q, want one session key", legacy, again)
	}
	structured := cacheKeyOf(t, "acct", withUser(`{\"session_id\":\"bbbbbbbb-0000-0000-0000-000000000000\"}`))
	if structured == "" || structured == legacy {
		t.Errorf("JSON user_id key %q, want one unlike %q", structured, legacy)
	}
}

func TestPromptCacheKeyOfResponsesClient(t *testing.T) {
	own, err := openairesponses.ParseRequest([]byte(`{"model":"grok-4.6","prompt_cache_key":" mine ","input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	sent := sendThroughGenerate(t, "acct", own)
	if sent.body["prompt_cache_key"] != " mine " {
		t.Errorf("client's own key changed to %v", sent.body["prompt_cache_key"])
	}
	if got := sent.header.Get("x-grok-conv-id"); got != "mine" {
		t.Errorf("x-grok-conv-id = %q, want the client's key", got)
	}
	for name, body := range map[string]string{
		"missing":      `{"model":"grok-4.6","input":"hi"}`,
		"empty":        `{"model":"grok-4.6","prompt_cache_key":"","input":"hi"}`,
		"null":         `{"model":"grok-4.6","prompt_cache_key":null,"input":"hi"}`,
		"item input":   `{"model":"grok-4.6","input":[{"role":"user","content":"hi"}]}`,
		"part content": `{"model":"grok-4.6","input":[{"role":"user","content":[{"type":"input_text","text":"hi"}]}]}`,
	} {
		req, err := openairesponses.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if key := cacheKeyOf(t, "acct", req); key == "" {
			t.Errorf("%s: no prompt_cache_key derived", name)
		}
	}
}

func TestNoPromptCacheKeyWithoutConversation(t *testing.T) {
	req, err := openairesponses.ParseRequest([]byte(`{"model":"grok-4.6","input":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	sent := sendThroughGenerate(t, "acct", req)
	if _, ok := sent.body["prompt_cache_key"]; ok || sent.header.Get("x-grok-conv-id") != "" {
		t.Errorf("key %v, header %q for a request with no messages", sent.body["prompt_cache_key"], sent.header.Get("x-grok-conv-id"))
	}
}
