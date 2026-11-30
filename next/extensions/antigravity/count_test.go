package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const countPath = "/v1internal:countTokens"

type countedSink struct {
	started *llm.ResponseInfo
	finish  *llm.Finish
	usage   *llm.Usage
}

func (c *countedSink) Start(info llm.ResponseInfo) error { c.started = &info; return nil }

func (c *countedSink) Finish(f llm.Finish, u *llm.Usage) error {
	c.finish, c.usage = &f, u
	return nil
}

func countCall(srv *agtest.Server, model string) sdk.Call {
	access, refresh := srv.Grant()
	return sdk.Call{
		Account: protocol.Account{ID: "count", Settings: srv.Settings(), Credential: signedIn(access, refresh)},
		Request: llm.Request{
			Model: model,
			Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "count me"}}}},
			Tools: []llm.Tool{{Name: "lookup", Description: "looks up", Parameters: json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)}},
		},
	}
}

func countRequests(srv *agtest.Server) []agtest.Request {
	var out []agtest.Request
	for _, r := range srv.Requests() {
		if r.Path == countPath {
			out = append(out, r)
		}
	}
	return out
}

func TestCountTokens(t *testing.T) {
	for _, model := range []string{"gemini-3.8-flash-high", "claude-sonnet-5-5-high"} {
		srv := agtest.New(t)
		srv.TotalTokens = 1234
		call := countCall(srv, model)
		var sink countedSink
		if err := countTokensTo(context.Background(), call, &sink); err != nil {
			t.Fatalf("%s: %v", model, err)
		}
		if sink.started == nil || sink.started.Model != model || sink.started.Format != llm.FormatGeminiGenerate {
			t.Errorf("%s: started %+v, want the model and the Gemini format", model, sink.started)
		}
		if sink.finish == nil || sink.finish.Reason != llm.FinishStop || sink.usage == nil || sink.usage.InputTokens == nil || *sink.usage.InputTokens != 1234 ||
			string(bytes.TrimSpace(sink.usage.Raw)) != `{"totalTokens":1234}` {
			t.Errorf("%s: finish %+v, usage %+v, want stop with 1234 input tokens and the upstream's reply", model, sink.finish, sink.usage)
		}

		reqs := countRequests(srv)
		if len(reqs) != 1 {
			t.Fatalf("%s: %d countTokens requests, want 1", model, len(reqs))
		}
		r := reqs[0]
		if r.Header.Get("Authorization") != "Bearer "+call.Account.Credential.AccessToken || r.Header.Get("User-Agent") != userAgentFor(fallbackVersion) ||
			r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s: headers %v", model, r.Header)
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(r.Body, &body); err != nil {
			t.Fatal(err)
		}
		if len(body) != 1 || body["request"] == nil {
			t.Fatalf("%s: body %s, want only a request", model, r.Body)
		}
		var inner map[string]json.RawMessage
		if err := json.Unmarshal(body["request"], &inner); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"safetySettings", "toolConfig", "labels", "sessionId", "model", "project"} {
			if _, has := inner[k]; has {
				t.Errorf("%s: request holds %s", model, k)
			}
		}
		for _, k := range []string{"contents", "tools"} {
			if _, has := inner[k]; !has {
				t.Errorf("%s: request lacks %s: %s", model, k, body["request"])
			}
		}
	}
}

func TestCountTokensNeedsALogin(t *testing.T) {
	srv := agtest.New(t)
	call := countCall(srv, "gemini-3.8-flash-high")
	call.Account.Credential = nil
	wantError(t, countTokensTo(context.Background(), call, &countedSink{}), llm.CodeAuth, false)

	call = countCall(srv, "gemini-3.8-flash-high")
	call.Account.Credential.Data = nil
	wantError(t, countTokensTo(context.Background(), call, &countedSink{}), llm.CodeAuth, false)

	if n := len(countRequests(srv)); n != 0 {
		t.Errorf("%d countTokens requests without a login or project, want none", n)
	}
}

func TestCountTokensUpstreamErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status    int
		body      string
		code      string
		retryable bool
	}{
		"unauthorized": {401, `{"error":{"code":401,"message":"no","status":"UNAUTHENTICATED"}}`, llm.CodeAuth, true},
		"rate limited": {429, `{"error":{"code":429,"message":"slow down","status":"RESOURCE_EXHAUSTED"}}`, llm.CodeRateLimit, true},
		"bad request":  {400, `{"error":{"code":400,"message":"bad","status":"INVALID_ARGUMENT"}}`, llm.CodeInvalidRequest, false},
		"no count":     {200, `{"other":1}`, llm.CodeUpstream, false},
		"not JSON":     {200, `nope`, llm.CodeUpstream, false},
	} {
		srv := agtest.New(t)
		srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
			if r.URL.Path != countPath {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
			return true
		}
		var sink countedSink
		wantError(t, countTokensTo(context.Background(), countCall(srv, "gemini-3.8-flash-high"), &sink), tc.code, tc.retryable)
		if sink.started != nil || sink.finish != nil {
			t.Errorf("%s: the reply started or finished despite the error", name)
		}
	}
}

func TestCountTokensZeroIsACount(t *testing.T) {
	srv := agtest.New(t)
	var sink countedSink
	if err := countTokensTo(context.Background(), countCall(srv, "gemini-3.8-flash-high"), &sink); err != nil {
		t.Fatal(err)
	}
	if sink.usage == nil || sink.usage.InputTokens == nil || *sink.usage.InputTokens != 0 {
		t.Errorf("usage %+v, want 0 input tokens", sink.usage)
	}
}

func TestCountTokensUnwrapsAGeminiCountBody(t *testing.T) {
	srv := agtest.New(t)
	call := countCall(srv, "gemini-3.8-flash-high")
	call.Request.Native = &llm.Native{Format: llm.FormatGeminiGenerate,
		Body: json.RawMessage(`{"generateContentRequest":{"model":"models/gemini-3.8-flash-high","contents":[{"role":"user","parts":[{"text":"count me"}]}]}}`)}
	if err := countTokensTo(context.Background(), call, &countedSink{}); err != nil {
		t.Fatal(err)
	}
	reqs := countRequests(srv)
	if len(reqs) != 1 {
		t.Fatalf("%d countTokens requests, want 1", len(reqs))
	}
	var body struct {
		Request map[string]json.RawMessage `json:"request"`
	}
	if err := json.Unmarshal(reqs[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if _, nested := body.Request["generateContentRequest"]; nested || body.Request["contents"] == nil || body.Request["model"] != nil {
		t.Errorf("body %s, want the client's contents directly under request, without its wrapper or model", reqs[0].Body)
	}
}
