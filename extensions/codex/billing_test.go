package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/internal/billingtest"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeBillingLineIsNotSent(t *testing.T) {
	billingtest.Check(t, func(req llm.Request) (string, error) {
		out, err := buildRequest(req, "acct", settings{}, account{}, false)
		if err != nil {
			return "", err
		}
		return string(out.body), nil
	})
}

func TestPromptJoinedToTheBillingLineIsKept(t *testing.T) {
	const system = "x-anthropic-billing-header: cc_version=2.1.354.aaa; cc_entrypoint=cli; You are a helpful assistant."
	body := `{"model":"m","max_tokens":64,"system":"` + system + `","messages":[{"role":"user","content":"hi"}]}`
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Native = &llm.Native{Format: llm.FormatAnthropicMessages, Body: []byte(body)}
	out, err := buildRequest(req, "acct", settings{}, account{}, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out.body), system) {
		t.Errorf("the request lost part of the prompt: %s", out.body)
	}
}
