package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeCodeBillingLineIsNotSent(t *testing.T) {
	const line = "x-anthropic-billing-header: cc_version="
	systems := map[string]func(version string) string{
		"blocks": func(version string) string {
			return `[{"type":"text","text":"` + line + version + `; cc_entrypoint=cli;"},{"type":"text","text":"You are a helpful assistant."}]`
		},
		"string": func(version string) string {
			return `"` + line + version + `; cc_entrypoint=cli;\n\nYou are a helpful assistant."`
		},
	}
	build := func(t *testing.T, system string) string {
		t.Helper()
		body := `{"model":"m","max_tokens":64,"system":` + system + `,"messages":[{"role":"user","content":"x-anthropic-billing-header: is the user's own text"}]}`
		req, err := anthropicmessages.ParseRequest([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Native = &llm.Native{Format: llm.FormatAnthropicMessages, Body: []byte(body)}
		out, err := buildRequest(req, "acct", settings{}, account{}, false)
		if err != nil {
			t.Fatal(err)
		}
		return string(out.body)
	}
	for name, system := range systems {
		t.Run(name, func(t *testing.T) {
			first, second := build(t, system("2.1.354.aaa")), build(t, system("2.1.354.bbb"))
			if strings.Contains(first, "cc_version") {
				t.Errorf("the request keeps the billing line: %s", first)
			}
			if first != second {
				t.Errorf("two conversations' requests differ:\n%s\n%s", first, second)
			}
			for _, text := range []string{"You are a helpful assistant.", "x-anthropic-billing-header: is the user's own text"} {
				if !strings.Contains(first, text) {
					t.Errorf("the request lost %q: %s", text, first)
				}
			}
		})
	}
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
