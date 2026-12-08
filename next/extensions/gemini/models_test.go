package main

import (
	"context"
	"encoding/json"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var geminiAPIKeyModelIDs = []string{
	"gemini-2.5-flash",
	"gemini-2.5-flash-lite",
	"gemini-2.5-pro",
	"gemini-3-flash-preview",
	"gemini-3-pro-image-preview",
	"gemini-3-pro-preview",
	"gemini-3.1-flash-image-preview",
	"gemini-3.1-flash-lite-preview",
	"gemini-3.1-pro-preview",
	"gemini-3.5-flash",
	"gemini-3.5-flash-lite",
	"gemini-3.6-flash",
	"gemini-3.8-flash",
	"gemini-4-argon",
	"gemini-embedding-001",
	"gemini-embedding-2",
}

var vertexModelIDs = []string{
	"gemini-2.5-flash",
	"gemini-2.5-flash-image",
	"gemini-2.5-flash-lite",
	"gemini-2.5-pro",
	"gemini-3-flash",
	"gemini-3-pro",
	"gemini-3-pro-image",
	"gemini-3.1-flash-image",
	"gemini-3.1-flash-lite",
	"gemini-3.1-pro",
	"gemini-3.1-pro-preview",
	"gemini-3.5-flash",
	"gemini-3.5-flash-lite",
	"gemini-3.6-flash",
	"gemini-3.8-flash",
	"gemini-4-argon",
}

func closedGeminiURL(t *testing.T) string {
	t.Helper()
	s := httptest.NewServer(http.NotFoundHandler())
	u := s.URL
	s.Close()
	return u
}

func withClosedBaseURL(t *testing.T, raw string) json.RawMessage {
	t.Helper()
	m := map[string]any{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok := m["base_url"]; !ok {
		m["base_url"] = closedGeminiURL(t)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func listedIDs(t *testing.T, settings string) ([]string, *protocol.ModelList) {
	t.Helper()
	call := sdk.ModelsCall{Account: protocol.Account{ID: "a", Settings: withClosedBaseURL(t, settings),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}}
	list, err := listModels(context.Background(), call)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range list.Models {
		ids = append(ids, m.ID)
	}
	slices.Sort(ids)
	return ids, list
}

func TestListModelsGeminiAPIKey(t *testing.T) {
	ids, list := listedIDs(t, "")
	if list.From != protocol.ModelListFromExtension {
		t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromExtension)
	}
	if !slices.Equal(ids, geminiAPIKeyModelIDs) {
		t.Errorf("models = %v, want %v", ids, geminiAPIKeyModelIDs)
	}
	if list.OwnedBy != "google" {
		t.Errorf("owned_by = %q, want google", list.OwnedBy)
	}
	i := slices.IndexFunc(list.Models, func(m protocol.Model) bool { return m.ID == "gemini-2.5-pro" })
	if i < 0 {
		t.Fatal("gemini-2.5-pro is not listed")
	}
	m := list.Models[i]
	if m.Name != "models/gemini-2.5-pro" || m.DisplayName != "Gemini 2.5 Pro" || m.Version != "2.5" || m.Created != 1750118400 ||
		m.InputTokenLimit != 1048576 || m.OutputTokenLimit != 65536 || m.OwnedBy != "google" ||
		!slices.Equal(m.GenerationMethods, []string{"generateContent", "countTokens", "createCachedContent", "batchGenerateContent"}) ||
		!slices.Equal(m.InputModalities, []string{"text", "image", "audio", "video"}) || !slices.Equal(m.OutputModalities, []string{"text"}) {
		t.Errorf("gemini-2.5-pro = %+v", m)
	}
	i = slices.IndexFunc(list.Models, func(m protocol.Model) bool { return m.ID == "gemini-3.8-flash" })
	if i < 0 {
		t.Fatal("gemini-3.8-flash is not listed")
	}
	if m := list.Models[i]; m.Name != "models/gemini-3.8-flash" || !slices.Equal(m.GenerationMethods, []string{"generateContent"}) || m.ContextLength != 1048576 {
		t.Errorf("gemini-3.8-flash = %+v", m)
	}
}

func TestListModelsVertex(t *testing.T) {
	for _, settings := range []string{`{"vertex":{"location":"global"}}`, `{"vertex":{"project":"p","location":"us-central1"}}`} {
		ids, list := listedIDs(t, settings)
		if list.From != protocol.ModelListFromExtension {
			t.Errorf("settings %s: from = %q, want %q", settings, list.From, protocol.ModelListFromExtension)
		}
		if !slices.Equal(ids, vertexModelIDs) {
			t.Errorf("settings %s: models = %v, want %v", settings, ids, vertexModelIDs)
		}
		if list.OwnedBy != "google" {
			t.Errorf("settings %s: owned_by = %q, want google", settings, list.OwnedBy)
		}
	}
}

func TestListModelsVertexImagenLeftOut(t *testing.T) {
	ids, _ := listedIDs(t, `{"vertex":{"location":"global"}}`)
	for _, id := range ids {
		if strings.HasPrefix(id, "imagen") {
			t.Errorf("imagen model %s is listed; its only method is predict", id)
		}
	}
}

func TestListModelsFromUpstreamPagination(t *testing.T) {
	var pageCalls atomic.Int32
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1beta/models" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Goog-Api-Key") != "AIza-live-key" {
			t.Errorf("X-Goog-Api-Key = %q, want AIza-live-key", r.Header.Get("X-Goog-Api-Key"))
		}
		if r.URL.Query().Get("pageSize") != "1000" {
			t.Errorf("pageSize = %q, want 1000", r.URL.Query().Get("pageSize"))
		}
		w.Header().Set("Content-Type", "application/json")
		switch pageCalls.Add(1) {
		case 1:
			if tok := r.URL.Query().Get("pageToken"); tok != "" {
				t.Errorf("page 1 pageToken = %q, want empty", tok)
			}
			io.WriteString(w, `{
				"models": [
					{
						"name": "models/gemini-2.5-pro",
						"version": "2.5",
						"displayName": "Gemini 2.5 Pro",
						"description": "Most capable thinking model",
						"inputTokenLimit": 1048576,
						"outputTokenLimit": 65536,
						"supportedGenerationMethods": ["generateContent", "countTokens"]
					},
					{
						"name": "models/imagen-4.0-generate-001",
						"version": "001",
						"displayName": "Imagen 4",
						"supportedGenerationMethods": ["predict"]
					}
				],
				"nextPageToken": "page-2-token"
			}`)
		case 2:
			if tok := r.URL.Query().Get("pageToken"); tok != "page-2-token" {
				t.Errorf("page 2 pageToken = %q, want page-2-token", tok)
			}
			io.WriteString(w, `{
				"models": [
					{
						"name": "models/gemini-future-4",
						"version": "001",
						"displayName": "Gemini Future 4",
						"inputTokenLimit": 2097152,
						"outputTokenLimit": 65536
					}
				]
			}`)
		default:
			t.Errorf("unexpected extra page request %d", pageCalls.Load())
		}
	})))
	defer srv.Close()

	settings, _ := json.Marshal(map[string]string{"base_url": srv.URL})
	list, err := listModels(context.Background(), sdk.ModelsCall{
		Account: protocol.Account{
			ID:         "gem",
			Settings:   settings,
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "AIza-live-key"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if pageCalls.Load() != 2 {
		t.Fatalf("page calls = %d, want 2", pageCalls.Load())
	}
	if list.From != protocol.ModelListFromAccount {
		t.Errorf("from = %q, want %q", list.From, protocol.ModelListFromAccount)
	}
	if list.OwnedBy != "google" {
		t.Errorf("owned_by = %q, want google", list.OwnedBy)
	}
	if len(list.Models) != 3 {
		t.Fatalf("got %d models, want 3: %+v", len(list.Models), list.Models)
	}
	if m := list.Models[1]; m.ID != "imagen-4.0-generate-001" || !slices.Equal(m.GenerationMethods, []string{"predict"}) {
		t.Errorf("a model without generateContent = %+v", m)
	}
	if m := list.Models[0]; m.ID != "gemini-2.5-pro" || m.Name != "models/gemini-2.5-pro" ||
		m.DisplayName != "Gemini 2.5 Pro" || m.Version != "2.5" || m.OwnedBy != "google" ||
		m.InputTokenLimit != 1048576 || m.ContextLength != 1048576 ||
		m.OutputTokenLimit != 65536 || m.MaxCompletionTokens != 65536 ||
		!slices.Equal(m.GenerationMethods, []string{"generateContent", "countTokens"}) {
		t.Errorf("model 0 = %+v", m)
	}
	if m := list.Models[2]; m.ID != "gemini-future-4" || m.Name != "models/gemini-future-4" ||
		m.DisplayName != "Gemini Future 4" || m.InputTokenLimit != 2097152 || m.ContextLength != 2097152 ||
		m.OutputTokenLimit != 65536 || m.MaxCompletionTokens != 65536 {
		t.Errorf("model 2 = %+v", m)
	}
}

// The fake's list holds the fields Google documents for publishers.models.list and PublisherModel
// (publisherModels, nextPageToken, name, versionId, openSourceCategory, launchStage,
// publisherModelTemplate): https://docs.cloud.google.com/vertex-ai/docs/reference/rest/v1beta1/publishers.models
func TestListModelsVertexFromGoogle(t *testing.T) {
	for _, kind := range []string{kindVertexSA, kindVertexKey} {
		t.Run(kind, func(t *testing.T) {
			tokens = &tokenCache{entries: map[string]*tokenEntry{}}
			srv := geminitest.New(t)
			cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}
			if kind == kindVertexSA {
				cred = &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("proj-1", true)}
			}
			list, err := listModels(context.Background(), sdk.ModelsCall{
				Account: protocol.Account{ID: "pull-" + kind, Settings: settingsFor(srv, kind), Credential: cred},
			})
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, m := range list.Models {
				ids = append(ids, m.ID)
			}
			want := []string{"gemini-2.5-pro", "text-embedding-005", "gemini-embedding-001", "gemini-test"}
			for _, b := range vertexBuiltin() {
				if !slices.Contains(want, b.ID) {
					want = append(want, b.ID)
				}
			}
			if list.From != protocol.ModelListFromAccount || list.OwnedBy != "google" || !slices.Equal(ids, want) {
				t.Fatalf("from %q, owned by %q, models %v, want %v from the account: Google's models first, then the built-in ones it left out", list.From, list.OwnedBy, ids, want)
			}
			if m := list.Models[0]; m.OutputTokenLimit != 65536 || m.InputTokenLimit != 1048576 || m.DisplayName == "" {
				t.Errorf("a model the built-in list knows = %+v", m)
			}
			for _, m := range list.Models[1:3] {
				if !slices.Equal(m.GenerationMethods, []string{"embedContent"}) {
					t.Errorf("embedding model = %+v", m)
				}
			}
			if m := list.Models[3]; m.Name != "models/gemini-test" || m.OutputTokenLimit != 0 || len(m.GenerationMethods) != 0 {
				t.Errorf("a model the built-in list does not know = %+v", m)
			}
			if srv.ModelRequests() != 2 {
				t.Errorf("list requests = %d, want 2 pages", srv.ModelRequests())
			}
		})
	}
}

func TestPublisherModelsURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://us-central1-aiplatform.googleapis.com":                           "https://us-central1-aiplatform.googleapis.com",
		"https://host.example/api":                                                "https://host.example/api",
		"https://host.example/api/v1":                                             "https://host.example/api",
		"https://host.example/v1/projects/p/locations/l/publishers/google/models": "https://host.example",
		"https://host.example/api/v1/publishers/google/models":                    "https://host.example/api",
	} {
		if got := publisherModelsURL(base); got != want+"/v1beta1/publishers/google/models" {
			t.Errorf("publisherModelsURL(%q) = %q", base, got)
		}
	}
}

func TestListModelsVertexFallbackOnFailure(t *testing.T) {
	for name, reply := range map[string]string{
		"refused":         "",
		"no_gemini_model": `{"publisherModels":[{"name":"publishers/google/models/imagen-4.0-generate-001"}]}`,
		"malformed_json":  `{"publisherModels":[`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if reply == "" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				io.WriteString(w, reply)
			})))
			defer srv.Close()
			settings, _ := json.Marshal(map[string]any{"base_url": srv.URL, "vertex": map[string]any{"location": "global"}})
			list, err := listModels(context.Background(), sdk.ModelsCall{Account: protocol.Account{ID: "vtx-" + name, Settings: settings,
				Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "vtx-key"}}})
			if err != nil {
				t.Fatal(err)
			}
			if list.From != protocol.ModelListFromExtension || len(list.Models) != len(vertexModelIDs) {
				t.Errorf("from %q with %d models, want the built-in list", list.From, len(list.Models))
			}
		})
	}
}

func TestListModelsGeminiFallbackOnFailure(t *testing.T) {
	cases := []struct {
		name    string
		timeout time.Duration
		cred    *protocol.Credential
		handler http.HandlerFunc
	}{
		{
			name: "http_401",
			cred: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "bad"},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusUnauthorized)
				io.WriteString(w, `{"error":{"code":401,"message":"API key not valid","status":"UNAUTHENTICATED"}}`)
			},
		},
		{
			name: "http_500",
			cred: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
			},
		},
		{
			name: "malformed_json",
			cred: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"models": [broken`)
			},
		},
		{
			name: "empty_list",
			cred: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"},
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"models": []}`)
			},
		},
		{
			name:    "timeout",
			timeout: 40 * time.Millisecond,
			cred:    &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"},
			handler: func(w http.ResponseWriter, r *http.Request) {
				select {
				case <-r.Context().Done():
				case <-time.After(2 * time.Second):
				}
			},
		},
		{
			name: "missing_credential",
			cred: nil,
			handler: func(w http.ResponseWriter, r *http.Request) {
				t.Error("unexpected upstream hit without credential")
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
				Account: protocol.Account{ID: "fail", Settings: settings, Credential: tc.cred},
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
			if !slices.Equal(ids, geminiAPIKeyModelIDs) {
				t.Errorf("models = %v, want %v", ids, geminiAPIKeyModelIDs)
			}
		})
	}
}
