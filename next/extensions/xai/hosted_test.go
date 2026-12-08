package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/conformance"
	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/format/openairesponses"
	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

func sentBody(t *testing.T, req llm.Request) (map[string]any, *llm.Translation) {
	t.Helper()
	body, tr, err := buildBody(req)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	return m, tr
}

func responsesWith(t *testing.T, model, rest string) llm.Request {
	t.Helper()
	req, err := openairesponses.ParseRequest([]byte(`{"model":"` + model + `","input":"hi",` + rest + `}`))
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func toolJSON(t *testing.T, m map[string]any) string {
	t.Helper()
	b, _ := json.Marshal(m["tools"])
	return string(b)
}

func TestWebSearchUnsupportedFieldsStripped(t *testing.T) {
	m, tr := sentBody(t, responsesWith(t, "grok-4.6", `"tools":[{"type":"web_search","external_web_access":true,"search_context_size":"high",
		"filters":{"allowed_domains":["example.com"]},"user_location":{"type":"approximate","country":"US"},"search_content_types":["text"],"enable_image_search":true}]`))
	sameJSON(t, "tools", []byte(toolJSON(t, m)), `[{"type":"web_search","filters":{"allowed_domains":["example.com"]},
		"user_location":{"type":"approximate","country":"US"},"search_content_types":["text"],"enable_image_search":true}]`)
	if d := tr.DroppedPaths(); !slices.Equal(d, []string{"tools[0].external_web_access", "tools[0].search_context_size"}) {
		t.Errorf("dropped %q", d)
	}
}

func TestWebSearchBlockedDomainsBecomeExcluded(t *testing.T) {
	m, _ := sentBody(t, responsesWith(t, "grok-4.6", `"tools":[{"type":"web_search","filters":{"blocked_domains":["a.com"]}}]`))
	sameJSON(t, "tools", []byte(toolJSON(t, m)), `[{"type":"web_search","filters":{"excluded_domains":["a.com"]}}]`)
}

func TestToolSearchDropped(t *testing.T) {
	m, tr := sentBody(t, responsesWith(t, "grok-4.6", `"tools":[{"type":"tool_search"},{"type":"function","name":"f","parameters":{"type":"object"}}]`))
	if got := toolJSON(t, m); strings.Contains(got, "tool_search") || !strings.Contains(got, `"name":"f"`) {
		t.Errorf("tools = %s", got)
	}
	if d := tr.DroppedPaths(); !slices.Equal(d, []string{"tools[0]"}) {
		t.Errorf("dropped %q", d)
	}
	m, _ = sentBody(t, responsesWith(t, "grok-4.6", `"tools":[{"type":"tool_search"}],"tool_choice":"auto","parallel_tool_calls":true`))
	for _, f := range []string{"tools", "tool_choice", "parallel_tool_calls"} {
		if _, ok := m[f]; ok {
			t.Errorf("%s kept with no tool left", f)
		}
	}
}

func TestImageGenerationToolByModel(t *testing.T) {
	for model, want := range map[string]bool{
		"grok-4.7":                   true,
		"grok-4.7-build-fast":        true,
		"grok-4.6":                   true,
		"grok-5":                     true,
		"grok-5.1-fast":              true,
		"xai/grok-4.6":               true,
		"GROK-4.6":                   true,
		"grok-4.5":                   false,
		"grok-4.3":                   false,
		"grok-4.20-0309-reasoning":   false,
		"grok-4.20-multi-agent-0309": false,
		"grok-build-0.1":             false,
		"grok-composer-2.5-fast":     false,
		"grok-3-mini":                false,
		"grok-4":                     false,
		"other-model":                false,
	} {
		m, tr := sentBody(t, responsesWith(t, model, `"tools":[{"type":"image_generation"},{"type":"function","name":"f","parameters":{"type":"object"}}]`))
		has := strings.Contains(toolJSON(t, m), "image_generation")
		if has != want {
			t.Errorf("%s: image_generation sent = %v, want %v", model, has, want)
		}
		if dropped := tr.Dropped(); dropped == want {
			t.Errorf("%s: dropped = %v", model, dropped)
		}
	}
}

func TestOrphanedHostedChoiceRemoved(t *testing.T) {
	m, _ := sentBody(t, responsesWith(t, "grok-4.5", `"tools":[{"type":"image_generation"},{"type":"function","name":"f","parameters":{"type":"object"}}],"tool_choice":{"type":"image_generation"}`))
	if _, ok := m["tool_choice"]; ok {
		t.Errorf("tool_choice kept for a tool that was dropped: %v", m["tool_choice"])
	}
	m, _ = sentBody(t, responsesWith(t, "grok-4.5", `"tools":[{"type":"image_generation"},{"type":"function","name":"f","parameters":{"type":"object"}}],
		"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"image_generation"},{"type":"function","name":"f"}]}`))
	choice, _ := m["tool_choice"].(map[string]any)
	allowed, _ := choice["tools"].([]any)
	if len(allowed) != 1 {
		t.Errorf("allowed_tools = %v, want only f", allowed)
	}
}

func TestForcedHostedChoiceRewrittenWithoutInjection(t *testing.T) {
	for _, tc := range []struct{ name, rest, tools, choice string }{
		{"web_search", `"tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"web_search"}],"tool_choice":{"type":"web_search"}`, `[{"type":"web_search"}]`, `"required"`},
		{"image_generation", `"tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"image_generation"}],"tool_choice":{"type":"image_generation"}`, `[{"type":"image_generation"}]`, `"required"`},
		{"allowed hosted only auto", `"tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"web_search"}],"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"web_search"}]}`, `[{"type":"web_search"}]`, `"auto"`},
		{"allowed hosted only required", `"tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"web_search"}],"tool_choice":{"type":"allowed_tools","mode":"required","tools":[{"type":"web_search"}]}`, `[{"type":"web_search"}]`, `"required"`},
		{"allowed mixed", `"tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"web_search"}],"tool_choice":{"type":"allowed_tools","mode":"auto","tools":[{"type":"web_search"},{"type":"function","name":"f"}]}`, ``, `{"mode":"auto","tools":[{"name":"f","type":"function"}],"type":"allowed_tools"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, _ := sentBody(t, responsesWith(t, "grok-4.7", tc.rest))
			choice, _ := json.Marshal(m["tool_choice"])
			if string(choice) != tc.choice {
				t.Errorf("tool_choice = %s, want %s", choice, tc.choice)
			}
			if tc.tools != "" {
				sameJSON(t, "tools", []byte(toolJSON(t, m)), tc.tools)
			}
		})
	}
}

func TestInjectSearchLeavesRewrittenChoiceAlone(t *testing.T) {
	req := responsesWith(t, "grok-4.7", `"tools":[{"type":"function","name":"f","parameters":{"type":"object"}},{"type":"web_search"}],"tool_choice":{"type":"web_search"}`)
	body, _, _, err := buildRequest(req, true)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	sameJSON(t, "tools", []byte(toolJSON(t, m)), `[{"type":"web_search"}]`)
	if m["tool_choice"] != "required" {
		t.Errorf("tool_choice = %v", m["tool_choice"])
	}
}

func TestClientWebSearchFunctionAliased(t *testing.T) {
	req := responsesWith(t, "grok-4.7", `"tools":[{"type":"function","name":"web_search","parameters":{"type":"object"}},{"type":"function","name":"clientfn_web_search","parameters":{"type":"object"}}],
		"tool_choice":{"type":"function","name":"web_search"},
		"input":[{"type":"function_call","call_id":"c1","name":"web_search","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"ok"}]`)
	m, _ := sentBody(t, req)
	if got := toolJSON(t, m); !strings.Contains(got, `"name":"clientfn_web_search_1"`) || strings.Contains(got, `"name":"web_search"`) {
		t.Errorf("tools = %s", got)
	}
	if choice, _ := json.Marshal(m["tool_choice"]); string(choice) != `{"name":"clientfn_web_search_1","type":"function"}` {
		t.Errorf("tool_choice = %s", choice)
	}
	input, _ := json.Marshal(m["input"])
	if !strings.Contains(string(input), `"name":"clientfn_web_search_1"`) || strings.Contains(string(input), `"name":"web_search"`) {
		t.Errorf("input = %s", input)
	}
}

func TestHostedWebSearchBesideClientFunctionOfOtherName(t *testing.T) {
	m, _ := sentBody(t, responsesWith(t, "grok-4.7", `"tools":[{"type":"web_search"},{"type":"function","name":"lookup","parameters":{"type":"object"}}]`))
	if got := toolJSON(t, m); strings.Contains(got, "clientfn") {
		t.Errorf("tools = %s", got)
	}
}

func TestChatFunctionNamedWebSearchRoundTrip(t *testing.T) {
	chatReq, err := openaichat.ParseRequest([]byte(`{"model":"grok-4.7","messages":[{"role":"user","content":"find it"}],
		"tools":[{"type":"function","function":{"name":"web_search","parameters":{"type":"object"}}}],"tool_choice":{"type":"function","function":{"name":"web_search"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	manifest := conformance.BuildExtension(t, "pluxy-extension.json", ".")
	ext, err := host.Start(manifest, host.Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ext.Stop)
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "json", true: "stream"}[stream], func(t *testing.T) {
			req := chatReq
			req.Stream = stream
			var received map[string]any
			srv := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(raw, &received)
				call := `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"clientfn_web_search","arguments":"{\"q\":\"x\"}","status":"completed"}`
				if !stream {
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"id":"resp_1","object":"response","model":"grok-4.7","status":"completed","output":[`+call+`],"usage":{"input_tokens":1,"output_tokens":1}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				added := strings.Replace(strings.Replace(call, `"arguments":"{\"q\":\"x\"}"`, `"arguments":""`, 1), `"completed"`, `"in_progress"`, 1)
				for _, ev := range []string{
					`{"type":"response.created","response":{"id":"resp_1","object":"response","model":"grok-4.7","status":"in_progress","output":[]}}`,
					`{"type":"response.output_item.added","output_index":0,"item":` + added + `}`,
					`{"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{\"q\":\"x\"}"}`,
					`{"type":"response.function_call_arguments.done","output_index":0,"item_id":"fc_1","name":"clientfn_web_search","arguments":"{\"q\":\"x\"}"}`,
					`{"type":"response.output_item.done","output_index":0,"item":` + call + `}`,
					`{"type":"response.completed","response":{"id":"resp_1","object":"response","model":"grok-4.7","status":"completed","output":[` + call + `],"usage":{"input_tokens":1,"output_tokens":1}}}`,
				} {
					io.WriteString(w, "data: "+ev+"\n\n")
				}
			})))
			defer srv.Close()
			set, _ := json.Marshal(map[string]any{"base_url": srv.URL})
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
					break
				}
			}
			if got := toolJSON(t, received); !strings.Contains(got, `"name":"clientfn_web_search"`) {
				t.Errorf("upstream tools = %s, want the alias", got)
			}
			if choice, _ := json.Marshal(received["tool_choice"]); !strings.Contains(string(choice), `"name":"clientfn_web_search"`) {
				t.Errorf("upstream tool_choice = %s", choice)
			}
			named := false
			for _, ev := range events {
				if strings.Contains(string(ev.Raw), "clientfn_web_search") {
					t.Errorf("%s event leaks the alias: %s", ev.Type, ev.Raw)
				}
				if ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
					named = named || ev.Item.Name == "web_search"
					if ev.Item.Name != "web_search" {
						t.Errorf("tool call named %q", ev.Item.Name)
					}
				}
			}
			if !named {
				t.Error("no tool call event carried the restored name")
			}
		})
	}
}

func TestWebSearchFromOtherFormats(t *testing.T) {
	t.Run("claude WebSearch tool", func(t *testing.T) {
		req, err := anthropicmessages.ParseRequest([]byte(`{"model":"grok-4.7","max_tokens":9,"messages":[{"role":"user","content":"news"}],
			"tools":[{"type":"web_search_20250305","name":"web_search","max_uses":5,"allowed_domains":["example.com"],"user_location":{"type":"approximate","country":"US","city":"Austin"}}]}`))
		if err != nil {
			t.Fatal(err)
		}
		m, tr := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1 {
			t.Fatalf("tools = %s", toolJSON(t, m))
		}
		tool := tools[0].(map[string]any)
		if tool["type"] != "web_search" {
			t.Errorf("tool = %v", tool)
		}
		if filters, _ := json.Marshal(tool["filters"]); string(filters) != `{"allowed_domains":["example.com"]}` {
			t.Errorf("filters = %s", filters)
		}
		if loc, _ := json.Marshal(tool["user_location"]); string(loc) != `{"city":"Austin","country":"US","type":"approximate"}` {
			t.Errorf("user_location = %s", loc)
		}
		for _, p := range tr.DroppedPaths() {
			if strings.HasPrefix(p, "tools[0]") && p != "tools[0].max_uses" {
				t.Errorf("dropped %q", p)
			}
		}
	})
	t.Run("chat web_search_options", func(t *testing.T) {
		req, err := openaichat.ParseRequest([]byte(`{"model":"grok-4.7","messages":[{"role":"user","content":"news"}],
			"web_search_options":{"search_context_size":"high","user_location":{"type":"approximate","approximate":{"country":"US"}}}}`))
		if err != nil {
			t.Fatal(err)
		}
		m, _ := sentBody(t, req)
		tools, _ := m["tools"].([]any)
		if len(tools) != 1 || tools[0].(map[string]any)["type"] != "web_search" {
			t.Fatalf("tools = %s", toolJSON(t, m))
		}
		if _, ok := tools[0].(map[string]any)["search_context_size"]; ok {
			t.Errorf("search_context_size reached xAI: %v", tools[0])
		}
	})
}

func TestWebSearchRejectPolicy(t *testing.T) {
	req := responsesWith(t, "grok-4.7", `"tools":[{"type":"web_search","search_context_size":"low"}]`)
	req.DropPolicy = llm.DropReject
	_, _, _, err := buildRequest(req, false)
	if e, ok := err.(*llm.Error); !ok || e.Code != llm.CodeUnsupported || !slices.Equal(e.Dropped, []string{"tools[0].search_context_size"}) {
		t.Errorf("err = %v, want unsupported naming the field", err)
	}
}
