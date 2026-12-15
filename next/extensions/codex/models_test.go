package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

func idTokenWithPlan(plan string) string {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	return enc(map[string]string{"alg": "none"}) + "." + enc(map[string]any{
		"https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "acct", "chatgpt_plan_type": plan},
	}) + ".x"
}

func subscriptionWith(idToken string) *protocol.Credential {
	data, _ := json.Marshal(credentialData{IDToken: idToken})
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a", Data: data}
}

func closedCodexSettings(t *testing.T) json.RawMessage {
	t.Helper()
	s := httptest.NewServer(http.NotFoundHandler())
	baseURL := s.URL
	s.Close()
	raw, err := json.Marshal(map[string]string{"base_url": baseURL})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestListModels(t *testing.T) {
	closedSettings := closedCodexSettings(t)
	images := []string{"gpt-image-1.5", "gpt-image-2", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst"}
	free := append([]string{"codex-auto-review", "gpt-5.6-luna", "gpt-5.6-terra", "gpt-6-luna", "gpt-6.1-terra"}, images...)
	full := append([]string{"codex-auto-review", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra",
		"gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "gpt-6.1-terra"}, images...)
	apiKey := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}
	for _, tc := range []struct {
		name    string
		cred    *protocol.Credential
		ids     []string
		context int
	}{
		{"api key", apiKey, full, 921000},
		{"free", subscriptionWith(idTokenWithPlan("free")), free, 372000},
		{"plus", subscriptionWith(idTokenWithPlan("plus")), full, 372000},
		{"team", subscriptionWith(idTokenWithPlan("team")), full, 372000},
		{"business", subscriptionWith(idTokenWithPlan("business")), full, 372000},
		{"go", subscriptionWith(idTokenWithPlan("go")), full, 372000},
		{"pro", subscriptionWith(idTokenWithPlan("pro")), full, 921000},
		{"other plan", subscriptionWith(idTokenWithPlan("enterprise")), full, 921000},
		{"no plan in the ID token", subscriptionWith(idTokenWithPlan("")), free, 372000},
		{"ID token that does not parse", subscriptionWith("not-a-jwt"), free, 372000},
		{"no ID token", subscriptionWith(""), full, 921000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			list, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{Settings: closedSettings, Credential: tc.cred}})
			if err != nil {
				t.Fatal(err)
			}
			if list.From != protocol.ModelListFromExtension {
				t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromExtension)
			}
			if list.OwnedBy != "openai" {
				t.Errorf("owned_by %q, want openai", list.OwnedBy)
			}
			var ids []string
			for _, m := range list.Models {
				ids = append(ids, m.ID)
			}
			slices.Sort(ids)
			if !slices.Equal(ids, tc.ids) {
				t.Errorf("models %v, want %v", ids, tc.ids)
			}
			for _, m := range list.Models {
				if m.ID == "gpt-5.6-luna" && m.ContextLength != tc.context {
					t.Errorf("gpt-5.6-luna context_length %d, want %d", m.ContextLength, tc.context)
				}
			}
		})
	}

	list, _ := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{Settings: closedSettings, Credential: apiKey}})
	want := protocol.Model{
		ID: "gpt-6.1-terra", DisplayName: "GPT 6.1 Terra", Version: "gpt-6.0", Created: 1792972800, OwnedBy: "openai",
		Description:   "A fast, efficient model for visual reasoning, precise computer use, and clear, natural writing.",
		ContextLength: 500000, MaxCompletionTokens: 128000,
		InputModalities: []string{"text", "image"}, OutputModalities: []string{"text"},
	}
	for _, m := range list.Models {
		if m.ID == want.ID {
			if !reflect.DeepEqual(m, want) {
				t.Errorf("gpt-6.1-terra is %+v, want %+v", m, want)
			}
			return
		}
	}
	t.Error("gpt-6.1-terra is not listed")
}

func TestCodexClientVersionMatchesModelList(t *testing.T) {
	for _, tc := range []struct {
		name    string
		setting string
		want    string
	}{
		{name: "default", want: codexClientVersion},
		{name: "account setting", setting: "0.201.3-beta.1", want: "0.201.3-beta.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var clientVersion, userAgent string
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				clientVersion = r.URL.Query().Get("client_version")
				userAgent = r.Header.Get("User-Agent")
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"models":[{"slug":"gpt-test"}]}`)
			})))
			defer srv.Close()

			raw, err := json.Marshal(map[string]string{
				"base_url":             srv.URL,
				"codex_client_version": tc.setting,
			})
			if err != nil {
				t.Fatal(err)
			}
			cred := subscriptionWith(idTokenWithPlan("plus"))
			if _, err := listModels(context.Background(), sdk.ModelsCall{
				Account: protocol.Account{Settings: raw, Credential: cred},
			}); err != nil {
				t.Fatal(err)
			}

			if clientVersion != tc.want {
				t.Errorf("client_version = %q, want %q", clientVersion, tc.want)
			}
			if !strings.HasPrefix(userAgent, "codex-tui/"+tc.want+" (") ||
				!strings.Contains(userAgent, "(codex-tui; "+tc.want+")") {
				t.Errorf("User-Agent = %q, want codex-tui/%s", userAgent, tc.want)
			}
		})
	}
}

func TestListModelsSubscriptionLive(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/backend-api/codex/models" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		if got := r.URL.Query().Get("client_version"); got != codexClientVersion {
			t.Errorf("client_version = %q, want %s", got, codexClientVersion)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer live-tok" {
			t.Errorf("Authorization = %q, want Bearer live-tok", got)
		}
		if got := r.Header.Get("Chatgpt-Account-Id"); got != "acct" {
			t.Errorf("Chatgpt-Account-Id = %q, want acct", got)
		}
		if got := r.Header.Get("Originator"); got != codexOriginator {
			t.Errorf("Originator = %q, want %q", got, codexOriginator)
		}
		if !strings.HasPrefix(r.Header.Get("User-Agent"), "codex-tui/") {
			t.Errorf("User-Agent = %q, want codex-tui/...", r.Header.Get("User-Agent"))
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{
			"models": [
				{
					"slug": "gpt-6.1-sol",
					"display_name": "GPT-6.1-Sol",
					"description": "Latest workhorse model",
					"context_window": 500000,
					"input_modalities": ["text", "image"],
					"available_in_plans": ["plus", "pro", "team"]
				},
				{
					"slug": "codex-live-preview",
					"display_name": "Codex Live Preview",
					"description": "Brand new preview model",
					"context_window": 272000,
					"input_modalities": ["text"],
					"available_in_plans": ["plus", "pro"]
				},
				{
					"slug": "codex-pro-only",
					"display_name": "Codex Pro Only",
					"context_window": 1000000,
					"input_modalities": ["text"],
					"available_in_plans": ["pro"]
				}
			]
		}`)
	})))
	defer srv.Close()

	settings, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/backend-api/codex"})
	cred := subscriptionWith(idTokenWithPlan("plus"))
	cred.AccessToken = "live-tok"
	list, err := listModels(context.Background(), sdk.ModelsCall{
		Account: protocol.Account{ID: "sub", Settings: settings, Credential: cred},
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
	if list.From != protocol.ModelListFromAccount {
		t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromAccount)
	}
	if list.OwnedBy != "openai" {
		t.Errorf("owned_by = %q, want openai", list.OwnedBy)
	}

	byID := map[string]protocol.Model{}
	for _, m := range list.Models {
		byID[m.ID] = m
	}
	if _, ok := byID["codex-pro-only"]; ok {
		t.Errorf("codex-pro-only included for plus plan")
	}
	m, ok := byID["codex-live-preview"]
	if !ok {
		t.Fatalf("codex-live-preview missing from %v", list.Models)
	}
	if m.DisplayName != "Codex Live Preview" || m.Description != "Brand new preview model" ||
		m.ContextLength != 272000 || m.OwnedBy != "openai" || !slices.Equal(m.InputModalities, []string{"text"}) {
		t.Errorf("codex-live-preview = %+v", m)
	}
	for _, im := range imageModels {
		if _, ok := byID[im.ID]; !ok {
			t.Errorf("missing image model %s", im.ID)
		}
	}
	if m.Native == nil || m.Native.Format != protocol.NativeModelsCodex || !m.Native.Valid() {
		t.Fatalf("codex-live-preview native = %+v, want its entry in %s", m.Native, protocol.NativeModelsCodex)
	}
	var entry struct {
		Slug          string `json:"slug"`
		Description   string `json:"description"`
		ContextWindow int    `json:"context_window"`
	}
	if err := json.Unmarshal(m.Native.Entry, &entry); err != nil || entry.Slug != "codex-live-preview" || entry.Description != "Brand new preview model" || entry.ContextWindow != 272000 {
		t.Errorf("native entry = %s (%v), want the account's entry as it came", m.Native.Entry, err)
	}
	if im := byID[imageModels[0].ID]; im.Native != nil {
		t.Errorf("image model %s has a native entry %+v; the account's list holds none", im.ID, im.Native)
	}
}

func TestListModelsFallbackOnFailure(t *testing.T) {
	plusIDs := append([]string{"codex-auto-review", "gpt-5.6-luna", "gpt-5.6-sol", "gpt-5.6-terra", "gpt-6-astra",
		"gpt-6-luna", "gpt-6-sol", "gpt-6.1-sol", "gpt-6.1-terra"},
		"gpt-image-1.5", "gpt-image-2", "gpt-image-2.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst")

	cases := []struct {
		name    string
		timeout time.Duration
		handler http.HandlerFunc
	}{
		{
			name: "http_401",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
			},
		},
		{
			name: "http_500",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
		},
		{
			name: "malformed_json",
			handler: func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"models": [broken`)
			},
		},
		{
			name: "empty_list",
			handler: func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"models": []}`)
			},
		},
		{
			name: "all_filtered_by_plan",
			handler: func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, `{"models": [{"slug":"pro-only","available_in_plans":["pro"]}]}`)
			},
		},
		{
			name:    "timeout",
			timeout: 40 * time.Millisecond,
			handler: func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(wirecasetest.Handler(tc.handler))
			defer srv.Close()

			settings, _ := json.Marshal(map[string]string{"base_url": srv.URL})
			ctx := context.Background()
			if tc.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tc.timeout)
				defer cancel()
			}
			list, err := listModels(ctx, sdk.ModelsCall{
				Account: protocol.Account{
					ID:         "fail",
					Settings:   settings,
					Credential: subscriptionWith(idTokenWithPlan("plus")),
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if list.From != protocol.ModelListFromExtension {
				t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromExtension)
			}
			var ids []string
			for _, m := range list.Models {
				ids = append(ids, m.ID)
			}
			slices.Sort(ids)
			if !slices.Equal(ids, plusIDs) {
				t.Errorf("models = %v, want %v", ids, plusIDs)
			}
		})
	}

	t.Run("siwc_reply_without_a_catalog", func(t *testing.T) {
		var hits atomic.Int32
		srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			io.WriteString(w, `{"data":[{"id":"gpt-from-upstream"}]}`)
		})))
		defer srv.Close()

		settings, _ := json.Marshal(map[string]string{"base_url": srv.URL})
		list, err := listModels(context.Background(), sdk.ModelsCall{
			Account: protocol.Account{ID: "siwc", Settings: settings, Credential: siwcCred("a", "r")},
		})
		if err != nil {
			t.Fatal(err)
		}
		if hits.Load() != 1 {
			t.Errorf("a SIWC account read upstream %d times, want 1", hits.Load())
		}
		if list.From != protocol.ModelListFromExtension {
			t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromExtension)
		}
	})
}

func TestListModelsLiveKeepsBuiltinFields(t *testing.T) {
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"models": [
			{"slug": "gpt-6.1-sol", "display_name": "Live Sol", "context_window": 123000,
			 "input_modalities": ["text"], "available_in_plans": ["plus"]},
			{"slug": "codex-live-only", "context_window": 1000, "available_in_plans": ["plus"]}
		]}`)
	})))
	defer srv.Close()
	settings, _ := json.Marshal(map[string]string{"base_url": srv.URL})
	list, err := listModels(context.Background(), sdk.ModelsCall{
		Account: protocol.Account{ID: "sub", Settings: settings, Credential: subscriptionWith(idTokenWithPlan("plus"))},
	})
	if err != nil {
		t.Fatal(err)
	}
	if list.From != protocol.ModelListFromAccount {
		t.Fatalf("from = %q, want account", list.From)
	}
	byID := map[string]protocol.Model{}
	for _, m := range list.Models {
		byID[m.ID] = m
	}
	var want protocol.Model
	for _, m := range planModels["plus"] {
		if m.ID == "gpt-6.1-sol" {
			want = m
		}
	}
	got := byID["gpt-6.1-sol"]
	if want.ID == "" || want.MaxCompletionTokens == 0 || want.Created == 0 || want.Version == "" || len(want.OutputModalities) == 0 {
		t.Fatalf("built-in gpt-6.1-sol = %+v, want it to carry max_completion_tokens, created, version and output_modalities", want)
	}
	if got.MaxCompletionTokens != want.MaxCompletionTokens || got.Created != want.Created || got.Version != want.Version ||
		got.Description != want.Description || !slices.Equal(got.OutputModalities, want.OutputModalities) {
		t.Errorf("gpt-6.1-sol = %+v, want the missing fields of %+v", got, want)
	}
	if got.DisplayName != "Live Sol" || got.ContextLength != 123000 || !slices.Equal(got.InputModalities, []string{"text"}) {
		t.Errorf("gpt-6.1-sol = %+v, want the live display name, context and input modalities kept", got)
	}
	if only := byID["codex-live-only"]; only.MaxCompletionTokens != 0 || only.Created != 0 || only.Version != "" {
		t.Errorf("codex-live-only = %+v, want nothing filled in", only)
	}
}

const openAIModelList = `{"object":"list","data":[
	{"id":"gpt-6.1-sol","object":"model","created":1800000000,"owned_by":"system"},
	{"id":"gpt-6.2-sol","object":"model","created":1795000000,"owned_by":"system"},
	{"id":"gpt-6.2-sol","object":"model","created":1795000000,"owned_by":"system"},
	{"id":"gpt-5-codex","object":"model","created":1757527818,"owned_by":"system"},
	{"id":"gpt-5-pro","object":"model","created":1759000000,"owned_by":"system"},
	{"id":"gpt-4.1-mini-2025-04-14","object":"model","created":1744315746,"owned_by":"system"},
	{"id":"gpt-4o","object":"model","created":1715367049,"owned_by":"system"},
	{"id":"chatgpt-4o-latest","object":"model","created":1723515131,"owned_by":"system"},
	{"id":"gpt-3.5-turbo","object":"model","created":1677610602,"owned_by":"openai"},
	{"id":"o3-deep-research","object":"model","created":1749840121,"owned_by":"system"},
	{"id":"o4-mini","object":"model","created":1744225351,"owned_by":"system"},
	{"id":"computer-use-preview","object":"model","created":1734655677,"owned_by":"system"},
	{"id":"gpt-oss-120b","object":"model","created":1754000000,"owned_by":"system"},
	{"id":"gpt-daybreak-blue-latest","object":"model","created":1780000000,"owned_by":"system"},
	{"id":"ft:gpt-4o-mini-2024-07-18:acme::abc123","object":"model","created":1730000000,"owned_by":"acme"},
	{"id":"","object":"model","created":1,"owned_by":"system"},
	{"id":"text-embedding-3-large","object":"model","created":1705953180,"owned_by":"system"},
	{"id":"text-embedding-ada-002","object":"model","created":1671217299,"owned_by":"openai-internal"},
	{"id":"tts-1-hd","object":"model","created":1699046015,"owned_by":"system"},
	{"id":"gpt-4o-mini-tts","object":"model","created":1742403959,"owned_by":"system"},
	{"id":"whisper-1","object":"model","created":1677532384,"owned_by":"openai-internal"},
	{"id":"gpt-transcribe","object":"model","created":1780000000,"owned_by":"system"},
	{"id":"gpt-4o-transcribe-diarize","object":"model","created":1750798887,"owned_by":"system"},
	{"id":"omni-moderation-latest","object":"model","created":1731689265,"owned_by":"system"},
	{"id":"gpt-realtime-2.1-mini","object":"model","created":1785000000,"owned_by":"system"},
	{"id":"gpt-realtime-whisper","object":"model","created":1778000000,"owned_by":"system"},
	{"id":"gpt-live-1.1","object":"model","created":1788000000,"owned_by":"system"},
	{"id":"gpt-audio-1.5","object":"model","created":1770000000,"owned_by":"system"},
	{"id":"gpt-4o-mini-audio-preview","object":"model","created":1734387424,"owned_by":"system"},
	{"id":"gpt-4o-search-preview","object":"model","created":1741388720,"owned_by":"system"},
	{"id":"gpt-5-search-api","object":"model","created":1759000000,"owned_by":"system"},
	{"id":"babbage-002","object":"model","created":1692634615,"owned_by":"system"},
	{"id":"davinci-002","object":"model","created":1692634301,"owned_by":"system"},
	{"id":"gpt-3.5-turbo-instruct","object":"model","created":1692901427,"owned_by":"system"},
	{"id":"gpt-3.5-turbo-instruct-0914","object":"model","created":1694122472,"owned_by":"system"},
	{"id":"dall-e-3","object":"model","created":1698785189,"owned_by":"system"},
	{"id":"gpt-image-1-mini","object":"model","created":1758845821,"owned_by":"system"},
	{"id":"chatgpt-image-latest","object":"model","created":1765925279,"owned_by":"system"},
	{"id":"gpt-image-2","object":"model","created":1776000000,"owned_by":"system"},
	{"id":"sora-2-pro","object":"model","created":1759708663,"owned_by":"system"}
]}`

func listAPIKeyModels(t *testing.T, ctx context.Context, handler http.HandlerFunc) *protocol.ModelList {
	t.Helper()
	srv := httptest.NewServer(wirecasetest.Handler(handler))
	t.Cleanup(srv.Close)
	settings, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/v1/"})
	list, err := listModels(ctx, sdk.ModelsCall{Account: protocol.Account{
		ID: "key", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: logTestSecret},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func modelIDs(list *protocol.ModelList) []string {
	var ids []string
	for _, m := range list.Models {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestListModelsAPIKeyReadsTheKeysList(t *testing.T) {
	list := listAPIKeyModels(t, context.Background(), func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.RequestURI() != "/v1/models" {
			t.Errorf("%s %s, want GET /v1/models", r.Method, r.URL.RequestURI())
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+logTestSecret {
			t.Errorf("Authorization = %q", got)
		}
		io.WriteString(w, openAIModelList)
	})

	if list.From != protocol.ModelListFromAccount || list.OwnedBy != "openai" {
		t.Errorf("from = %q, owned_by = %q, want account and openai", list.From, list.OwnedBy)
	}
	want := []string{
		"gpt-6.1-sol", "gpt-6.2-sol", "gpt-5-codex", "gpt-5-pro", "gpt-4.1-mini-2025-04-14", "gpt-4o",
		"chatgpt-4o-latest", "gpt-3.5-turbo", "o3-deep-research", "o4-mini", "computer-use-preview",
		"gpt-oss-120b", "gpt-daybreak-blue-latest", "ft:gpt-4o-mini-2024-07-18:acme::abc123",
		"text-embedding-3-large", "text-embedding-ada-002", "tts-1-hd", "gpt-4o-mini-tts", "whisper-1",
		"gpt-transcribe", "gpt-4o-transcribe-diarize", "gpt-image-2",
		"gpt-image-1.5", "gpt-image-2.5-flare", "gpt-image-2.5-sunburst", "gpt-image-2.5",
	}
	if got := modelIDs(list); !slices.Equal(got, want) {
		t.Fatalf("models = %v, want %v", got, want)
	}

	known := planModels["pro"][slices.IndexFunc(planModels["pro"], func(m protocol.Model) bool { return m.ID == "gpt-6.1-sol" })]
	if known.DisplayName == "" || known.ContextLength == 0 || known.Created == 0 {
		t.Fatalf("the built-in gpt-6.1-sol is incomplete: %+v", known)
	}
	if got := list.Models[0]; !reflect.DeepEqual(got, known) {
		t.Errorf("gpt-6.1-sol = %+v, want the built-in entry %+v", got, known)
	}
	if got, want := list.Models[1], (protocol.Model{ID: "gpt-6.2-sol", OwnedBy: "openai", Created: 1795000000}); !reflect.DeepEqual(got, want) {
		t.Errorf("gpt-6.2-sol = %+v, want %+v", got, want)
	}
	image := list.Models[slices.Index(modelIDs(list), "gpt-image-2")]
	if image.DisplayName != "GPT Image 2" {
		t.Errorf("gpt-image-2 = %+v, want it filled from the built-in list", image)
	}
}

func TestListModelsAPIKeyCompatibleProvider(t *testing.T) {
	list := listAPIKeyModels(t, context.Background(), func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"data":[
			{"id":"deepseek-chat"},
			{"id":"meta-llama/Llama-3.3-70B-Instruct"},
			{"id":"qwen3:8b-instruct"},
			{"id":"nomic-embed-text"}
		]}`)
	})
	want := []string{"deepseek-chat", "meta-llama/Llama-3.3-70B-Instruct", "qwen3:8b-instruct", "nomic-embed-text"}
	for _, im := range imageModels {
		want = append(want, im.ID)
	}
	if got := modelIDs(list); !slices.Equal(got, want) {
		t.Errorf("models = %v, want %v", got, want)
	}
}

func TestListModelsAPIKeyDefaultsToOpenAI(t *testing.T) {
	var asked string
	previous := client
	client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		asked = r.URL.String()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"gpt-test"}]}`))}, nil
	})}
	t.Cleanup(func() { client = previous })

	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{
		ID: "key", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
	}}); err != nil {
		t.Fatal(err)
	}
	if asked != "https://api.openai.com/v1/models" {
		t.Errorf("asked %q, want https://api.openai.com/v1/models", asked)
	}
}

func TestListModelsAPIKeyFallsBackToTheBuiltinList(t *testing.T) {
	builtin := modelIDs(builtinModels(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}))
	for _, tc := range []struct {
		name, body, reason string
		status             int
	}{
		{name: "http_401", status: 401, body: "no such key " + logTestSecret, reason: "HTTP 401"},
		{name: "http_500", status: 500, reason: "HTTP 500"},
		{name: "bad_json", status: 200, body: `{"data": [broken`, reason: "not valid JSON"},
		{name: "empty_list", status: 200, body: `{"object":"list","data":[]}`, reason: "holds no model"},
		{name: "no_usable_model", status: 200, body: `{"data":[{"id":"omni-moderation-latest"},{"id":"gpt-realtime-whisper"}]}`, reason: "holds no model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := captureModelLog(t)
			list := listAPIKeyModels(t, context.Background(), func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			if list.From != protocol.ModelListFromExtension {
				t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromExtension)
			}
			if got := modelIDs(list); !slices.Equal(got, builtin) {
				t.Errorf("models = %v, want the built-in %v", got, builtin)
			}
			if got := log.String(); !strings.Contains(got, tc.reason) || strings.Contains(got, logTestSecret) {
				t.Errorf("log = %q, want %q and no key", got, tc.reason)
			}
		})
	}
}

func TestListModelsAPIKeyCancelledReadIsNotReported(t *testing.T) {
	log := captureModelLog(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var hits atomic.Int32
	list := listAPIKeyModels(t, ctx, func(_ http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		cancel()
		<-r.Context().Done()
	})
	if hits.Load() != 1 {
		t.Fatalf("upstream hits = %d, want 1", hits.Load())
	}
	if list.From != protocol.ModelListFromExtension || len(list.Models) == 0 {
		t.Errorf("from = %q with %d models, want the built-in list", list.From, len(list.Models))
	}
	if log.Len() != 0 {
		t.Errorf("a cancelled read was reported: %q", log.String())
	}
}
