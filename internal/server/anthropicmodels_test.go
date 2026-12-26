package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

var anthropicHeaders = map[string]string{"X-Api-Key": "k", "Anthropic-Version": "2023-06-01"}

func listedHandler(t *testing.T, models ...protocol.Model) http.Handler {
	t.Helper()
	return listHandler(t, &protocol.ModelList{OwnedBy: "anthropic", From: protocol.ModelListFromAccount, Models: models})
}

func listHandler(t *testing.T, list *protocol.ModelList) http.Handler {
	t.Helper()
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("a model list reached an account")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	router, err := route.New(route.Config{}, []route.Account{{ID: "work", Extension: "pluxy/claude"}}, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	router.UseCatalog(func(context.Context, route.Account, *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		return list, nil
	})
	return NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen}}, nil)
}

func nativeEntry(entry string) *protocol.NativeModel {
	return &protocol.NativeModel{Format: protocol.NativeModelsAnthropic, Entry: json.RawMessage(entry)}
}

func unix(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

const listedCapabilities = `{"batch":{"supported":true},"citations":{"supported":true},"code_execution":{"supported":true},
 "context_management":{"clear_thinking_20251015":{"supported":true},"clear_tool_uses_20250919":{"supported":true},"compact_20260112":null,"supported":true},
 "effort":{"high":{"supported":true},"low":{"supported":true},"max":{"supported":true},"medium":{"supported":true},"supported":true,"xhigh":null},
 "image_input":{"supported":true},"pdf_input":{"supported":true},
 "server_tools":{"code_execution":{"supported":true},"supported":true,"web_search":{"supported":true}},
 "structured_outputs":{"supported":true},
 "thinking":{"supported":true,"types":{"adaptive":{"supported":true},"between_tools":{"supported":false},"disabled":{"supported":true},"enabled":{"supported":false}}},
 "some_later_capability":{"supported":true}}`

func listedModels() []protocol.Model {
	return []protocol.Model{
		{ID: "plain"},
		{ID: "claude-old", DisplayName: "Claude Old", Created: unix("2025-01-01T00:00:00Z"), ContextLength: 200000, MaxCompletionTokens: 64000,
			Capabilities: &protocol.ModelCapabilities{Tools: true, DeprecatedAt: unix("2026-10-01T00:00:00Z")},
			Native: nativeEntry(`{"type":"model","id":"claude-old","capabilities":null,"lifecycle":"deprecated",
				"deprecated_at":"2026-10-01T00:00:00Z","retires_at":"2027-04-01T00:00:00Z","line":"sonnet"}`)},
		{ID: "gpt-x", Created: unix("2026-06-01T00:00:00Z"), ContextLength: 400000, MaxCompletionTokens: 128000,
			Capabilities: &protocol.ModelCapabilities{Tools: true, StructuredOutput: true, Vision: true, Reasoning: true, ReasoningLevels: []string{"minimal", "low", "high"}}},
		{ID: "claude-new", DisplayName: "Claude New", Description: "The newest", Created: unix("2020-01-01T00:00:00Z"), ContextLength: 1000000, MaxCompletionTokens: 128000,
			Capabilities: &protocol.ModelCapabilities{Vision: true, DeprecatedAt: unix("2026-11-15T00:00:00Z")},
			Native: nativeEntry(`{"type":"model","id":"claude-new","created_at":"2026-11-01T00:00:00Z","lifecycle":"active","deprecated_at":null,"retires_at":null,"line":"opus",
				"capabilities":` + listedCapabilities + `}`)},
		{ID: "claude-gone", Created: unix("2024-01-01T00:00:00Z"),
			Native: nativeEntry(`{"type":"model","id":"claude-gone","lifecycle":"retired","deprecated_at":"2025-01-01T00:00:00Z","retires_at":"2025-06-01T00:00:00Z","line":"haiku"}`)},
	}
}

type anthropicPage struct {
	Data    []map[string]json.RawMessage `json:"data"`
	HasMore bool                         `json:"has_more"`
	FirstID *string                      `json:"first_id"`
	LastID  *string                      `json:"last_id"`
}

func (p anthropicPage) ids() []string {
	out := []string{}
	for _, m := range p.Data {
		var id string
		_ = json.Unmarshal(m["id"], &id)
		out = append(out, id)
	}
	return out
}

func getAnthropicPage(t *testing.T, h http.Handler, query string) anthropicPage {
	t.Helper()
	w := do(h, http.MethodGet, "/v1/models"+query, "", anthropicHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /v1/models%s: status %d: %s", query, w.Code, w.Body)
	}
	var p anthropicPage
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatalf("GET /v1/models%s: %v: %s", query, err, w.Body)
	}
	return p
}

func sameJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: %v: %s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: want: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s = %s\nwant %s", what, got, want)
	}
}

func TestAnthropicModelListFollowsTheModelsAPI(t *testing.T) {
	h := listedHandler(t, listedModels()...)
	p := getAnthropicPage(t, h, "")
	if got, want := p.ids(), []string{"claude-new", "gpt-x", "claude-old", "plain"}; !slices.Equal(got, want) {
		t.Fatalf("ids = %v, want the newest first and no retired model: %v", got, want)
	}
	if p.HasMore || p.FirstID == nil || *p.FirstID != "claude-new" || p.LastID == nil || *p.LastID != "plain" {
		t.Errorf("has_more %v, first_id %v, last_id %v", p.HasMore, p.FirstID, p.LastID)
	}
	byID := map[string]map[string]json.RawMessage{}
	for i, id := range p.ids() {
		byID[id] = p.Data[i]
	}

	relayed := strings.Replace(listedCapabilities, `"batch":{"supported":true}`, `"batch":{"supported":false}`, 1)
	sameJSON(t, "claude-new capabilities", byID["claude-new"]["capabilities"], relayed)
	for field, want := range map[string]string{"type": `"model"`, "display_name": `"Claude New"`, "description": `"The newest"`,
		"created_at": `"2026-11-01T00:00:00Z"`, "lifecycle": `"active"`, "deprecated_at": `null`, "retires_at": `null`, "line": `"opus"`,
		"max_input_tokens": `1000000`, "max_tokens": `128000`} {
		sameJSON(t, "claude-new "+field, byID["claude-new"][field], want)
	}

	sameJSON(t, "gpt-x capabilities", byID["gpt-x"]["capabilities"], `{"batch":{"supported":false},"citations":{"supported":false},"code_execution":{"supported":false},
 "context_management":{"clear_thinking_20251015":{"supported":false},"clear_tool_uses_20250919":{"supported":true},"compact_20260112":{"supported":false},"supported":true},
 "effort":{"high":{"supported":true},"low":{"supported":true},"max":{"supported":false},"medium":{"supported":false},"supported":true,"xhigh":{"supported":false}},
 "image_input":{"supported":true},"pdf_input":{"supported":false},
 "server_tools":{"code_execution":{"supported":false},"supported":false,"web_search":{"supported":false}},
 "structured_outputs":{"supported":true},
 "thinking":{"supported":true,"types":{"adaptive":{"supported":true},"between_tools":{"supported":false},"disabled":{"supported":true},"enabled":{"supported":true}}}}`)
	for field, want := range map[string]string{"display_name": `"gpt-x"`, "lifecycle": `"active"`, "deprecated_at": `null`, "line": `null`, "created_at": `"2026-06-01T00:00:00Z"`} {
		sameJSON(t, "gpt-x "+field, byID["gpt-x"][field], want)
	}

	for field, want := range map[string]string{"capabilities": `null`, "lifecycle": `"deprecated"`, "deprecated_at": `"2026-10-01T00:00:00Z"`,
		"retires_at": `"2027-04-01T00:00:00Z"`, "line": `"sonnet"`} {
		sameJSON(t, "claude-old "+field, byID["claude-old"][field], want)
	}
	for field, want := range map[string]string{"capabilities": `null`, "created_at": `"1970-01-01T00:00:00Z"`, "lifecycle": `"active"`,
		"max_input_tokens": `200000`, "max_tokens": `64000`} {
		sameJSON(t, "plain "+field, byID["plain"][field], want)
	}
}

func TestAnthropicModelListPages(t *testing.T) {
	t.Parallel()
	h := listedHandler(t, listedModels()...)
	for _, c := range []struct {
		query       string
		want        []string
		more        bool
		first, last string
	}{
		{"?limit=2", []string{"claude-new", "gpt-x"}, true, "claude-new", "gpt-x"},
		{"?limit=2&after_id=gpt-x", []string{"claude-old", "plain"}, false, "claude-old", "plain"},
		{"?limit=1&after_id=claude-old", []string{"plain"}, false, "plain", "plain"},
		{"?limit=1&before_id=claude-old", []string{"gpt-x"}, true, "gpt-x", "gpt-x"},
		{"?limit=5&before_id=gpt-x", []string{"claude-new"}, false, "claude-new", "claude-new"},
		{"?after_id=plain", []string{}, false, "", ""},
		{"?lifecycle=deprecated", []string{"claude-old"}, false, "claude-old", "claude-old"},
		{"?lifecycle=retired&lifecycle=active", []string{"claude-new", "gpt-x", "claude-gone", "plain"}, false, "claude-new", "plain"},
		{"?lifecycle[]=retired", []string{"claude-gone"}, false, "claude-gone", "claude-gone"},
		{"?lifecycle=active,deprecated,retired&limit=1&after_id=claude-old", []string{"claude-gone"}, true, "claude-gone", "claude-gone"},
	} {
		p := getAnthropicPage(t, h, c.query)
		first, last := "", ""
		if p.FirstID != nil {
			first = *p.FirstID
		}
		if p.LastID != nil {
			last = *p.LastID
		}
		if got := p.ids(); !slices.Equal(got, c.want) || p.HasMore != c.more || first != c.first || last != c.last {
			t.Errorf("%s: ids %v has_more %v first %q last %q; want %v %v %q %q", c.query, got, p.HasMore, first, last, c.want, c.more, c.first, c.last)
		}
		if len(c.want) == 0 && (p.FirstID != nil || p.LastID != nil) {
			t.Errorf("%s: an empty page has first_id %v and last_id %v, want null", c.query, p.FirstID, p.LastID)
		}
	}

	var many []protocol.Model
	for i := range 1001 {
		many = append(many, protocol.Model{ID: fmt.Sprintf("m-%04d", i)})
	}
	h = listedHandler(t, many...)
	if p := getAnthropicPage(t, h, ""); len(p.Data) != 20 || !p.HasMore || *p.LastID != "m-0019" {
		t.Errorf("no limit: %d models, has_more %v, last_id %v; want the first 20 and more", len(p.Data), p.HasMore, *p.LastID)
	}
	if p := getAnthropicPage(t, h, "?limit=1000"); len(p.Data) != 1000 || !p.HasMore {
		t.Errorf("limit 1000: %d models, has_more %v", len(p.Data), p.HasMore)
	}
	seen := 0
	for after := ""; ; {
		p := getAnthropicPage(t, h, "?limit=300&after_id="+after)
		seen += len(p.Data)
		if !p.HasMore {
			break
		}
		after = *p.LastID
	}
	if seen != 1001 {
		t.Errorf("paging with after_id saw %d models, want 1001", seen)
	}
}

func TestAnthropicModelListRefusesBadParameters(t *testing.T) {
	h := listedHandler(t, listedModels()...)
	for _, query := range []string{"?limit=0", "?limit=1001", "?limit=ten", "?lifecycle=gone",
		"?lifecycle=active&lifecycle=active&lifecycle=deprecated&lifecycle=retired", "?after_id=gpt-x&before_id=plain", "?after_id=nobody", "?before_id=nobody"} {
		w := do(h, http.MethodGet, "/v1/models"+query, "", anthropicHeaders)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `"type":"error"`) || !strings.Contains(w.Body.String(), `"invalid_request_error"`) {
			t.Errorf("%s: status %d: %s; want an Anthropic invalid_request_error", query, w.Code, w.Body)
		}
	}
	w := do(h, http.MethodGet, "/v1/models", "", map[string]string{"X-Api-Key": "wrong", "Anthropic-Version": "2023-06-01"})
	if w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `"authentication_error"`) {
		t.Errorf("a wrong key: status %d: %s; want an Anthropic authentication_error", w.Code, w.Body)
	}
}

func TestAnthropicModelRetrieve(t *testing.T) {
	h := listedHandler(t, listedModels()...)
	w := do(h, http.MethodGet, "/v1/models/claude-old", "", anthropicHeaders)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	for field, want := range map[string]string{"id": `"claude-old"`, "type": `"model"`, "lifecycle": `"deprecated"`, "line": `"sonnet"`, "capabilities": `null`} {
		sameJSON(t, field, m[field], want)
	}
	if _, ok := m["created"]; ok {
		t.Errorf("the Anthropic entry carries internal fields: %s", w.Body)
	}
	w = do(h, http.MethodGet, "/v1/models/Claude-OLD", "", anthropicHeaders)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"claude-old"`) {
		t.Errorf("the name in another case: status %d: %s; want claude-old", w.Code, w.Body)
	}
	w = do(h, http.MethodGet, "/v1/models/nobody", "", anthropicHeaders)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), `"type":"error"`) || !strings.Contains(w.Body.String(), `"not_found_error"`) {
		t.Errorf("an unknown model: status %d: %s; want an Anthropic not_found_error", w.Code, w.Body)
	}
}

func TestAnthropicModelListBuildsNothingForPassThroughModels(t *testing.T) {
	h := listHandler(t, &protocol.ModelList{From: protocol.ModelListFromAccount, NativeFormat: protocol.NativeModelsAnthropic, Models: []protocol.Model{
		{ID: "claude-haiku-4-5", Created: unix("2025-10-01T00:00:00Z"),
			Capabilities: &protocol.ModelCapabilities{Vision: true, PDF: true, Reasoning: true, ReasoningLevels: []string{"low", "high"}, DeprecatedAt: unix("2026-10-01T00:00:00Z")}},
		{ID: "claude-listed", Created: unix("2026-11-01T00:00:00Z"),
			Native: nativeEntry(`{"id":"claude-listed","lifecycle":"active","line":"opus","capabilities":{"image_input":{"supported":true}}}`)},
	}})
	p := getAnthropicPage(t, h, "")
	if got := p.ids(); !slices.Equal(got, []string{"claude-listed", "claude-haiku-4-5"}) {
		t.Fatalf("ids = %v", got)
	}
	for field, want := range map[string]string{"capabilities": `null`, "lifecycle": `"active"`, "deprecated_at": `null`, "retires_at": `null`, "line": `null`,
		"created_at": `"2025-10-01T00:00:00Z"`} {
		sameJSON(t, "claude-haiku-4-5 "+field, p.Data[1][field], want)
	}
	sameJSON(t, "claude-listed capabilities", p.Data[0]["capabilities"], `{"batch":{"supported":false},"image_input":{"supported":true}}`)
}

func TestAnthropicModelListBuildsNothingWithoutAReadList(t *testing.T) {
	gen := func(context.Context, string, protocol.Account, llm.Request) route.Stream {
		t.Error("a model list reached an account")
		return &events{evs: []llm.Event{{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInternal}}}}
	}
	accounts := []route.Account{
		{ID: "gateway", Extension: "pluxy/openai-compatible", Models: []route.ModelEntry{{Name: "claude-opus-5-5"}}},
		{ID: "read", Extension: "pluxy/openai-compatible", Models: []route.ModelEntry{{Name: "gpt-x"}}},
	}
	router, err := route.New(route.Config{}, accounts, gen, nil)
	if err != nil {
		t.Fatal(err)
	}
	router.UseCatalog(func(_ context.Context, a route.Account, _ *protocol.Credential) (*protocol.ModelList, *llm.Error) {
		if a.ID == "gateway" {
			return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the gateway has no model list"}
		}
		return &protocol.ModelList{Models: []protocol.Model{{ID: "gpt-x"}}}, nil
	})
	router.UseCatalogue(func(_ string, _ json.RawMessage, id string) (protocol.Model, bool) {
		return protocol.Model{ID: id, Capabilities: &protocol.ModelCapabilities{Vision: true, Reasoning: true, ReasoningLevels: []string{"high"}}}, true
	})
	h := NewHandler(fixedSource{&Generation{Config: &Config{ClientKeys: []string{"k"}}, Router: router, Attempt: gen}}, nil)
	p := getAnthropicPage(t, h, "")
	caps := map[string]json.RawMessage{}
	for i, id := range p.ids() {
		caps[id] = p.Data[i]["capabilities"]
	}
	sameJSON(t, "claude-opus-5-5 capabilities (its account's list was not read)", caps["claude-opus-5-5"], `null`)
	if string(caps["gpt-x"]) == "null" || len(caps["gpt-x"]) == 0 {
		t.Errorf("gpt-x capabilities = %s, want them built: its account's list was read and is not Anthropic's", caps["gpt-x"])
	}
}
