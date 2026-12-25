package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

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
		"base_url": "Service address, such as https://openrouter.ai/api/v1 or http://localhost:11434",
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

func TestAPIKeyLoginFindsTheVersionTheAddressLeavesOut(t *testing.T) {
	serve := func(root http.HandlerFunc, versioned string) *httptest.Server {
		mux := http.NewServeMux()
		mux.HandleFunc("/", root)
		mux.HandleFunc(versioned+"/models", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[]}`)
		})
		return httptest.NewServer(mux)
	}
	page := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<html></html>")
	}
	for name, c := range map[string]struct {
		root http.HandlerFunc
		wire string
		at   string
		want string
	}{
		"nothing at the root":   {http.NotFound, "chat", "/v1", "/v1"},
		"a web page there":      {page, "chat", "/v1", "/v1"},
		"gemini":                {http.NotFound, "gemini", "/v1beta", "/v1beta"},
		"nothing at either":     {http.NotFound, "chat", "/v9", ""},
		"a list with no /v1":    {func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, `{}`) }, "chat", "/v1", ""},
		"a key refused at root": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }, "chat", "/v1", "refused"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := serve(c.root, c.at)
			defer srv.Close()
			call := apiKeyCall(srv.URL, "made-up-login-key")
			call.Input["wire_api"] = c.wire
			grant, err := login(context.Background(), call, nil)
			if c.want == "refused" {
				if err == nil {
					t.Fatal("a refused key signed in")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				BaseURL string `json:"base_url"`
			}
			if err := json.Unmarshal(grant.Settings, &got); err != nil || got.BaseURL != srv.URL+c.want {
				t.Errorf("base_url %q, want %q", got.BaseURL, srv.URL+c.want)
			}
		})
	}
}

func TestServiceName(t *testing.T) {
	for address, want := range map[string]string{
		"https://openrouter.ai/api/v1":  "OpenRouter",
		"https://API.DeepSeek.com":      "DeepSeek",
		"http://localhost:11434/v1":     "Ollama",
		"http://[::1]:1234/v1":          "LM Studio",
		"http://192.168.1.4:11434/v1":   "192.168.1.4:11434",
		"https://llm.example.com:8443/": "llm.example.com:8443",
	} {
		u, err := url.Parse(address)
		if err != nil {
			t.Fatal(err)
		}
		if got := serviceName(u); got != want {
			t.Errorf("%s is named %q, want %q", address, got, want)
		}
	}
}
