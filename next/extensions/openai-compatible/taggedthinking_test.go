package main

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const grokThinkingBody = `{"model":"m","max_tokens":64,"messages":[{"role":"user","content":"hi"},` +
	`{"role":"assistant","content":[{"type":"thinking","thinking":"g","signature":"grok#R3JvayBibG9i"},` +
	`{"type":"thinking","thinking":"k","signature":"sig-kept"},{"type":"text","text":"ok"}]},` +
	`{"role":"user","content":"more"}]}`

func TestTaggedThinkingLeavesMessagesPassthrough(t *testing.T) {
	body, tr, err := upstreamBody(claudeCodeRequest(t, grokThinkingBody), llm.FormatAnthropicMessages, settings{BaseURL: "https://example.test/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), "R3JvayBibG9i") || !strings.Contains(string(body), "sig-kept") {
		t.Errorf("body = %s, want the Grok thinking dropped and the other kept", body)
	}
	if paths := tr.DroppedPaths(); len(paths) != 1 || paths[0] != "messages[1].content[0]" {
		t.Errorf("dropped %q, want messages[1].content[0]", paths)
	}

	var counted string
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		counted = string(b)
		http.NotFound(w, r)
	})))
	t.Cleanup(srv.Close)
	call := sdk.Call{
		Account: protocol.Account{ID: "o", Settings: json.RawMessage(`{"base_url":"` + srv.URL + `","wire_api":"messages"}`),
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}},
		Request: claudeCodeRequest(t, grokThinkingBody),
	}
	_ = countTokens(context.Background(), call, nil)
	if counted == "" || strings.Contains(counted, "R3JvayBibG9i") {
		t.Errorf("count body = %s, want one without the Grok thinking", counted)
	}

	reject := claudeCodeRequest(t, grokThinkingBody)
	reject.DropPolicy = llm.DropReject
	_, _, err = upstreamBody(reject, llm.FormatAnthropicMessages, settings{BaseURL: "https://example.test/v1"})
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUnsupported {
		t.Errorf("reject policy: err %v, want unsupported", err)
	}
}
