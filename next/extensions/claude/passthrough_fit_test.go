package main

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestPassthroughFitsBodyThroughExtension(t *testing.T) {
	srv := claudetest.New(t)
	var cfg map[string]any
	_ = json.Unmarshal(srv.Settings(""), &cfg)
	cfg["cache_ttl"] = "1h"
	raw, _ := json.Marshal(cfg)
	account := protocol.Account{ID: "claude", Settings: raw, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
	ext := startExtension(t)

	send := func(t *testing.T, model, in string, headers ...map[string]string) (sent claudetest.Request, losses []string) {
		t.Helper()
		req := llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(in)}}
		if len(headers) > 0 {
			req.Native.Headers = headers[0]
		}
		evs := events(t, ext.Generate(context.Background(), account, req))
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Fatalf("call ended with %+v, want a finished reply", last)
		}
		for _, ev := range evs {
			if ev.Type == llm.EventResponseStart && ev.Response != nil && ev.Response.Translation != nil {
				losses = lossPaths(ev.Response.Translation)
			}
		}
		reqs := srv.Requests()
		return reqs[len(reqs)-1], losses
	}
	check := func(t *testing.T, sent claudetest.Request, losses []string, want string, wantLosses []string) {
		t.Helper()
		if !jsonEqual(sent.Body, json.RawMessage(want)) {
			t.Errorf("upstream body:\n got %s\nwant %s", sent.Body, want)
		}
		if !slices.Equal(losses, wantLosses) {
			t.Errorf("losses %q, want %q", losses, wantLosses)
		}
	}

	t.Run("thinking signed by another provider is dropped", func(t *testing.T) {
		in := `{"model":"claude-opus-4-6","max_tokens":100,"cache_control":{"type":"ephemeral"},"thinking":{"type":"adaptive"},"messages":[` +
			`{"role":"user","content":"a"},` +
			`{"role":"assistant","content":[{"type":"thinking","thinking":"codex","signature":"gAAAAABpZ2V4"},{"type":"text","text":"b"}]},` +
			`{"role":"user","content":"c"},` +
			`{"role":"assistant","content":[{"type":"thinking","thinking":"claude","signature":"CAISBAoCEAE="},{"type":"thinking","thinking":"gemini","signature":"CiQBjz1rX0ab"},{"type":"text","text":"d"}]},` +
			`{"role":"user","content":"e"}]}`
		want := `{"model":"claude-opus-4-6","max_tokens":100,"cache_control":{"type":"ephemeral"},"thinking":{"type":"adaptive"},"messages":[` +
			`{"role":"user","content":"a"},` +
			`{"role":"assistant","content":[{"type":"text","text":"b"}]},` +
			`{"role":"user","content":"c"},` +
			`{"role":"assistant","content":[{"type":"thinking","thinking":"claude","signature":"CAISBAoCEAE="},{"type":"text","text":"d"}]},` +
			`{"role":"user","content":"e"}]}`
		sent, losses := send(t, "claude-opus-4-6", in)
		check(t, sent, losses, want, []string{"dropped messages[1].content[0]", "dropped messages[3].content[1]"})
	})

	t.Run("more than 4 breakpoints keep the last tool, last system block and messages", func(t *testing.T) {
		in := `{"model":"claude-opus-4-6","max_tokens":100,` +
			`"tools":[{"name":"t1","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}},{"name":"t2","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}}],` +
			`"system":[{"type":"text","text":"s1","cache_control":{"type":"ephemeral"}},{"type":"text","text":"s2","cache_control":{"type":"ephemeral"}}],` +
			`"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}}]},` +
			`{"role":"assistant","content":"b"},` +
			`{"role":"user","content":[{"type":"text","text":"c","cache_control":{"type":"ephemeral"}}]}]}`
		want := `{"model":"claude-opus-4-6","max_tokens":100,` +
			`"tools":[{"name":"t1","input_schema":{"type":"object"}},{"name":"t2","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral"}}],` +
			`"system":[{"type":"text","text":"s1"},{"type":"text","text":"s2","cache_control":{"type":"ephemeral"}}],` +
			`"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}}]},` +
			`{"role":"assistant","content":"b"},` +
			`{"role":"user","content":[{"type":"text","text":"c","cache_control":{"type":"ephemeral"}}]}]}`
		sent, losses := send(t, "claude-opus-4-6", in)
		check(t, sent, losses, want, []string{"approximated system[0].cache_control", "approximated tools[0].cache_control"})
	})

	t.Run("a 1h breakpoint after a 5m one is sent as 5m", func(t *testing.T) {
		in := `{"model":"claude-opus-4-6","max_tokens":100,` +
			`"tools":[{"name":"t1","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"1h"}}],` +
			`"system":[{"type":"text","text":"s1","cache_control":{"type":"ephemeral"}}],` +
			`"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`
		want := `{"model":"claude-opus-4-6","max_tokens":100,` +
			`"tools":[{"name":"t1","input_schema":{"type":"object"},"cache_control":{"type":"ephemeral","ttl":"1h"}}],` +
			`"system":[{"type":"text","text":"s1","cache_control":{"type":"ephemeral"}}],` +
			`"messages":[{"role":"user","content":[{"type":"text","text":"a","cache_control":{"type":"ephemeral"}}]}]}`
		sent, losses := send(t, "claude-opus-4-6", in)
		check(t, sent, losses, want, []string{"approximated messages[0].content[0].cache_control.ttl"})
		if beta := sent.Header.Get("Anthropic-Beta"); beta != extendedCacheTTLBeta {
			t.Errorf("Anthropic-Beta = %q, want %q for the 1h tool breakpoint", beta, extendedCacheTTLBeta)
		}
	})

	t.Run("a body with no breakpoints gets the account's", func(t *testing.T) {
		in := `{"model":"claude-opus-4-6","max_tokens":100,"system":"Be brief.","messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":"c"}]}`
		want := `{"model":"claude-opus-4-6","max_tokens":100,"system":[{"type":"text","text":"Be brief.","cache_control":{"type":"ephemeral","ttl":"1h"}}],` +
			`"messages":[{"role":"user","content":"a"},{"role":"assistant","content":"b"},{"role":"user","content":[{"type":"text","text":"c","cache_control":{"type":"ephemeral","ttl":"1h"}}]}]}`
		sent, losses := send(t, "claude-opus-4-6", in)
		check(t, sent, losses, want, nil)
		if beta := sent.Header.Get("Anthropic-Beta"); beta != extendedCacheTTLBeta {
			t.Errorf("Anthropic-Beta = %q, want %q", beta, extendedCacheTTLBeta)
		}
	})

	t.Run("a body with any breakpoint gets none added", func(t *testing.T) {
		for _, in := range []string{
			`{"model":"claude-opus-4-6","max_tokens":100,"cache_control":{"type":"ephemeral"},"system":"Be brief.","messages":[{"role":"user","content":"a"}]}`,
			`{"model":"claude-opus-4-6","max_tokens":100,"system":"Be brief.","messages":[{"role":"user","content":"q"},{"role":"assistant","content":[{"type":"tool_use","id":"x","name":"t","input":{}}]},{"role":"user","content":[{"type":"tool_result","tool_use_id":"x","content":[{"type":"text","text":"r","cache_control":{"type":"ephemeral"}}]},{"type":"text","text":"a"}]}]}`,
		} {
			sent, losses := send(t, "claude-opus-4-6", in)
			check(t, sent, losses, in, nil)
		}
	})

	t.Run("a Claude Code client with no breakpoints gets none added", func(t *testing.T) {
		in := `{"model":"claude-opus-4-6","max_tokens":100,"system":"Be brief.","messages":[{"role":"user","content":"a"}]}`
		sent, losses := send(t, "claude-opus-4-6", in, map[string]string{"x-app": "cli", "user-agent": "claude-cli/2.1.0 (external, cli)", "anthropic-beta": "claude-code-20250219"})
		check(t, sent, losses, in, nil)
	})

	t.Run("sampling the model refuses is dropped", func(t *testing.T) {
		in := `{"model":"claude-opus-4-7","max_tokens":100,"cache_control":{"type":"ephemeral"},"temperature":0.5,"top_p":0.9,"messages":[{"role":"user","content":"a"}]}`
		want := `{"model":"claude-opus-4-7","max_tokens":100,"cache_control":{"type":"ephemeral"},"messages":[{"role":"user","content":"a"}]}`
		sent, losses := send(t, "claude-opus-4-7", in)
		check(t, sent, losses, want, []string{"dropped temperature", "dropped top_p"})
	})
}
