package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func compactionTurnRequest(stream string) string {
	return `{"model":"grok-4.6","stream":` + stream + `,"instructions":"You are a coding agent.","input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"List the files."}]},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"There is one file, a.txt."}]},` +
		`{"type":"compaction_trigger"}],"store":false}`
}

func TestCompactionTurnGoesToTheCompactEndpoint(t *testing.T) {
	for _, stream := range []string{"true", "false"} {
		t.Run("stream "+stream, func(t *testing.T) {
			r := newLiteRun(t)
			req, err := openairesponses.ParseRequest([]byte(compactionTurnRequest(stream)))
			if err != nil {
				t.Fatal(err)
			}
			account := protocol.Account{ID: "xai", Settings: r.srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: r.key}}
			s := r.ext.Generate(t.Context(), account, req)
			defer s.Close()
			agg := openairesponses.NewAggregator(req)
			for {
				ev := s.Next()
				if ev.Type == llm.EventError {
					t.Fatalf("the compaction turn failed: %+v", ev.Error)
				}
				agg.Add(ev)
				if ev.Terminal() {
					break
				}
			}

			reqs := r.srv.Requests()
			if len(reqs) != 1 || reqs[0].Method != "POST" || reqs[0].Path != "/v1/responses/compact" {
				t.Fatalf("upstream requests = %+v, want exactly one POST /v1/responses/compact", reqs)
			}
			up := reqs[0]
			if strings.Contains(string(up.Body), "compaction_trigger") {
				t.Errorf("upstream body %s still holds the trigger", up.Body)
			}
			if up.Header.Get("Authorization") != "Bearer "+r.key || up.Header.Get("User-Agent") != "pluxy-xai/"+version || up.Header.Get("Accept") != "application/json" {
				t.Errorf("upstream headers = %v, want the key, pluxy's own User-Agent and JSON", up.Header)
			}
			t.Logf("upstream: %s %s\nheaders: %v\nbody: %s", up.Method, up.Path, up.Header, up.Body)

			raw, err := agg.Response()
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Object string           `json:"object"`
				Status string           `json:"status"`
				Output []map[string]any `json:"output"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Object != "response" || got.Status != "completed" || len(got.Output) != 1 || got.Output[0]["type"] != "compaction" ||
				got.Output[0]["encrypted_content"] != xaitest.CompactionContent {
				t.Errorf("reply %s; want a completed response whose one output item is xAI's compaction item", raw)
			}
		})
	}
}

func TestPlainTurnStillGoesToResponses(t *testing.T) {
	r := newLiteRun(t)
	req, err := openairesponses.ParseRequest([]byte(`{"model":"grok-4.6","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	account := protocol.Account{ID: "xai", Settings: r.srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: r.key}}
	s := r.ext.Generate(t.Context(), account, req)
	defer s.Close()
	for {
		ev := s.Next()
		if ev.Type == llm.EventError {
			t.Fatalf("the turn failed: %+v", ev.Error)
		}
		if ev.Terminal() {
			break
		}
	}
	if reqs := r.srv.Requests(); len(reqs) != 1 || reqs[0].Path != "/v1/responses" {
		t.Errorf("upstream requests = %+v, want one POST /v1/responses", reqs)
	}
}
