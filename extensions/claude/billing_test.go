package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeBillingLineReachesAnthropic(t *testing.T) {
	const line = "x-anthropic-billing-header: cc_version=2.1.354.aaa; cc_entrypoint=cli;"
	in := `{"model":"claude-test","max_tokens":64,"system":[{"type":"text","text":"` + line + `"},{"type":"text","text":"Be brief."}],"messages":[{"role":"user","content":"hi"}]}`
	body, tr, err := buildBody(llm.Request{Model: "claude-test", Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: []byte(in)}})
	if err != nil {
		t.Fatal(err)
	}
	if !tr.Passthrough || !strings.Contains(string(body), line) {
		t.Errorf("passthrough = %v, body = %s", tr.Passthrough, body)
	}
}
