package main

import "testing"

func TestAPIKeyLoginBaseURLIsRequired(t *testing.T) {
	inputs := map[string]bool{}
	for _, in := range loginMethods[0].Inputs {
		inputs[in.Name] = in.Optional
	}
	if optional, ok := inputs["base_url"]; !ok || optional {
		t.Fatalf("base_url optional = %v (present %v), want present and required", optional, ok)
	}
	if optional, ok := inputs["api_key"]; !ok || !optional {
		t.Fatalf("api_key optional = %v (present %v), want present and optional", optional, ok)
	}
	if optional, ok := inputs["wire_api"]; !ok || !optional {
		t.Fatalf("wire_api optional = %v (present %v), want present and optional", optional, ok)
	}
	if optional, ok := inputs["quota"]; !ok || !optional {
		t.Fatalf("quota optional = %v (present %v), want present and optional", optional, ok)
	}
}

func TestAPIKeyLoginFieldLabels(t *testing.T) {
	want := map[string]string{
		"base_url": "Service address (the API URL, including /v1 for most services, or /v1beta for gemini)",
		"api_key":  "API key. Leave blank for a local server that needs no key (Ollama, LM Studio, vLLM, llama.cpp).",
		"wire_api": "How pluxy talks to it. Leave blank for most services (uses chat). Other values: responses, messages, gemini.",
		"quota":    "How pluxy checks your remaining balance. Leave blank for most services (detected from the address). Values: openrouter, deepseek, moonshot, siliconflow, none.",
	}
	got := map[string]string{}
	for _, in := range loginMethods[0].Inputs {
		got[in.Name] = in.Label
	}
	for name, wantLabel := range want {
		if got[name] != wantLabel {
			t.Errorf("input %q label = %q, want %q", name, got[name], wantLabel)
		}
	}
}
