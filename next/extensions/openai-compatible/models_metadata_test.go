package main

import (
	"context"
	"encoding/json"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestListModelsKeepsHostMetadata(t *testing.T) {
	var body, query string
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query = r.URL.RawQuery
		io.WriteString(w, body)
	})))
	defer srv.Close()
	call := func() *protocol.ModelList {
		t.Helper()
		s, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/v1"})
		list, err := listModels(context.Background(), sdk.ModelsCall{ID: "1", Account: protocol.Account{ID: "a", Settings: s,
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}}})
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	byID := func(list *protocol.ModelList, id string) protocol.Model {
		t.Helper()
		for _, m := range list.Models {
			if m.ID == id {
				return m
			}
		}
		t.Fatalf("no model %q in %+v", id, list.Models)
		return protocol.Model{}
	}

	body = `{"data":[
		{"id":"anthropic/claude-x","name":"Anthropic: Claude X","description":"A model","created":5,"context_length":200000,
		 "architecture":{"input_modalities":["text","image","file"],"output_modalities":["text"]},
		 "top_provider":{"context_length":180000,"max_completion_tokens":64000},
		 "supported_parameters":["tools","structured_outputs","reasoning","temperature"],"pricing":{"prompt":"0.1"}},
		{"id":"openai/embed","context_length":8192,"architecture":{"input_modalities":["Text"],"output_modalities":["embeddings"]},"supported_parameters":[],"top_provider":{"context_length":8192,"max_completion_tokens":null}},
		{"id":"openrouter/auto","context_length":null,"top_provider":{"context_length":null,"max_completion_tokens":null}}]}`
	or := call()
	if query != "" {
		t.Errorf("query for a local host = %q, want none", query)
	}
	got := byID(or, "anthropic/claude-x")
	want := protocol.Model{ID: "anthropic/claude-x", DisplayName: "Anthropic: Claude X", Description: "A model", Created: 5,
		ContextLength: 200000, MaxCompletionTokens: 64000,
		InputModalities: []string{"text", "image", "pdf"}, OutputModalities: []string{"text"},
		Capabilities: &protocol.ModelCapabilities{Tools: true, StructuredOutput: true, Vision: true, PDF: true, Reasoning: true}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("openrouter model = %+v, want %+v", got, want)
	}
	if got := byID(or, "openai/embed"); got.ContextLength != 8192 || got.MaxCompletionTokens != 0 || got.Capabilities != nil ||
		!slices.Equal(got.InputModalities, []string{"text"}) || !slices.Equal(got.OutputModalities, []string{"embeddings"}) {
		t.Errorf("embedding model = %+v", got)
	}
	if got := byID(or, "openrouter/auto"); !reflect.DeepEqual(got, protocol.Model{ID: "openrouter/auto"}) {
		t.Errorf("model with null limits = %+v, want the ID alone", got)
	}

	body = `{"data":[{"id":"deepseek-flash","owned_by":"deepseek","name":"DeepSeek-Flash","context_window":1048576,"max_output_tokens":393216,
		"input_modalities":["text","image"],"output_modalities":["text"],"effort":{"supported_levels":["low","high","max","bogus"],"default_level":"high"}}]}`
	got = byID(call(), "deepseek-flash")
	want = protocol.Model{ID: "deepseek-flash", DisplayName: "DeepSeek-Flash", OwnedBy: "deepseek", ContextLength: 1048576, MaxCompletionTokens: 393216,
		InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("deepseek model = %+v, want %+v", got, want)
	}

	body = `{"data":[{"id":"kimi-k3","owned_by":"moonshot","created":7,"context_length":262144,"supports_image_in":true,"supports_video_in":false,"supports_reasoning":true}]}`
	got = byID(call(), "kimi-k3")
	want = protocol.Model{ID: "kimi-k3", OwnedBy: "moonshot", Created: 7, ContextLength: 262144}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("moonshot model = %+v, want %+v", got, want)
	}

	body = `{"data":[{"id":"mistral-large","name":"mistral-large","max_context_length":131072,"capabilities":{"completion_chat":true,"function_calling":true,"vision":true,"reasoning":false}}]}`
	got = byID(call(), "mistral-large")
	want = protocol.Model{ID: "mistral-large", DisplayName: "mistral-large", ContextLength: 131072}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mistral model = %+v, want %+v", got, want)
	}

	body = `{"data":[{"id":"Qwen/Qwen3","max_model_len":40960,"root":"Qwen/Qwen3","permission":[]},
		{"id":"llama.gguf","architecture":{"input_modalities":["text"],"output_modalities":["text"]},"meta":{"n_ctx_train":131072,"n_vocab":128256}},
		{"id":"odd","created":"yesterday","context_length":"big"}]}`
	local := call()
	if got := byID(local, "Qwen/Qwen3"); got.ContextLength != 40960 || got.Capabilities != nil {
		t.Errorf("vllm model = %+v", got)
	}
	if got := byID(local, "llama.gguf"); got.ContextLength != 131072 || !slices.Equal(got.InputModalities, []string{"text"}) {
		t.Errorf("llama.cpp model = %+v", got)
	}
	if got := byID(local, "odd"); !reflect.DeepEqual(got, protocol.Model{ID: "odd"}) {
		t.Errorf("model with mistyped fields = %+v, want the ID alone", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestListModelsAsksOpenRouterForAllModalities(t *testing.T) {
	var gotURL string
	saved := client
	client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotURL = r.URL.String()
		rec := httptest.NewRecorder()
		io.WriteString(rec, `{"data":[{"id":"x/image","architecture":{"input_modalities":["text"],"output_modalities":["image"]}}]}`)
		return rec.Result(), nil
	})}
	t.Cleanup(func() { client = saved })
	s, _ := json.Marshal(map[string]string{"base_url": "https://openrouter.ai/api/v1"})
	list, err := listModels(context.Background(), sdk.ModelsCall{ID: "1", Account: protocol.Account{ID: "a", Settings: s,
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}}})
	if err != nil {
		t.Fatal(err)
	}
	if gotURL != "https://openrouter.ai/api/v1/models?output_modalities=all" {
		t.Errorf("requested %q", gotURL)
	}
	if len(list.Models) != 1 || !slices.Equal(list.Models[0].OutputModalities, []string{"image"}) {
		t.Errorf("models = %+v", list.Models)
	}
}

func TestOpenRouterModelsQuery(t *testing.T) {
	for base, want := range map[string]string{
		"https://openrouter.ai/api/v1":       "output_modalities=all",
		"https://openrouter.ai:443/api/v1/":  "output_modalities=all",
		"https://api.openai.com/v1":          "",
		"https://evil.example/openrouter.ai": "",
		"http://127.0.0.1:8000/v1":           "",
		"::bad":                              "",
	} {
		if got := openRouterModelsQuery(base); got != want {
			t.Errorf("openRouterModelsQuery(%q) = %q, want %q", base, got, want)
		}
	}
}
