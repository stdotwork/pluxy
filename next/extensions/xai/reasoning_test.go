package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type reasoningUpstream struct {
	*httptest.Server
	blob string
	mu   sync.Mutex
	sent [][]byte
}

func newReasoningUpstream(t *testing.T) *reasoningUpstream {
	b := make([]byte, 96)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	u := &reasoningUpstream{blob: base64.RawStdEncoding.EncodeToString(b)}
	u.Server = httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(u.serve)))
	t.Cleanup(u.Close)
	return u
}

func (u *reasoningUpstream) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.sent = append(u.sent, raw)
	u.mu.Unlock()
	var in struct {
		Stream bool `json:"stream"`
	}
	_ = json.Unmarshal(raw, &in)
	reasoning := `{"type":"reasoning","id":"rs_1","summary":[{"type":"summary_text","text":"Think."}],"encrypted_content":"` + u.blob + `"}`
	message := `{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Hi","annotations":[]}]}`
	response := `{"id":"resp_1","object":"response","model":"grok-4.7","status":"completed","output":[` + reasoning + `,` + message + `],"usage":{"input_tokens":1,"output_tokens":1}}`
	if !in.Stream {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, response)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	for _, ev := range []string{
		`{"type":"response.created","response":{"id":"resp_1","object":"response","model":"grok-4.7","status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[]}}`,
		`{"type":"response.reasoning_summary_text.delta","output_index":0,"item_id":"rs_1","summary_index":0,"delta":"Think."}`,
		`{"type":"response.output_item.done","output_index":0,"item":` + reasoning + `}`,
		`{"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","status":"in_progress","content":[]}}`,
		`{"type":"response.output_text.delta","output_index":1,"item_id":"msg_1","content_index":0,"delta":"Hi"}`,
		`{"type":"response.output_item.done","output_index":1,"item":` + message + `}`,
		`{"type":"response.completed","response":` + response + `}`,
	} {
		io.WriteString(w, "data: "+ev+"\n\n")
	}
}

func (u *reasoningUpstream) last(t *testing.T) []map[string]any {
	t.Helper()
	u.mu.Lock()
	defer u.mu.Unlock()
	var body struct {
		Input []map[string]any `json:"input"`
	}
	if err := json.Unmarshal(u.sent[len(u.sent)-1], &body); err != nil {
		t.Fatal(err)
	}
	return body.Input
}

func generateEvents(t *testing.T, ext *host.Extension, base string, req llm.Request) []llm.Event {
	t.Helper()
	set, _ := json.Marshal(map[string]any{"base_url": base})
	s := ext.Generate(t.Context(), protocol.Account{ID: "acct", Settings: set, Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "local-fixture"}}, req)
	defer s.Close()
	var events []llm.Event
	for {
		ev := s.Next()
		if ev.Type == llm.EventError {
			t.Fatal(ev.Error)
		}
		events = append(events, ev)
		if ev.Terminal() {
			return events
		}
	}
}

func TestGrokReasoningCarriedForClaudeCode(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	up := newReasoningUpstream(t)
	tagged := "grok#" + up.blob

	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "stream"}[stream], func(t *testing.T) {
			first, err := anthropicmessages.ParseRequest([]byte(`{"model":"grok-4.7","max_tokens":64,"stream":` + map[bool]string{false: "false", true: "true"}[stream] + `,
				"thinking":{"type":"enabled","budget_tokens":2048},"messages":[{"role":"user","content":"Hi"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			events := generateEvents(t, ext, up.URL, first)
			var reply string
			if stream {
				var out bytes.Buffer
				w := anthropicmessages.NewStreamWriter(&out)
				for _, ev := range events {
					if err := w.Write(ev); err != nil {
						t.Fatal(err)
					}
				}
				reply = out.String()
				if !strings.Contains(reply, `{"signature":"`+tagged+`","type":"signature_delta"}`) {
					t.Errorf("no signature_delta with the tagged Grok blob:\n%s", reply)
				}
			} else {
				a := anthropicmessages.NewAggregator()
				for _, ev := range events {
					a.Add(ev)
				}
				body, err := a.Response()
				if err != nil {
					t.Fatal(err)
				}
				reply = string(body)
				if !strings.Contains(reply, `"signature":"`+tagged+`"`) {
					t.Errorf("no thinking signature with the tagged Grok blob: %s", reply)
				}
			}

			second, err := anthropicmessages.ParseRequest([]byte(`{"model":"grok-4.7","max_tokens":64,"messages":[
				{"role":"user","content":"Hi"},
				{"role":"assistant","content":[{"type":"thinking","thinking":"Think.","signature":"` + tagged + `"},{"type":"text","text":"Hi"}]},
				{"role":"assistant","content":[{"type":"thinking","thinking":"Other.","signature":"other#` + up.blob + `"},{"type":"text","text":"Hm"}]},
				{"role":"user","content":"Again"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			generateEvents(t, ext, up.URL, second)
			var replayed []string
			for _, it := range up.last(t) {
				if it["type"] == "reasoning" {
					s, _ := it["encrypted_content"].(string)
					replayed = append(replayed, s)
				}
			}
			if len(replayed) != 1 || replayed[0] != up.blob {
				t.Errorf("reasoning sent to xAI %q, want only the untagged blob %q", replayed, up.blob)
			}
		})
	}
}

func TestGrokReasoningReachesResponsesClientUntagged(t *testing.T) {
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	up := newReasoningUpstream(t)
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "stream"}[stream], func(t *testing.T) {
			body := []byte(`{"model":"grok-4.7","input":"Hi","stream":` + map[bool]string{false: "false", true: "true"}[stream] + `}`)
			req, err := openairesponses.ParseRequest(body)
			if err != nil {
				t.Fatal(err)
			}
			req.Native = &llm.Native{Format: llm.FormatOpenAIResponses, Body: body}
			events := generateEvents(t, ext, up.URL, req)
			var out bytes.Buffer
			if stream {
				w := openairesponses.NewStreamWriter(&out, req)
				for _, ev := range events {
					if err := w.Write(ev); err != nil {
						t.Fatal(err)
					}
				}
			} else {
				a := openairesponses.NewAggregator(req)
				for _, ev := range events {
					a.Add(ev)
				}
				b, err := a.Response()
				if err != nil {
					t.Fatal(err)
				}
				out.Write(b)
			}
			if !strings.Contains(out.String(), `"encrypted_content":"`+up.blob+`"`) || strings.Contains(out.String(), "grok#") {
				t.Errorf("Responses reply does not carry the blob as xAI sent it:\n%s", out.String())
			}
		})
	}
}
