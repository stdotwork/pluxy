package main

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeOnASubscriptionGetsTheHourCacheItAsksAnthropicFor(t *testing.T) {
	claudeCode := map[string]string{"x-app": "cli", "user-agent": "claude-cli/2.1.358 (external, cli)", "anthropic-beta": "claude-code-20250219"}
	subagent := map[string]string{"x-claude-code-agent-id": "a1"}
	for k, v := range claudeCode {
		subagent[k] = v
	}
	const body = `{"model":"claude-opus-5-5","max_tokens":64,"system":[{"type":"text","text":"s","cache_control":{"type":"ephemeral"}}],` +
		`"messages":[{"role":"user","content":[{"type":"text","text":"say \"cache_control\"","cache_control":{"type":"ephemeral"}}]}]}`
	mixed := strings.Replace(body, `{"type":"ephemeral"}`, `{"type":"ephemeral","ttl":"5m"}`, 1)
	for name, c := range map[string]struct {
		body     string
		headers  map[string]string
		settings string
		plan     bool
		hours    int
	}{
		"a subscription":                        {body, claudeCode, `{}`, true, 2},
		"cache_ttl 1h":                          {body, claudeCode, `{"cache_ttl":"1h"}`, true, 2},
		"cache_ttl 5m":                          {body, claudeCode, `{"cache_ttl":"5m"}`, true, 0},
		"an API key or extra usage":             {body, claudeCode, `{}`, false, 0},
		"a subagent":                            {body, subagent, `{}`, true, 0},
		"another client":                        {body, map[string]string{"user-agent": "opencode/1"}, `{}`, true, 0},
		"a client that names the time itself":   {mixed, claudeCode, `{}`, true, 0},
		"Claude Code with no breakpoint at all": {`{"model":"claude-opus-5-5","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`, claudeCode, `{}`, true, 0},
	} {
		s, err := readSettings([]byte(c.settings))
		if err != nil {
			t.Fatal(err)
		}
		s.hourForClaudeCode = s.hourForClaudeCode && c.plan
		req := llm.Request{Model: "claude-opus-5-5", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: []byte(c.body), Headers: c.headers}}
		sent, _, err := buildBodyFor(req, s, serviceOptions(anthropicmessages.EncodeOptions{}, req, s.BaseURL))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := strings.Count(string(sent), `"ttl":"1h"`); got != c.hours {
			t.Errorf("%s: %d breakpoints of an hour, want %d: %s", name, got, c.hours, sent)
		}
	}
}

func TestExtraUsageIsNotedPerAccount(t *testing.T) {
	inUse := http.Header{hUnifiedStatus: {"allowed"}, hOverageInUse: {"true"}}
	onExtraUsage.note("extra-a", inUse)
	onExtraUsage.note("extra-a", http.Header{})
	if !onExtraUsage.is("extra-a") || onExtraUsage.is("extra-b") {
		t.Error("extra usage is noted for the wrong account, or forgotten by a reply that does not mention limits")
	}
	onExtraUsage.note("extra-a", http.Header{hUnifiedStatus: {"allowed"}})
	if onExtraUsage.is("extra-a") {
		t.Error("the account is still on extra usage after a reply within its plan")
	}
}

func TestClaudeCodeHourCacheFollowsOverageWithoutUnifiedStatus(t *testing.T) {
	srv := claudetest.New(t)
	ext := startExtension(t)
	account := subscriptionAccount(srv)
	req := claudeRequest("claude-test", `{"model":"claude-test","max_tokens":10,"messages":[{"role":"user","content":[{"type":"text","text":"hi","cache_control":{"type":"ephemeral"}}]}]}`)
	req.Native.Headers = map[string]string{"x-app": "cli", "user-agent": "claude-cli/2.1.358 (external, cli)", "anthropic-beta": "claude-code-20250219"}
	for i, step := range []struct {
		reply    map[string]string
		wantHour bool
	}{
		{map[string]string{hOverageInUse: "true"}, true},
		{nil, false},
		{map[string]string{hOverageInUse: "false"}, false},
		{nil, true},
	} {
		replying(srv, http.StatusOK, step.reply)
		evs := events(t, ext.Generate(context.Background(), account, req))
		if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
			t.Fatalf("request %d failed: %+v", i+1, last.Error)
		}
		if got := strings.Contains(string(srv.Requests()[i].Body), `"ttl":"1h"`); got != step.wantHour {
			t.Errorf("request %d: hour cache = %v, want %v", i+1, got, step.wantHour)
		}
	}
}
