package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const keyedBody = `{"model":"gpt-6.1-sol","input":"hi","temperature":0.2,"top_p":0.9,"store":true,"previous_response_id":"resp_prev",` +
	`"metadata":{"k":"v"},"user":"u1","truncation":"auto","safety_identifier":"s1","prompt_cache_retention":"24h",` +
	`"include":["message.output_text.logprobs"],"service_tier":"flex","stream_options":{"include_obfuscation":false},"instructions":"be brief"}`

func sentThroughTheExtension(t *testing.T, cred func(*codextest.Server) *protocol.Credential, req llm.Request) codextest.Request {
	t.Helper()
	srv := codextest.New(t)
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	s := ext.Generate(context.Background(), testAccount(srv, cred(srv)), req)
	defer s.Close()
	for {
		ev := s.Next()
		if ev.Type == llm.EventError {
			t.Fatalf("the call failed: %+v", ev.Error)
		}
		if ev.Terminal() {
			break
		}
	}
	all := srv.Requests()
	if len(all) != 1 || !strings.HasSuffix(all[0].Path, "/responses") {
		t.Fatalf("%d requests reached the upstream, want one to /responses: %+v", len(all), all)
	}
	t.Logf("upstream body: %s", compactJSON(all[0].Body))
	return all[0]
}

func compactJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestAnAPIKeyAccountSendsTheResponsesRequestAsTheClientAsked(t *testing.T) {
	r := sentThroughTheExtension(t, apiKeyCred, responsesReq("gpt-6.1-sol", keyedBody, nil))
	for k, want := range map[string]string{
		"temperature":            "0.2",
		"top_p":                  "0.9",
		"store":                  "true",
		"previous_response_id":   `"resp_prev"`,
		"metadata":               `{"k":"v"}`,
		"user":                   `"u1"`,
		"truncation":             `"auto"`,
		"safety_identifier":      `"s1"`,
		"prompt_cache_retention": `"24h"`,
		"include":                `["message.output_text.logprobs"]`,
		"service_tier":           `"flex"`,
		"stream_options":         `{"include_obfuscation":false}`,
		"instructions":           `"be brief"`,
		"input":                  `"hi"`,
		"stream":                 "true",
	} {
		if got := compactJSON(r.Body[k]); got != want {
			t.Errorf("%s reached the upstream as %s, want %s", k, got, want)
		}
	}
	if tools, ok := r.Body["tools"]; ok {
		t.Errorf("tools reached the upstream as %v, want none: the client declared none", tools)
	}
}

func TestAnAPIKeyAccountSendsNothingElseWhenTheClientSentLittle(t *testing.T) {
	r := sentThroughTheExtension(t, apiKeyCred, responsesReq("gpt-6.1-sol", `{"model":"gpt-6.1-sol","input":"hi"}`, nil))
	for _, k := range []string{"store", "include", "instructions", "tools", "parallel_tool_calls", "reasoning", "temperature", "service_tier", "stream_options"} {
		if v, ok := r.Body[k]; ok {
			t.Errorf("%s = %v reached the upstream, but the client sent none", k, v)
		}
	}
}

func TestASubscriptionAccountRefusesToContinueAStoredResponse(t *testing.T) {
	srv := codextest.New(t)
	ext, err := host.Start(conformance.BuildExtension(t, "pluxy-extension.json", "."), host.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	s := ext.Generate(context.Background(), testAccount(srv, subscription(srv.IssueToken("text"), "")), responsesReq("gpt-6.1-sol", keyedBody, nil))
	defer s.Close()
	ev := s.Next()
	if e := ev.Error; ev.Type != llm.EventError || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || !e.Retryable || e.ProviderCode != "previous_response_not_found" {
		t.Fatalf("a ChatGPT account continuing resp_prev answered %+v, want a retryable credential refusal", ev)
	}
	if all := srv.Requests(); len(all) != 0 {
		t.Errorf("%d requests reached the ChatGPT backend, want none: it would answer without the earlier turns", len(all))
	}
}

func TestASubscriptionAccountKeepsTheChatGPTShaping(t *testing.T) {
	body := strings.Replace(keyedBody, `"previous_response_id":"resp_prev",`, "", 1)
	r := sentThroughTheExtension(t, func(srv *codextest.Server) *protocol.Credential { return subscription(srv.IssueToken("text"), "") },
		responsesReq("gpt-6.1-sol", body, nil))
	for _, k := range []string{"temperature", "top_p", "metadata", "user", "truncation", "safety_identifier", "prompt_cache_retention", "stream_options"} {
		if v, ok := r.Body[k]; ok {
			t.Errorf("%s = %v reached the ChatGPT backend, want it removed", k, v)
		}
	}
	if got := compactJSON(r.Body["store"]); got != "false" {
		t.Errorf("store = %s, want false", got)
	}
	if got := compactJSON(r.Body["include"]); got != `["reasoning.encrypted_content"]` {
		t.Errorf("include = %s, want only the encrypted reasoning", got)
	}
	if got := compactJSON(r.Body["tools"]); got != `[{"output_format":"png","type":"image_generation"}]` {
		t.Errorf("tools = %s, want the image generation tool added", got)
	}
}

func TestATranslatedRequestToAnAPIKeyKeepsTheClientsSamplingAndStaysStateless(t *testing.T) {
	temperature := 0.2
	req := messagesReq("gpt-6.1-sol", `{"model":"gpt-6.1-sol","max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`, nil, nil)
	req.Options.Temperature = &temperature
	_, m := shapeWith(t, req, settings{BaseURL: "https://api.openai.com/v1"}, account{})
	if got := field(m, "temperature"); got != "0.2" {
		t.Errorf("temperature = %s, want 0.2", got)
	}
	if got := field(m, "store"); got != "false" {
		t.Errorf("store = %s, want false: a Messages client has no way to ask a stored response", got)
	}
	if got := field(m, "include"); !strings.Contains(got, "reasoning.encrypted_content") {
		t.Errorf("include = %s, want the encrypted reasoning, which a stateless request needs to carry it", got)
	}
	if tools := toolTypes(t, m); len(tools) != 0 {
		t.Errorf("tools = %v, want none", tools)
	}
	_, m = shapeWith(t, req, settings{BaseURL: "https://chatgpt.com/backend-api/codex"}, account{subscription: true})
	if got := field(m, "temperature"); got != "<absent>" {
		t.Errorf("subscription: temperature = %s, want it removed", got)
	}
}

func TestAnAPIKeyAccountKeepsTheConversationAsSent(t *testing.T) {
	body := `{"model":"gpt-6.1-sol","input":[{"role":"system","content":"s"},{"role":"user","content":"go"},` +
		`{"type":"item_reference","id":"msg_stored"},{"type":"function_call","call_id":"c1","name":"f","arguments":""}]}`
	ur, m := shapeWith(t, responsesReq("gpt-6.1-sol", body, nil), settings{}, account{})
	items := inputOf(t, m)
	if got := strings.Join(typesOf(items), ","); got != "message,message,item_reference,function_call" {
		t.Errorf("input types %s, want the four items as sent, with no output added for the call", got)
	}
	if items[0]["role"] != "system" || items[3]["arguments"] != "" {
		t.Errorf("input[0] role %v, input[3] arguments %q, want both as sent", items[0]["role"], items[3]["arguments"])
	}
	if len(ur.tr.Losses) != 0 {
		t.Errorf("losses %+v, want none", ur.tr.Losses)
	}
	_, m = shapeWith(t, responsesReq("gpt-6.1-sol", `{"model":"gpt-6.1-sol","input":"hi"}`, nil), settings{}, account{})
	if got := field(m, "input"); got != `"hi"` {
		t.Errorf("input = %s, want the text as sent", got)
	}
	if got := field(m, "prompt_cache_key"); got == "<absent>" {
		t.Error("prompt_cache_key absent for a text input, want the derived key as for a list")
	}
}

func TestEveryLoginMethodDeclaresWhetherItAddsASubscriptionOrAKey(t *testing.T) {
	want := map[string]string{
		"browser": protocol.AccessSubscription, "device": protocol.AccessSubscription, "siwc": protocol.AccessSubscription,
		"api_key": protocol.AccessKey, cliFileMethod: protocol.AccessSubscription,
	}
	got := map[string]string{}
	for _, m := range loginMethods {
		got[m.Method] = m.Access
	}
	if len(got) != len(want) {
		t.Fatalf("login methods %v, want %v", got, want)
	}
	for method, access := range want {
		if got[method] != access {
			t.Errorf("method %s declares access %q, want %q", method, got[method], access)
		}
	}
}
