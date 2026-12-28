package main

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestFitEffort(t *testing.T) {
	for _, tc := range []struct {
		name, model, body, suffix, want, loss string
	}{
		{"kept", "grok-4.6", `{"reasoning":{"effort":"high"}}`, "", `{"reasoning":{"effort":"high"}}`, ""},
		{"above the top", "grok-4.5", `{"reasoning":{"effort":"xhigh"}}`, "", `{"reasoning":{"effort":"high"}}`, llm.LossApproximated},
		{"max on the top", "grok-4.7", `{"reasoning":{"effort":"max"}}`, "", `{"reasoning":{"effort":"xhigh"}}`, llm.LossApproximated},
		{"none on a model that reasons", "grok-4.7", `{"reasoning":{"effort":"none"}}`, "", `{"reasoning":{"effort":"low"}}`, llm.LossApproximated},
		{"none where it is a level", "grok-4.3", `{"reasoning":{"effort":"none"}}`, "", `{"reasoning":{"effort":"none"}}`, ""},
		{"minimal below the lowest", "grok-4.6", `{"reasoning":{"effort":"minimal"}}`, "", `{"reasoning":{"effort":"low"}}`, llm.LossApproximated},
		{"minimal is not none", "grok-4.3", `{"reasoning":{"effort":"minimal"}}`, "", `{"reasoning":{"effort":"low"}}`, llm.LossApproximated},
		{"auto leaves it to the model", "grok-4.6", `{"reasoning":{"effort":"auto"}}`, "", `{}`, ""},
		{"auto keeps the other reasoning fields", "grok-4.6", `{"reasoning":{"effort":"auto","summary":"auto"}}`, "", `{"reasoning":{"summary":"auto"}}`, ""},
		{"a model without levels", "grok-4.20-0309-reasoning", `{"reasoning":{"effort":"high"}}`, "", `{}`, llm.LossDropped},
		{"a model that does not reason", "grok-4.20-0309-non-reasoning", `{"reasoning":{"effort":"none","summary":"auto"}}`, "", `{"reasoning":{"summary":"auto"}}`, llm.LossDropped},
		{"a model the lists do not know", "grok-9", `{"reasoning":{"effort":"xhigh"}}`, "", `{"reasoning":{"effort":"xhigh"}}`, ""},
		{"auto on a model the lists do not know", "grok-9", `{"reasoning":{"effort":"auto"}}`, "", `{}`, ""},
		{"a model without capabilities", "grok-composer-2.5-fast", `{"reasoning":{"effort":"high"}}`, "", `{"reasoning":{"effort":"high"}}`, ""},
		{"a level the lists do not name", "grok-4.6", `{"reasoning":{"effort":"extreme"}}`, "", `{"reasoning":{"effort":"extreme"}}`, ""},
		{"no effort", "grok-4.6", `{"input":[]}`, "", `{"input":[]}`, ""},
		{"the name's level wins", "grok-4.6", `{"reasoning":{"effort":"low"}}`, "xhigh", `{"reasoning":{"effort":"xhigh"}}`, ""},
		{"the name's level is fitted", "grok-4.5", `{"input":[]}`, "xhigh", `{"input":[],"reasoning":{"effort":"high"}}`, llm.LossApproximated},
		{"suffix fits the original effort", "grok-4.5", `{"reasoning": {"effort":"high"}}`, "xhigh", `{"reasoning": {"effort":"high"}}`, llm.LossApproximated},
		{"suffix dropped without an original effort", "grok-4.20-0309-reasoning", `{"input": []}`, "high", `{"input": []}`, llm.LossDropped},
		{"auto without an original effort", "grok-4.5", `{"input": []}`, "auto", `{"input": []}`, ""},
		{"the name's budget", "grok-4.6", `{"input":[]}`, "8192", `{"input":[],"reasoning":{"effort":"medium"}}`, ""},
		{"the name's auto", "grok-4.6", `{"reasoning":{"effort":"high"}}`, "auto", `{}`, ""},
		{"the name's none", "grok-4.5", `{"reasoning":{"effort":"high"}}`, "none", `{"reasoning":{"effort":"low"}}`, llm.LossApproximated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := llm.Request{Model: tc.model, Options: llm.Options{ThinkingSuffix: tc.suffix}}
			got, losses, err := fitEffort([]byte(tc.body), "no-such-account", req)
			if err != nil {
				t.Fatal(err)
			}
			sameJSON(t, "body", got, tc.want)
			if tc.body == tc.want && string(got) != tc.body {
				t.Errorf("body rewritten from %q to %q", tc.body, got)
			}
			switch {
			case tc.loss == "" && len(losses) != 0:
				t.Errorf("losses = %+v, want none", losses)
			case tc.loss != "" && (len(losses) != 1 || losses[0].Kind != tc.loss || losses[0].Path != "reasoning.effort"):
				t.Errorf("losses = %+v, want one %s on reasoning.effort", losses, tc.loss)
			}
		})
	}
}

type effortRun struct {
	*liteRun
	account protocol.Account
	models  *protocol.ModelList
}

func newEffortRun(t *testing.T, login bool, list string) *effortRun {
	t.Helper()
	r := &effortRun{liteRun: newLiteRun(t)}
	r.srv.ListModels = true
	if list != "" {
		r.srv.Answer = func(w http.ResponseWriter, req *http.Request) bool {
			if req.URL.Path != "/v1/models" {
				return false
			}
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, list)
			return true
		}
	}
	cred := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: r.key}
	if login {
		cred = &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: r.key}
	}
	r.account = protocol.Account{ID: "efforts", Settings: r.srv.Settings(), Credential: cred}
	got, err := r.ext.Models(t.Context(), r.account)
	if err != nil {
		t.Fatal(err)
	}
	if got.From != protocol.ModelListFromAccount {
		t.Fatalf("the model list came from %q, want account", got.From)
	}
	r.models = got
	return r
}

func (r *effortRun) effort(t *testing.T, req llm.Request) (reasoning any, losses []llm.Loss) {
	t.Helper()
	if model, suffix := llm.SplitThinkingSuffix(req.Model); suffix != "" {
		req.Model, req.Options.ThinkingSuffix, req.Options.ReasoningEffort = model, suffix, llm.ThinkingEffort(suffix)
	}
	before := len(r.srv.Requests())
	r.srv.Generate = func(w http.ResponseWriter, _ *http.Request, _ xaitest.Request) { xaitest.JSONText(w, "ok") }
	send := r.ext.Generate
	if req.Native != nil && req.Native.Format == llm.FormatOpenAIResponsesCompact {
		send = r.ext.Endpoint
	}
	s := send(t.Context(), r.account, req)
	defer s.Close()
	for {
		ev := s.Next()
		switch {
		case ev.Type == llm.EventError:
			t.Fatal(ev.Error)
		case ev.Type == llm.EventResponseStart && ev.Response != nil && ev.Response.Translation != nil:
			losses = ev.Response.Translation.Losses
		}
		if ev.Terminal() {
			break
		}
	}
	sent := r.srv.Requests()
	if len(sent) != before+1 {
		t.Fatalf("%d requests reached the fake, want 1", len(sent)-before)
	}
	var body map[string]any
	if err := json.Unmarshal(sent[before].Body, &body); err != nil {
		t.Fatal(err)
	}
	return body["reasoning"], losses
}

func parseChat(t *testing.T, body string) llm.Request {
	t.Helper()
	req, err := openaichat.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestEffortFollowsThePulledModels(t *testing.T) {
	for _, login := range []bool{false, true} {
		name := "api key"
		if login {
			name = "sign-in"
		}
		t.Run(name, func(t *testing.T) {
			r := newEffortRun(t, login, "")
			for _, tc := range []struct {
				name string
				req  llm.Request
				want any
			}{
				{"chat effort above the top of the model", parseChat(t, `{"model":"grok-4.5","reasoning_effort":"xhigh","messages":[{"role":"user","content":"hi"}]}`), map[string]any{"effort": "high"}},
				{"chat name suffix above the top of the model", parseChat(t, `{"model":"grok-4.5(xhigh)","messages":[{"role":"user","content":"hi"}]}`), map[string]any{"effort": "high"}},
				{"chat name suffix on the top", parseChat(t, `{"model":"grok-4.7(xhigh)","messages":[{"role":"user","content":"hi"}]}`), map[string]any{"effort": "xhigh"}},
				{"chat on a model without effort", parseChat(t, `{"model":"grok-4.20-0309-non-reasoning","reasoning_effort":"high","messages":[{"role":"user","content":"hi"}]}`), nil},
				{"responses effort on the top", responsesRequest(t, `{"model":"grok-4.5","reasoning":{"effort":"xhigh"},"input":"hi"}`), map[string]any{"effort": "high"}},
				{"responses name suffix over its own effort", responsesRequest(t, `{"model":"grok-4.7(low)","reasoning":{"effort":"xhigh"},"input":"hi"}`), map[string]any{"effort": "low"}},
				{"messages thinking disabled", messagesRequest(t, `{"model":"grok-4.7","max_tokens":10,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`), map[string]any{"effort": "low"}},
				{"messages thinking disabled where none is a level", messagesRequest(t, `{"model":"grok-4.3","max_tokens":10,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"hi"}]}`), map[string]any{"effort": "none"}},
				{"messages adaptive thinking on grok-4.5", messagesRequest(t, `{"model":"grok-4.5","max_tokens":10,"thinking":{"type":"adaptive"},"messages":[{"role":"user","content":"hi"}]}`), map[string]any{"effort": "high"}},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got, _ := r.effort(t, tc.req)
					if !jsonEqual(got, tc.want) {
						t.Errorf("reasoning sent = %v, want %v", got, tc.want)
					}
				})
			}
		})
	}
}

func TestEffortReportsWhatItChanged(t *testing.T) {
	r := newEffortRun(t, false, "")
	req := parseChat(t, `{"model":"grok-4.5","reasoning_effort":"xhigh","messages":[{"role":"user","content":"hi"}]}`)
	req.DropPolicy = llm.DropReject
	_, losses := r.effort(t, req)
	if len(losses) != 1 || losses[0].Kind != llm.LossApproximated || losses[0].Path != "reasoning.effort" {
		t.Errorf("losses = %+v, want one approximation of reasoning.effort", losses)
	}
}

func TestEffortDropPolicy(t *testing.T) {
	r := newEffortRun(t, false, "")
	for _, format := range []string{llm.FormatOpenAIResponses, llm.FormatOpenAIResponsesCompact} {
		t.Run(format, func(t *testing.T) {
			req := responsesRequest(t, `{"model":"grok-4.20-0309-reasoning","input":"hi","reasoning":{"effort":"high"}}`)
			req.DropPolicy = llm.DropReject
			send := r.ext.Generate
			if format == llm.FormatOpenAIResponsesCompact {
				req.Native.Format = format
				send = r.ext.Endpoint
			}
			before := len(r.srv.Requests())
			s := send(t.Context(), r.account, req)
			defer s.Close()
			ev := s.Next()
			if ev.Type != llm.EventError || ev.Error == nil || ev.Error.Code != llm.CodeUnsupported || ev.Error.Status != http.StatusBadRequest || !slices.Equal(ev.Error.Dropped, []string{"reasoning.effort"}) {
				t.Errorf("first event = %s, error = %#v, want 400 unsupported naming reasoning.effort", ev.Type, ev.Error)
			}
			if n := len(r.srv.Requests()) - before; n != 0 {
				t.Errorf("%d requests reached the fake, want none", n)
			}
			req.DropPolicy = llm.DropReport
			sent, losses := r.effort(t, req)
			if sent != nil || len(losses) != 1 || losses[0].Kind != llm.LossDropped || losses[0].Path != "reasoning.effort" {
				t.Errorf("reasoning = %v, losses = %+v, want reasoning omitted and reasoning.effort reported dropped", sent, losses)
			}
		})
	}
}

func TestEffortUsesTheAccountsOwnLevels(t *testing.T) {
	list := `{"object":"list","data":[{"id":"grok-4.7","aliases":["grok-4.7-latest"],"object":"model","owned_by":"xai","context_length":500000,` +
		`"capabilities":{"reasoning_effort":["low","high"],"default_reasoning_effort":"high"}},` +
		`{"id":"Grok-Mixed","aliases":["grok-latest"],"object":"model","capabilities":{"reasoning_effort":["low","high"]}}]}`
	r := newEffortRun(t, false, list)
	modelByID(t, r.models, "Grok-Mixed")
	for _, tc := range []struct{ model, effort, want string }{
		{"grok-4.7", "medium", "low"},
		{"grok-4.7", "xhigh", "high"},
		{"grok-4.7-latest", "xhigh", "high"},
		{"Grok-Mixed", "xhigh", "high"},
		{"grok-latest", "xhigh", "high"},
		{"grok-4.6", "xhigh", "xhigh"},
	} {
		got, _ := r.effort(t, parseChat(t, `{"model":"`+tc.model+`","reasoning_effort":"`+tc.effort+`","messages":[{"role":"user","content":"hi"}]}`))
		if !jsonEqual(got, map[string]any{"effort": tc.want}) {
			t.Errorf("%s with %s sent %v, want %s", tc.model, tc.effort, got, tc.want)
		}
	}
}

func responsesRequest(t *testing.T, body string) llm.Request {
	t.Helper()
	req, err := openairesponses.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func messagesRequest(t *testing.T, body string) llm.Request {
	t.Helper()
	req, err := anthropicmessages.ParseRequest([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
