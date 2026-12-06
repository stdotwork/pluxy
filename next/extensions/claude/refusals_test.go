package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func fakeAccount(srv *claudetest.Server) protocol.Account {
	return protocol.Account{ID: "claude", Settings: srv.Settings(""),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
}

func responsesRequest(t *testing.T, raw string) llm.Request {
	t.Helper()
	req, err := openairesponses.ParseRequest([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return roundTripRequest(t, req)
}

func claudeRequest(model, body string) llm.Request {
	return llm.Request{Model: model, Native: &llm.Native{Format: llm.FormatAnthropicMessages, Body: json.RawMessage(body)}}
}

func sentBody(t *testing.T, srv *claudetest.Server) (map[string]json.RawMessage, http.Header) {
	t.Helper()
	reqs := srv.Requests()
	if len(reqs) == 0 {
		t.Fatal("the upstream got no request")
	}
	last := reqs[len(reqs)-1]
	var m map[string]json.RawMessage
	if err := json.Unmarshal(last.Body, &m); err != nil {
		t.Fatalf("upstream body %s: %v", last.Body, err)
	}
	return m, last.Header
}

func translationLosses(evs []llm.Event) []string {
	for _, ev := range evs {
		if ev.Type == llm.EventResponseStart && ev.Response != nil && ev.Response.Translation != nil {
			var out []string
			for _, l := range ev.Response.Translation.Losses {
				out = append(out, l.Kind+" "+l.Path)
			}
			return out
		}
	}
	return nil
}

const mergeRequestsSchema = `{"type":"object","properties":{"not[labels]":{"type":"string"},"state":{"type":"string"}},"required":["not[labels]"]}`

func TestRefusedPropertyNamesThroughExtension(t *testing.T) {
	for _, c := range []struct {
		name string
		req  func(t *testing.T) llm.Request
	}{
		{"responses", func(t *testing.T) llm.Request {
			return responsesRequest(t, `{"model":"claude-opus-5-5","input":"list","tools":[{"type":"function","name":"list_merge_requests","description":"List merge requests.","parameters":`+mergeRequestsSchema+`}]}`)
		}},
		{"claude", func(t *testing.T) llm.Request {
			return claudeRequest("claude-opus-5-5", `{"model":"claude-opus-5-5","max_tokens":256,"messages":[{"role":"user","content":"list"}],"tools":[{"name":"list_merge_requests","description":"List merge requests.","strict":true,"input_schema":`+mergeRequestsSchema+`}]}`)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := claudetest.New(t)
			srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"toolu_1","name":"list_merge_requests","input":{"not[labels]":"bug","state":"opened"}}],"stop_reason":"tool_use","stop_sequence":null,"usage":{"input_tokens":5,"output_tokens":5}}`)
			}
			evs := events(t, startExtension(t).Generate(context.Background(), fakeAccount(srv), c.req(t)))
			if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
				t.Fatalf("call ended with %+v, want finish", last)
			}
			sent, _ := sentBody(t, srv)
			var tools []struct {
				Name        string          `json:"name"`
				Description string          `json:"description"`
				InputSchema json.RawMessage `json:"input_schema"`
				Strict      *bool           `json:"strict"`
			}
			_ = json.Unmarshal(sent["tools"], &tools)
			if len(tools) != 1 || string(tools[0].InputSchema) != `{"type":"object"}` || tools[0].Strict != nil ||
				!strings.HasPrefix(tools[0].Description, "List merge requests.\n\n") || !strings.Contains(tools[0].Description, `"not[labels]"`) {
				t.Fatalf("upstream tools = %s, want an open schema with the original in the description", sent["tools"])
			}
			var name, input string
			for _, ev := range evs {
				switch {
				case ev.Type == llm.EventItemStart && ev.Item != nil && ev.Item.Kind == llm.ItemToolCall:
					name = ev.Item.Name
				case ev.Type == llm.EventToolInputDelta:
					input += ev.Delta
				}
			}
			if name != "list_merge_requests" || !jsonEqual(json.RawMessage(input), json.RawMessage(`{"not[labels]":"bug","state":"opened"}`)) {
				t.Errorf("tool call %s(%s), want list_merge_requests with the original property names", name, input)
			}
			if losses := translationLosses(evs); !slices.Contains(losses, llm.LossApproximated+" tools[0].input_schema") {
				t.Errorf("losses = %v, want tools[0].input_schema approximated", losses)
			}
		})
	}
}

func TestMaxTokensClampedThroughExtension(t *testing.T) {
	for _, c := range []struct {
		name string
		req  func(t *testing.T) llm.Request
		want string
	}{
		{"responses", func(t *testing.T) llm.Request {
			return responsesRequest(t, `{"model":"claude-opus-4-6","input":"hi","max_output_tokens":500000}`)
		}, `128000`},
		{"claude", func(t *testing.T) llm.Request {
			return claudeRequest("claude-sonnet-4-5", `{"model":"claude-sonnet-4-5","max_tokens":500000,"thinking":{"type":"enabled","budget_tokens":100000},"messages":[{"role":"user","content":"hi"}]}`)
		}, `64000`},
		{"claude within the limit", func(t *testing.T) llm.Request {
			return claudeRequest("claude-sonnet-4-5", `{"model":"claude-sonnet-4-5","max_tokens":1000,"messages":[{"role":"user","content":"hi"}]}`)
		}, `1000`},
		{"unknown model", func(t *testing.T) llm.Request {
			return claudeRequest("claude-test", `{"model":"claude-test","max_tokens":500000,"messages":[{"role":"user","content":"hi"}]}`)
		}, `500000`},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := claudetest.New(t)
			evs := events(t, startExtension(t).Generate(context.Background(), fakeAccount(srv), c.req(t)))
			if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
				t.Fatalf("call ended with %+v, want finish", last)
			}
			sent, _ := sentBody(t, srv)
			if string(sent["max_tokens"]) != c.want {
				t.Errorf("upstream max_tokens = %s, want %s", sent["max_tokens"], c.want)
			}
			clamped := slices.Contains(translationLosses(evs), llm.LossApproximated+" max_tokens")
			if want := c.want != "1000" && c.want != "500000"; clamped != want {
				t.Errorf("max_tokens loss reported %v, want %v (%v)", clamped, want, translationLosses(evs))
			}
			if th := jsonObject(sent["thinking"]); th != nil && string(th["budget_tokens"]) != "63999" {
				t.Errorf("upstream thinking = %s, want budget_tokens 63999, below max_tokens", sent["thinking"])
			}
		})
	}
}

const signedThinkingTurn = `{"role":"assistant","content":[{"type":"thinking","thinking":"","signature":"EsigFromOpus"},{"type":"tool_use","id":`

func TestReplayedThinkingBindingThroughExtension(t *testing.T) {
	history := func(toolID string) string {
		id, _ := json.Marshal(toolID)
		return `[{"role":"user","content":"weather?"},` + signedThinkingTurn + string(id) + `,"name":"weather","input":{}}]},` +
			`{"role":"user","content":[{"type":"tool_result","tool_use_id":` + string(id) + `,"content":"Sunny"}]}]`
	}
	const drop = `{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"drop_block"}}`
	for _, c := range []struct {
		name     string
		req      func(t *testing.T) llm.Request
		want     string
		wantLoss bool
	}{
		{"claude body pluxy repaired", func(t *testing.T) llm.Request {
			return claudeRequest("claude-opus-5-5", `{"model":"claude-opus-5-5","max_tokens":256,"messages":`+history("call:1")+`}`)
		}, drop, true},
		{"claude body sent as is", func(t *testing.T) llm.Request {
			return claudeRequest("claude-opus-5-5", `{"model":"claude-opus-5-5","max_tokens":256,"messages":`+history("toolu_1")+`}`)
		}, "", false},
		{"claude body on opus 5", func(t *testing.T) llm.Request {
			return claudeRequest("claude-opus-5", `{"model":"claude-opus-5","max_tokens":256,"messages":`+history("call:1")+`}`)
		}, "", false},
		{"responses", func(t *testing.T) llm.Request {
			return responsesRequest(t, `{"model":"claude-sonnet-5-5","input":[{"type":"message","role":"user","content":"weather?"},`+
				`{"type":"reasoning","summary":[],"encrypted_content":"RXNpZ0Zyb21Tb25uZXQ="},`+
				`{"type":"function_call","call_id":"call_1","name":"weather","arguments":"{}"},`+
				`{"type":"function_call_output","call_id":"call_1","output":"Sunny"}],`+
				`"tools":[{"type":"function","name":"weather","parameters":{"type":"object"}}]}`)
		}, drop, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := claudetest.New(t)
			evs := events(t, startExtension(t).Generate(context.Background(), fakeAccount(srv), c.req(t)))
			if last := evs[len(evs)-1]; last.Type != llm.EventFinish {
				t.Fatalf("call ended with %+v, want finish", last)
			}
			sent, header := sentBody(t, srv)
			beta := strings.Contains(header.Get("Anthropic-Beta"), thinkingBindingBeta)
			if c.want == "" {
				if strings.Contains(string(sent["thinking"]), "block_binding") || beta {
					t.Errorf("upstream thinking = %s, beta %q; want no block_binding", sent["thinking"], header.Get("Anthropic-Beta"))
				}
			} else if !jsonEqual(sent["thinking"], json.RawMessage(c.want)) || !beta {
				t.Errorf("upstream thinking = %s, beta %q; want %s with %s", sent["thinking"], header.Get("Anthropic-Beta"), c.want, thinkingBindingBeta)
			}
			if got := slices.Contains(translationLosses(evs), llm.LossApproximated+" thinking.block_binding"); got != c.wantLoss {
				t.Errorf("block_binding loss reported %v, want %v (%v)", got, c.wantLoss, translationLosses(evs))
			}
		})
	}
}
