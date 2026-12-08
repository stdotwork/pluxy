package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestTranslatedRequestReachesClaudeFeatures(t *testing.T) {
	srv := claudetest.New(t)
	s, err := readSettings(srv.Settings(""))
	if err != nil {
		t.Fatal(err)
	}
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}
	const tools = `"tools":[{"type":"function","function":{"name":"w","parameters":{"type":"object"}}}],`
	chat := func(model, extra string) string {
		return `{"model":"` + model + `",` + extra + `"messages":[{"role":"user","content":"w?"}]}`
	}
	for _, c := range []struct {
		name, format, body, wantBeta, wantUserID string
	}{
		{"manual thinking with tools", llm.FormatOpenAIChat, chat("claude-haiku-4-5", tools+`"reasoning_effort":"high","user":"u-1",`), interleavedThinkingBeta, "u-1"},
		{"responses manual thinking with tools", llm.FormatOpenAIResponses,
			`{"model":"claude-sonnet-4-5","tools":[{"type":"function","name":"w","parameters":{"type":"object"}}],"reasoning":{"effort":"low"},"safety_identifier":"s-1","input":"w?"}`,
			interleavedThinkingBeta, "s-1"},
		{"manual thinking without tools", llm.FormatOpenAIChat, chat("claude-haiku-4-5", `"reasoning_effort":"high",`), "", ""},
		{"tools without thinking", llm.FormatOpenAIChat, chat("claude-haiku-4-5", tools), "", ""},
		{"adaptive thinking interleaves by itself", llm.FormatOpenAIChat, chat("claude-opus-4-8", tools+`"reasoning_effort":"high",`), "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			var req llm.Request
			var err error
			if c.format == llm.FormatOpenAIResponses {
				req, err = openairesponses.ParseRequest([]byte(c.body))
			} else {
				req, err = openaichat.ParseRequest([]byte(c.body))
			}
			if err != nil {
				t.Fatal(err)
			}
			body, tr, err := buildBody(req)
			if err != nil {
				t.Fatal(err)
			}
			for _, l := range tr.Losses {
				if l.Path == "user" || l.Path == "safety_identifier" {
					t.Errorf("%s reported as %s (%s), want it carried", l.Path, l.Kind, l.Detail)
				}
			}
			n := len(srv.Requests())
			resp, err := post(context.Background(), sdk.Call{Account: protocol.Account{ID: "a", Credential: cred}, Request: req}, s, "/v1/messages", body, false, false, &sdk.Stream{})
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			got := srv.Requests()[n]
			if beta := got.Header.Get("Anthropic-Beta"); beta != c.wantBeta {
				t.Errorf("Anthropic-Beta = %q, want %q", beta, c.wantBeta)
			}
			var sent struct {
				Betas    json.RawMessage `json:"betas"`
				Metadata struct {
					UserID string `json:"user_id"`
				} `json:"metadata"`
			}
			if err := json.Unmarshal(got.Body, &sent); err != nil {
				t.Fatal(err)
			}
			if sent.Betas != nil {
				t.Errorf("upstream body carries betas %s, want them only in the header", sent.Betas)
			}
			if sent.Metadata.UserID != c.wantUserID {
				t.Errorf("metadata.user_id = %q, want %q: %s", sent.Metadata.UserID, c.wantUserID, got.Body)
			}
		})
	}
}
