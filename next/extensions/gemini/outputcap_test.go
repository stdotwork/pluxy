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
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func sentOutputCall(t *testing.T, kind, accountID string, req llm.Request) (string, []llm.Loss) {
	t.Helper()
	srv := geminitest.New(t)
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}
	if kind == kindVertexSA {
		cred = &protocol.Credential{Kind: CredentialServiceAccount, Data: srv.ServiceAccount("proj-1", true)}
	}
	out := &recorder{}
	call := sdk.Call{Account: protocol.Account{ID: accountID, Settings: settingsFor(srv, kind), Credential: cred}, Request: req}
	if err := generateTo(context.Background(), call, out); err != nil {
		t.Fatal(err)
	}
	var losses []llm.Loss
	for _, ev := range out.events {
		if ev.Type == llm.EventResponseStart && ev.Response != nil && ev.Response.Translation != nil {
			losses = ev.Response.Translation.Losses
		}
	}
	requests := srv.Requests()
	return string(requests[len(requests)-1].Body), losses
}

func nativeRequest(model, body string) llm.Request {
	return llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatGeminiGenerate, Body: []byte(body)}}
}

func TestNativeOutputTokensCappedAtTheModelsLimit(t *testing.T) {
	for _, tc := range []struct{ name, kind, model, body, want string }{
		{"over the limit", kindGemini, "gemini-2.5-pro",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":1000000,"temperature":0.5}}`,
			`"generationConfig":{"maxOutputTokens":65536,"temperature":0.5}`},
		{"proto field names and a number as text", kindGemini, "gemini-2.5-pro",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generation_config":{"max_output_tokens":"1000000"}}`,
			`"generation_config":{"max_output_tokens":65536}`},
		{"on Vertex", kindVertexSA, "gemini-2.5-pro",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":65537}}`,
			`"generationConfig":{"maxOutputTokens":65536}`},
		{"at the limit", kindGemini, "gemini-2.5-pro",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}], "generationConfig": {"maxOutputTokens": 65536}}`,
			`"generationConfig": {"maxOutputTokens": 65536}`},
		{"no known limit", kindGemini, "gemini-unknown",
			`{"contents":[{"role":"user","parts":[{"text":"hi"}]}], "generationConfig": {"maxOutputTokens": 1000000}}`,
			`"generationConfig": {"maxOutputTokens": 1000000}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sent, losses := sentOutputCall(t, tc.kind, "cap-"+tc.name, nativeRequest(tc.model, tc.body))
			if !strings.Contains(sent, tc.want) {
				t.Errorf("sent %s, want %s", sent, tc.want)
			}
			if len(losses) != 0 {
				t.Errorf("a native request reports losses: %+v", losses)
			}
		})
	}
}

func TestTranslatedOutputTokensCappedWithALoss(t *testing.T) {
	req, err := openaichat.ParseRequest([]byte(`{"model":"gemini-2.5-pro","max_tokens":1000000,"messages":[{"role":"user","content":"hi"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	sent, losses := sentOutputCall(t, kindGemini, "cap-translated", req)
	if !strings.Contains(sent, `"maxOutputTokens":65536`) {
		t.Errorf("sent %s", sent)
	}
	if !slices.ContainsFunc(losses, func(l llm.Loss) bool {
		return l.Kind == llm.LossApproximated && l.Path == "generationConfig.maxOutputTokens"
	}) {
		t.Errorf("losses = %+v", losses)
	}
}

func TestCompactionOutputTokensCapped(t *testing.T) {
	srv := geminitest.New(t)
	body := []byte(`{"model":"gemini-2.5-pro","max_output_tokens":1000000,"input":[{"role":"user","content":"hi"}]}`)
	if _, err := openairesponses.ParseRequest(body); err != nil {
		t.Fatal(err)
	}
	err := compactTo(context.Background(), sdk.Call{
		Account: protocol.Account{ID: "cap-compact", Settings: settingsFor(srv, kindGemini),
			Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}},
		Request: llm.Request{Model: "gemini-2.5-pro", Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: body}},
	}, &recorder{})
	requests := srv.Requests()
	if len(requests) != 1 || !strings.Contains(string(requests[0].Body), `"maxOutputTokens":65536`) {
		t.Fatalf("err = %v, requests = %+v", err, requests)
	}
}

func TestOutputLimitComesFromThePulledList(t *testing.T) {
	var sent []byte
	srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			io.WriteString(w, `{"models":[{"name":"models/gemini-2.5-pro","outputTokenLimit":2048},{"name":"models/gemini-new","outputTokenLimit":4096}]}`)
			return
		}
		sent, _ = io.ReadAll(r.Body)
		geminitest.JSONText(w, "ok")
	})))
	defer srv.Close()
	settings, _ := json.Marshal(map[string]string{"base_url": srv.URL})
	account := protocol.Account{ID: "cap-pulled", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}
	if _, err := listModels(context.Background(), sdk.ModelsCall{Account: account}); err != nil {
		t.Fatal(err)
	}
	for model, want := range map[string]string{"gemini-2.5-pro": "2048", "gemini-new": "4096", "gemini-2.5-flash": "65536"} {
		req := nativeRequest(model, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"generationConfig":{"maxOutputTokens":100000}}`)
		if err := generateTo(context.Background(), sdk.Call{Account: account, Request: req}, &recorder{}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(sent), `"maxOutputTokens":`+want+"}") {
			t.Errorf("%s sent %s, want a limit of %s", model, sent, want)
		}
	}
}
