package main

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/exttest"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
	"github.com/stdotwork/pluxy/sdk/wirecase/wirecasetest"
)

func TestCompactEndpoint(t *testing.T) {
	manifest := exttest.Local(t)
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	for _, kind := range []string{protocol.CredentialAPIKey, protocol.CredentialOAuth} {
		t.Run(kind, func(t *testing.T) {
			const reply = `{"object":"response.compaction","output":[{"type":"compaction","encrypted_content":"opaque"}],"usage":{"input_tokens":20,"output_tokens":3}}`
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/responses/compact" || r.Method != "POST" {
					t.Errorf("target = %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer local-fixture" || r.Header.Get("Accept") != "application/json" {
					t.Errorf("headers = %v", r.Header)
				}
				if r.Header.Get("X-XAI-Token-Auth") != "" || r.Header.Get("User-Agent") != "pluxy-xai/"+version {
					t.Errorf("compact headers = %v", r.Header)
				}
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
				}
				want := `{"model":"grok-4.6","input":[{"role":"user","content":"hi"}],"previous_response_id":"resp_previous"}`
				if kind == protocol.CredentialOAuth {
					want = `{"model":"grok-4.6","input":[{"role":"user","content":"hi"}]}`
				}
				sameJSON(t, "upstream compaction request", b, want)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, reply)
			})))
			defer srv.Close()
			settings, _ := json.Marshal(map[string]string{"base_url": srv.URL + "/v1"})
			cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "local-fixture"}
			if kind == protocol.CredentialOAuth {
				cred = &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "local-fixture"}
			}
			sent := `{"model":"alias","stream":false,"input":[{"type":"compaction_trigger"},{"role":"user","content":"hi"}],"previous_response_id":"resp_previous","tools":[{"type":"x_search"}],"tool_choice":{"type":"x_search"},"temperature":0.5,"top_p":0.9,"top_k":2,"stop":["x"],"max_output_tokens":100}`
			if kind == protocol.CredentialOAuth {
				sent = strings.Replace(sent, `"previous_response_id":"resp_previous",`, "", 1)
			}
			req := llm.Request{Model: "grok-4.6", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(sent)}}
			s := ext.Endpoint(t.Context(), protocol.Account{ID: "xai", Settings: settings, Credential: cred}, req)
			defer s.Close()
			var body strings.Builder
			var dropped []string
			for {
				ev := s.Next()
				if ev.Type == llm.EventError {
					t.Fatalf("endpoint error: %+v", ev.Error)
				}
				if ev.Type == llm.EventResponseStart && ev.Response != nil {
					dropped = ev.Response.Translation.DroppedPaths()
				}
				if ev.Type == llm.EventNative {
					var chunk string
					if err := json.Unmarshal(ev.Raw, &chunk); err != nil {
						t.Fatal(err)
					}
					body.WriteString(chunk)
				}
				if ev.Terminal() {
					usage := ev.Usage
					if usage == nil || usage.InputTokens == nil || *usage.InputTokens != 20 || usage.OutputTokens == nil || *usage.OutputTokens != 3 {
						t.Errorf("usage = %+v", usage)
					}
					break
				}
			}
			want := []string{"stop", "tools", "tool_choice", "max_output_tokens", "temperature", "top_p", "top_k"}
			if !slices.Equal(dropped, want) {
				t.Errorf("reported drops = %q, want %q", dropped, want)
			}
			if body.String() != reply {
				t.Errorf("reply = %s", body.String())
			}
		})
	}
}

func TestCompactRejectsDroppedControls(t *testing.T) {
	r := newLiteRun(t)
	account := protocol.Account{ID: "xai", Settings: r.srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: r.key}}
	const history = `{"type":"additional_tools","role":"developer","tools":[{"type":"function","name":"history","parameters":{"type":"object"}}]},`
	for _, tc := range []struct {
		name, prefix, fields string
		want                 []string
	}{
		{"explicit controls", "", `"tools":[{"type":"x_search"}],"max_output_tokens":100,"temperature":0`, []string{"tools", "max_output_tokens", "temperature"}},
		{"combined with stop", "", `"stop":["END"],"top_p":0.9`, []string{"stop", "top_p"}},
		{"no choices", "", `"tools":[],"temperature":null,"stream":false`, nil},
		{"history with null tools", history, `"tools":null`, nil},
		{"history with empty tools", history, `"tools":[ ]`, nil},
		{"history with omitted tools", history, `"stream":false`, nil},
		{"history with declared tools", history, `"tools":[{"type":"function","name":"declared"}]`, []string{"tools"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"model":"grok-4.6","input":[` + tc.prefix + `{"role":"user","content":"hi"}],` + tc.fields + `}`
			req := llm.Request{Model: "grok-4.6", DropPolicy: llm.DropReject, Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(body)}}
			before := len(r.srv.Requests())
			s := r.ext.Endpoint(t.Context(), account, req)
			defer s.Close()
			ev := s.Next()
			if tc.want == nil {
				if ev.Type != llm.EventResponseStart || ev.Response == nil || ev.Response.Translation.Dropped() {
					t.Fatalf("expected a lossless reply, got %s, error = %#v", ev.Type, ev.Error)
				}
				if n := len(r.srv.Requests()) - before; n != 1 {
					t.Errorf("%d requests reached the fake, want one", n)
				}
				return
			}
			if ev.Type != llm.EventError || ev.Error == nil || ev.Error.Code != llm.CodeUnsupported || ev.Error.Status != http.StatusBadRequest || !slices.Equal(ev.Error.Dropped, tc.want) {
				t.Errorf("first event = %s, error = %#v, want 400 unsupported naming %q", ev.Type, ev.Error, tc.want)
			}
			if n := len(r.srv.Requests()) - before; n != 0 {
				t.Errorf("%d requests reached the fake, want none", n)
			}
		})
	}
}

func TestCompactBaseURL(t *testing.T) {
	for _, tc := range []struct{ base, want string }{
		{defaultBaseURL, defaultBaseURL},
		{cliChatBaseURL, defaultBaseURL},
		{cliChatBaseURL + "/", defaultBaseURL},
		{"https://custom.example/v1", "https://custom.example/v1"},
	} {
		if got := officialBaseURL(tc.base); got != tc.want {
			t.Errorf("compact base %q = %q, want %q", tc.base, got, tc.want)
		}
	}
}

func TestCompactFitsTheEffort(t *testing.T) {
	rememberEfforts("compact-own-levels", []protocol.Model{{ID: "grok-4.7", Capabilities: &protocol.ModelCapabilities{Reasoning: true, ReasoningLevels: []string{"low", "high"}}}}, nil)
	for _, tc := range []struct{ name, account, model, suffix, body, want string }{
		{"fitted down", "no-such-account", "grok-4.5", "", `{"model":"grok-4.5","input":[],"reasoning":{"effort":"xhigh"}}`, `{"model":"grok-4.5","input":[],"reasoning":{"effort":"high"}}`},
		{"dropped", "no-such-account", "grok-4.20-0309-non-reasoning", "", `{"model":"grok-4.20-0309-non-reasoning","input":[],"reasoning":{"effort":"high"}}`, `{"model":"grok-4.20-0309-non-reasoning","input":[]}`},
		{"kept", "no-such-account", "grok-4.6", "", `{"model":"grok-4.6","input":[],"reasoning":{"effort":"high"}}`, `{"model":"grok-4.6","input":[],"reasoning":{"effort":"high"}}`},
		{"the name's level", "no-such-account", "grok-4.5", "xhigh", `{"model":"grok-4.5","input":[]}`, `{"model":"grok-4.5","input":[],"reasoning":{"effort":"high"}}`},
		{"the account's own levels", "compact-own-levels", "grok-4.7", "", `{"model":"grok-4.7","input":[],"reasoning":{"effort":"xhigh"}}`, `{"model":"grok-4.7","input":[],"reasoning":{"effort":"high"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sent []byte
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				sent, _ = io.ReadAll(r.Body)
				w.WriteHeader(http.StatusNotFound)
				io.WriteString(w, `{"detail":"Not Found"}`)
			})))
			defer srv.Close()
			set, _ := json.Marshal(map[string]string{"base_url": srv.URL})
			req := llm.Request{Model: tc.model, Options: llm.Options{ThinkingSuffix: tc.suffix}, Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(tc.body)}}
			_ = endpoint(t.Context(), sdk.Call{Account: protocol.Account{ID: tc.account, Settings: set, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "local-fixture"}}, Request: req}, nil)
			sameJSON(t, "upstream compaction request", sent, tc.want)
		})
	}
}

func TestCompactErrors(t *testing.T) {
	for _, tc := range []struct {
		name        string
		status      int
		reply       string
		code, scope string
		retry       bool
	}{
		{"endpoint missing", 404, `{"detail":"Not Found"}`, llm.CodeNotFound, llm.ScopeRequest, false},
		{"model missing", 404, `{"error":{"message":"model grok-4.6 not found"}}`, llm.CodeNotFound, llm.ScopeModel, true},
		{"bad credential", 401, `{"error":"invalid key"}`, llm.CodeAuth, llm.ScopeCredential, true},
		{"bad JSON", 200, `not JSON`, llm.CodeUpstream, llm.ScopeEndpoint, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); io.WriteString(w, tc.reply) })))
			defer srv.Close()
			set, _ := json.Marshal(map[string]string{"base_url": srv.URL})
			err := endpoint(t.Context(), sdk.Call{Account: protocol.Account{Settings: set, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "local-fixture"}}, Request: llm.Request{Model: "grok-4.6", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(`{"model":"grok-4.6","input":[]}`)}}}, nil)
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope || e.Retryable != tc.retry {
				t.Fatalf("error = %+v", err)
			}
		})
	}
}
