package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const antigravityCompactBody = `{"model":"alias","instructions":"You are a coding agent.","input":[` +
	`{"type":"message","role":"user","content":[{"type":"input_text","text":"List the files."}]},` +
	`{"type":"function_call","call_id":"call_1","name":"shell","arguments":"{\"command\":[\"ls\"]}"},` +
	`{"type":"function_call_output","call_id":"call_1","output":"a.txt"},` +
	`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"There is one file, a.txt."}]}],` +
	`"tools":[{"type":"function","name":"shell","parameters":{"type":"object","properties":{}}}],"tool_choice":"auto","parallel_tool_calls":false}`

type compactRecorder struct {
	format, contentType string
	body                strings.Builder
	finish              *llm.Finish
	usage               *llm.Usage
}

func (r *compactRecorder) StartBody(format, contentType string) error {
	r.format, r.contentType = format, contentType
	return nil
}

func (r *compactRecorder) Body(chunk string) error {
	r.body.WriteString(chunk)
	return nil
}

func (r *compactRecorder) Finish(f llm.Finish, usage *llm.Usage) error {
	r.finish, r.usage = &f, usage
	return nil
}

func compactCall(srv *agtest.Server, model string) sdk.Call {
	access, refresh := srv.Grant()
	return sdk.Call{
		Account: protocol.Account{ID: "ag", Settings: srv.Settings(), Credential: signedIn(access, refresh)},
		Request: llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatOpenAIResponsesCompact, Body: json.RawMessage(antigravityCompactBody)}},
	}
}

func generationRequests(srv *agtest.Server) []agtest.Request {
	var out []agtest.Request
	for _, r := range srv.Requests() {
		if strings.HasPrefix(r.Path, "/v1internal:generateContent") || strings.HasPrefix(r.Path, "/v1internal:streamGenerateContent") {
			out = append(out, r)
		}
	}
	return out
}

func TestCompactSummarizesThroughTheModel(t *testing.T) {
	for _, tc := range []struct {
		model, path string
		fake        func(w http.ResponseWriter)
	}{
		{"gemini-3.8-flash-high", "/v1internal:generateContent", func(w http.ResponseWriter) { agtest.JSONText(w, "Listed a.txt; nothing else to do.") }},
		{"claude-sonnet-5-5-high", "/v1internal:streamGenerateContent?alt=sse", func(w http.ResponseWriter) { agtest.StreamText(w, "Listed a.txt; ", "nothing else to do.") }},
	} {
		t.Run(tc.model, func(t *testing.T) {
			srv := agtest.New(t)
			srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ agtest.Request) { tc.fake(w) }
			call := compactCall(srv, tc.model)
			var rec compactRecorder
			if err := compactTo(context.Background(), call, &rec); err != nil {
				t.Fatalf("compactTo: %v", err)
			}
			if rec.format != llm.FormatOpenAIResponsesCompact || rec.contentType != "application/json" || rec.finish == nil || rec.finish.Reason != llm.FinishStop {
				t.Fatalf("recorded %+v; want a JSON %s reply with a stop finish", rec, llm.FormatOpenAIResponsesCompact)
			}

			reqs := generationRequests(srv)
			if len(reqs) != 1 || reqs[0].Path != tc.path {
				t.Fatalf("upstream generation requests = %+v, want exactly one at %s", reqs, tc.path)
			}
			up := reqs[0]
			if up.Header.Get("Authorization") != "Bearer "+call.Account.Credential.AccessToken || up.Header.Get("User-Agent") != clientUserAgent {
				t.Errorf("headers = %v, want the account's bearer token and the Antigravity User-Agent", up.Header)
			}
			for _, want := range []string{"CONTEXT CHECKPOINT COMPACTION", "List the files.", "There is one file, a.txt.", "a.txt"} {
				if !strings.Contains(string(up.Body), want) {
					t.Errorf("upstream body lacks %q: %s", want, up.Body)
				}
			}
			if strings.Contains(string(up.Body), "compaction_trigger") {
				t.Errorf("upstream body holds the trigger: %s", up.Body)
			}
			t.Logf("upstream %s\nheaders: %v\nbody: %s", up.Path, up.Header, up.Body)

			var reply struct {
				ID     string `json:"id"`
				Object string `json:"object"`
				Model  string `json:"model"`
				Output []struct {
					Type    string `json:"type"`
					Role    string `json:"role"`
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"output"`
				Usage struct {
					InputTokens  int64 `json:"input_tokens"`
					OutputTokens int64 `json:"output_tokens"`
					TotalTokens  int64 `json:"total_tokens"`
				} `json:"usage"`
			}
			if err := json.Unmarshal([]byte(rec.body.String()), &reply); err != nil {
				t.Fatalf("reply %s: %v", rec.body.String(), err)
			}
			if reply.Object != "response.compaction" || reply.Model != tc.model || !strings.HasPrefix(reply.ID, "resp_") ||
				len(reply.Output) != 1 || reply.Output[0].Type != "message" || reply.Output[0].Role != "user" || len(reply.Output[0].Content) != 1 {
				t.Fatalf("reply %s; want a response.compaction with one user message", rec.body.String())
			}
			text := reply.Output[0].Content[0].Text
			if !strings.HasPrefix(text, codexSummaryPrefix+"\n") || !strings.HasSuffix(text, "Listed a.txt; nothing else to do.") {
				t.Errorf("summary text %q; want the Codex prefix and the model's summary", text)
			}
			if reply.Usage.InputTokens != 11 || reply.Usage.OutputTokens != 7 || reply.Usage.TotalTokens != 18 || rec.usage == nil {
				t.Errorf("usage %+v / %+v, want the upstream's 11 in, 7 out", reply.Usage, rec.usage)
			}
		})
	}
}

func TestCompactWithoutASummaryFails(t *testing.T) {
	srv := agtest.New(t)
	srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ agtest.Request) { agtest.JSONText(w, "  ") }
	var rec compactRecorder
	err := compactTo(context.Background(), compactCall(srv, "gemini-3.8-flash-high"), &rec)
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeRequest || !strings.Contains(e.Message, "no compaction summary") {
		t.Errorf("error = %v; want an upstream error on the request saying no summary was written", err)
	}
	if rec.body.Len() != 0 {
		t.Errorf("reply %s was written for a failed compaction", rec.body.String())
	}
}
