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

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func TestListModels(t *testing.T) {
	var (
		gotAuth       string
		gotAPIKey     string
		gotGoogAPIKey string
		status        = http.StatusOK
		body          = `{"object":"list","data":[{"id":"gpt-a","created":10,"owned_by":"org"},{"id":""},{"id":"gpt-a","owned_by":"dup"},{"id":"gpt-b","display_name":"GPT B"}]}`
	)
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotAPIKey = r.Header.Get("X-Api-Key")
		gotGoogAPIKey = r.Header.Get("X-Goog-Api-Key")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	})))
	defer srv.Close()

	callFor := func(wire string) sdk.ModelsCall {
		s, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/v1", "wire_api": wire})
		return sdk.ModelsCall{
			ID: "1",
			Account: protocol.Account{
				ID:         "acct",
				Settings:   s,
				Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
			},
		}
	}

	list, err := listModels(context.Background(), callFor("chat"))
	if err != nil {
		t.Fatalf("listModels chat: %v", err)
	}
	if gotAuth != "Bearer sk-test" {
		t.Errorf("Authorization = %q, want Bearer sk-test", gotAuth)
	}
	want := []protocol.Model{
		{ID: "gpt-a", Created: 10, OwnedBy: "org"},
		{ID: "gpt-b", DisplayName: "GPT B"},
	}
	if !slices.EqualFunc(list.Models, want, func(a, b protocol.Model) bool {
		return a.ID == b.ID && a.Created == b.Created && a.OwnedBy == b.OwnedBy && a.DisplayName == b.DisplayName
	}) {
		t.Errorf("models = %+v, want %+v", list.Models, want)
	}

	if list.NativeFormat != "" || slices.ContainsFunc(list.Models, func(m protocol.Model) bool { return m.Native != nil }) {
		t.Errorf("chat wire: native_format %q or native entries, want none", list.NativeFormat)
	}

	messages, err := listModels(context.Background(), callFor("messages"))
	if err != nil || gotAPIKey != "sk-test" {
		t.Errorf("messages wire: err=%v x-api-key=%q", err, gotAPIKey)
	}
	if messages.NativeFormat != protocol.NativeModelsAnthropic || len(messages.Models) != 2 ||
		messages.Models[0].Native == nil || string(messages.Models[0].Native.Entry) != `{"id":"gpt-a","created":10,"owned_by":"org"}` {
		t.Errorf("messages wire: %+v, want the list marked as Anthropic's and each entry as listed", messages)
	}
	if _, err := listModels(context.Background(), callFor("gemini")); err != nil || gotGoogAPIKey != "sk-test" {
		t.Errorf("gemini wire: err=%v x-goog-api-key=%q", err, gotGoogAPIKey)
	}

	body = `{"object":"list","data":[]}`
	if list, err := listModels(context.Background(), callFor("chat")); err != nil || len(list.Models) != 0 {
		t.Errorf("empty list: %+v, %v", list, err)
	}

	body = `{"models":[{"name":"models/gemini-a","displayName":"Gemini A","description":"A test model","version":"001","inputTokenLimit":1000,"outputTokenLimit":100,"supportedGenerationMethods":["generateContent"]},{"name":"models/gemini-a"},{"name":"gemini-b"}]}`
	gemini, err := listModels(context.Background(), callFor("gemini"))
	if err != nil {
		t.Fatalf("listModels gemini list: %v", err)
	}
	wantGemini := []protocol.Model{
		{ID: "gemini-a", Name: "models/gemini-a", DisplayName: "Gemini A", Description: "A test model", Version: "001",
			InputTokenLimit: 1000, OutputTokenLimit: 100, GenerationMethods: []string{"generateContent"}},
		{ID: "gemini-b"},
	}
	if !reflect.DeepEqual(gemini.Models, wantGemini) {
		t.Errorf("gemini models = %+v, want %+v", gemini.Models, wantGemini)
	}

	body = `{"models":[
		{"name":"models/gen-only","supportedGenerationMethods":["generateContent"]},
		{"name":"models/stream-only","supportedGenerationMethods":["streamGenerateContent"]},
		{"name":"models/both","supportedGenerationMethods":["generateContent","streamGenerateContent","countTokens"]},
		{"name":"models/embed-only","supportedGenerationMethods":["embedContent"]},
		{"name":"models/bidi-only","supportedGenerationMethods":["bidiGenerateContent"]},
		{"name":"models/no-field"},
		{"name":"models/empty-methods","supportedGenerationMethods":[]}
	]}`
	filtered, err := listModels(context.Background(), callFor("gemini"))
	if err != nil {
		t.Fatalf("listModels gemini filter: %v", err)
	}
	var gotIDs []string
	for _, m := range filtered.Models {
		gotIDs = append(gotIDs, m.ID)
	}
	wantIDs := []string{"gen-only", "stream-only", "both", "no-field", "empty-methods"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Errorf("gemini callable ids = %v, want %v", gotIDs, wantIDs)
	}

	body = `{"object":"list"}`
	if _, err := listModels(context.Background(), callFor("chat")); err == nil {
		t.Error("expected error when neither list shape is there")
	}
	status = http.StatusInternalServerError
	body = `{"error":{"message":"server down"}}`
	if _, err := listModels(context.Background(), callFor("chat")); err == nil {
		t.Error("expected error on 500")
	} else if le, ok := err.(*llm.Error); !ok || le.Code != llm.CodeUpstream {
		t.Errorf("500 err = %+v, want CodeUpstream", err)
	}
}

func TestListModelsGatewayStatus(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		body      string
		wantEmpty bool
		wantCode  string
	}{
		{
			name:      "http_404",
			status:    http.StatusNotFound,
			body:      `{"error":{"message":"not found"}}`,
			wantEmpty: true,
		},
		{
			name:      "http_405",
			status:    http.StatusMethodNotAllowed,
			body:      `{"error":{"message":"method not allowed"}}`,
			wantEmpty: true,
		},
		{
			name:      "http_501",
			status:    http.StatusNotImplemented,
			body:      `{"error":{"message":"not implemented"}}`,
			wantEmpty: true,
		},
		{
			name:     "http_500",
			status:   http.StatusInternalServerError,
			body:     `{"error":{"message":"server down"}}`,
			wantCode: llm.CodeUpstream,
		},
		{
			name:     "http_401",
			status:   http.StatusUnauthorized,
			body:     `{"error":{"message":"bad key"}}`,
			wantCode: llm.CodeAuth,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})))
			defer srv.Close()

			settings, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/v1", "wire_api": "chat"})
			list, err := listModels(context.Background(), sdk.ModelsCall{
				ID: "1",
				Account: protocol.Account{
					ID:         "acct",
					Settings:   settings,
					Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"},
				},
			})
			if tc.wantEmpty {
				if err != nil {
					t.Fatalf("listModels returned error %v, want empty list", err)
				}
				if list == nil || len(list.Models) != 0 {
					t.Errorf("list = %+v, want empty list", list)
				}
				return
			}
			if err == nil {
				t.Fatalf("listModels returned %+v, want error %q", list, tc.wantCode)
			}
			le, ok := err.(*llm.Error)
			if !ok || le.Code != tc.wantCode {
				t.Errorf("err = %+v, want *llm.Error with code %q", err, tc.wantCode)
			}
		})
	}
}
