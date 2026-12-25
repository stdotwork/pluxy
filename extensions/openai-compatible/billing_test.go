package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

const billingText = "x-anthropic-billing-header: cc_version=2.1.0; cc_entrypoint=cli;"

const claudeCodeBody = `{"model":"m","max_tokens":64,"system":[` +
	`{"type":"text","text":"  ` + billingText + `"},` +
	`{"type":"text","text":"You are a helpful assistant."}],` +
	`"messages":[{"role":"user","content":"hi"}]}`

const billingOnlyBody = `{"model":"m","max_tokens":64,"system":[` +
	`{"type":"text","text":"` + billingText + `"}],` +
	`"messages":[{"role":"user","content":"hi"}]}`

func claudeCodeRequest(t *testing.T, body string) llm.Request {
	t.Helper()
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Native = &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body)}
	return req
}

func TestBillingLineLeavesEveryWireBody(t *testing.T) {
	for _, wire := range []string{llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatGeminiGenerate, llm.FormatAnthropicMessages} {
		t.Run(wire, func(t *testing.T) {
			body, _, err := upstreamBody(claudeCodeRequest(t, claudeCodeBody), wire, settings{BaseURL: "https://example.test/v1"})
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(body), "billing-header") || strings.Contains(string(body), "cc_version") {
				t.Errorf("body keeps the billing line: %s", body)
			}
			if !strings.Contains(string(body), "You are a helpful assistant.") {
				t.Errorf("body lost the rest of the system text: %s", body)
			}
		})
	}
}

func TestBillingLineStaysOnAnthropicHost(t *testing.T) {
	for _, base := range []string{"https://api.anthropic.com/v1", "https://API.Anthropic.com/v1"} {
		body, _, err := upstreamBody(claudeCodeRequest(t, claudeCodeBody), llm.FormatAnthropicMessages, settings{BaseURL: base})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), billingText) {
			t.Errorf("%s: body lost the billing line: %s", base, body)
		}
	}
}

func TestBillingOnlySystemSendsNoSystem(t *testing.T) {
	for _, wire := range []string{llm.FormatOpenAIChat, llm.FormatOpenAIResponses, llm.FormatGeminiGenerate, llm.FormatAnthropicMessages} {
		t.Run(wire, func(t *testing.T) {
			body, _, err := upstreamBody(claudeCodeRequest(t, billingOnlyBody), wire, settings{BaseURL: "https://example.test/v1"})
			if err != nil {
				t.Fatal(err)
			}
			var top map[string]json.RawMessage
			if err := json.Unmarshal(body, &top); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"system", "instructions", "systemInstruction", "system_instruction"} {
				if _, ok := top[key]; ok {
					t.Errorf("body has %s: %s", key, body)
				}
			}
			if wire == llm.FormatOpenAIChat && strings.Contains(string(body), `"system"`) {
				t.Errorf("chat body has a system message: %s", body)
			}
			if strings.Contains(string(body), "billing-header") {
				t.Errorf("body keeps the billing line: %s", body)
			}
		})
	}
}

func TestBillingStringSystemIsRemoved(t *testing.T) {
	body := `{"model":"m","max_tokens":8,"system":"` + billingText + `","messages":[{"role":"user","content":"hi"}]}`
	for _, wire := range []string{llm.FormatOpenAIChat, llm.FormatAnthropicMessages} {
		out, _, err := upstreamBody(claudeCodeRequest(t, body), wire, settings{BaseURL: "https://example.test/v1"})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(out), "billing-header") || strings.Contains(string(out), `"system"`) {
			t.Errorf("%s: body = %s", wire, out)
		}
	}
}

func TestBillingKeepsOtherBlocksUntouched(t *testing.T) {
	body := `{"model":"m","max_tokens":8,"system":[{"type":"text","text":"a <b> & c","cache_control":{"type":"ephemeral"}}],"messages":[{"role":"user","content":"hi"}]}`
	out, _, err := upstreamBody(claudeCodeRequest(t, body), llm.FormatAnthropicMessages, settings{BaseURL: "https://example.test/v1"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != body {
		t.Errorf("body = %s, want the client's body unchanged", out)
	}
}

func TestCountTokensSendsBodyWithoutBillingLine(t *testing.T) {
	var got string
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = string(b)
		http.NotFound(w, r)
	})))
	t.Cleanup(srv.Close)
	call := sdk.Call{
		Account: protocol.Account{ID: "o", Settings: json.RawMessage(`{"base_url":"` + srv.URL + `","wire_api":"messages"}`),
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}},
		Request: claudeCodeRequest(t, claudeCodeBody),
	}
	_ = countTokens(context.Background(), call, nil)
	if got == "" || strings.Contains(got, "billing-header") || !strings.Contains(got, "You are a helpful assistant.") {
		t.Errorf("count body = %s", got)
	}
}

func TestBillingBlockRemovalKeepsTheRestOfTheBodyAsSent(t *testing.T) {
	rest := `"messages":[{"role":"user","content":"a <b> & é \"q\""}],"metadata":{"user_id":"u"}`
	cases := []struct{ name, body, want string }{
		{"blocks", `{"model":"m",  "system":[{"type":"text","text":"` + billingText + `"},{"type":"text","text":"keep"}],` + rest + `}`,
			`{"model":"m","system":[{"type":"text","text":"keep"}],` + rest + `}`},
		{"string", `{"model":"m","system":"` + billingText + `",` + rest + `}`, `{"model":"m",` + rest + `}`},
		{"string with a prompt", `{"model":"m","system":"` + billingText + `\n\nkeep <b>",` + rest + `}`, `{"model":"m","system":"keep <b>",` + rest + `}`},
		{"prompt on the same line", `{"model":"m","system":"` + billingText + ` keep",` + rest + `}`, `{"model":"m","system":"` + billingText + ` keep",` + rest + `}`},
		{"block with a prompt", `{"model":"m","system":[{"type":"text","text":"` + billingText + `\nkeep <b>","cache_control":{"type":"ephemeral"}}],` + rest + `}`,
			`{"model":"m","system":[{"type":"text","text":"keep <b>","cache_control":{"type":"ephemeral"}}],` + rest + `}`},
		{"escaped key", `{"model":"m","system":"` + billingText + `",` + rest + `}`, `{"model":"m",` + rest + `}`},
		{"repeated key", `{"system":"keep","model":"m","system":"` + billingText + `",` + rest + `}`, `{"model":"m",` + rest + `}`},
		{"no billing line", `{"model":"m",  "system":"keep",` + rest + `}`, `{"model":"m",  "system":"keep",` + rest + `}`},
		{"no system", `{"model":"m",` + rest + `}`, `{"model":"m",` + rest + `}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := withoutBillingBlock([]byte(c.body))
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}

func TestBillingBlockRemovalLeavesABodyThatIsNotAnObject(t *testing.T) {
	for _, body := range []string{`[1,2]`, `{"system":`, ``} {
		if _, err := withoutBillingBlock([]byte(body)); err == nil {
			t.Errorf("%q: no error", body)
		}
	}
	out, _, err := upstreamBody(llm.Request{Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(`[1,2]`)}},
		llm.FormatAnthropicMessages, settings{BaseURL: "https://example.test/v1"})
	if err != nil || string(out) != `[1,2]` {
		t.Errorf("body = %s, %v", out, err)
	}
}
