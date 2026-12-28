package hooks

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func replace(body string) (protocol.HookResult, []byte) {
	return protocol.HookResult{Action: protocol.HookReplace}, []byte(body)
}

func TestRequestTransformGetsTheNativeBodyOfADeclaredFormat(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestTransform(llm.FormatAnthropicMessages, llm.FormatOpenAIChat))
	body := []byte(`{"model":"m","messages":[{"role":"user","content":"hi"}]}`)
	ctx := contrib.WithInfo(context.Background(), &contrib.Info{ID: "req-1", Entry: contrib.EntryGenerate, Format: llm.FormatOpenAIChat, Model: "m", Size: 1})
	got, e := runBody(t, ctx, p, llm.FormatOpenAIChat, body)
	if e != nil || string(got) != string(body) {
		t.Fatalf("a transform that continued changed the body to %q (%+v)", got, e)
	}
	calls := fc.calls()
	if len(calls) != 1 {
		t.Fatalf("%d calls, want 1", len(calls))
	}
	c := calls[0]
	if string(c.body) != string(body) || c.call.Hook != "edit" || c.call.Phase != protocol.HookPhaseRequest || c.call.Mode != protocol.HookTransform || c.call.Fields != nil {
		t.Errorf("call %+v body %q", c.call, c.body)
	}
	if c.call.Request.Size != len(body) || c.call.Request.ID != "req-1" || c.call.Request.Format != llm.FormatOpenAIChat {
		t.Errorf("request info %+v, want the body's size %d", c.call.Request, len(body))
	}
	if st := statusOf(p, "edit"); st.Calls != 1 || st.Passed != 1 || st.Replaced != 0 {
		t.Errorf("status %+v", st)
	}
}

func TestRequestTransformSkipsFormatsItDoesNotDeclare(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestTransform(llm.FormatAnthropicMessages))
	for _, format := range []string{llm.FormatOpenAIChat, llm.FormatGeminiGenerate, llm.FormatOpenAIResponses, ""} {
		body := []byte(`{"format":"` + format + `"}`)
		got, e := runBody(t, context.Background(), p, format, body)
		if e != nil || string(got) != string(body) {
			t.Errorf("format %q: body %q, error %+v", format, got, e)
		}
	}
	if fc.count() != 0 {
		t.Fatalf("the program was called %d times for formats the hook does not declare", fc.count())
	}
}

func TestRequestTransformIsNotCalledForAnotherFormat(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, requestTransform(llm.FormatAnthropicMessages))
	runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte(`{}`))
	runBody(t, context.Background(), p, llm.FormatGeminiGenerate, []byte(`{}`))
	st := statusOf(p, "edit")
	if st.Skipped != 0 || st.Calls != 0 || len(fc.calls()) != 0 {
		t.Errorf("status %+v, want no calls and nothing counted as skipped, which is for an open breaker", st)
	}
}

func TestRequestTransformReplaceReplacesTheBody(t *testing.T) {
	fc := &fakeCaller{}
	r, b := replace(`{"model":"m","messages":[{"role":"user","content":"changed"}]}`)
	fc.answer(r, b)
	p, _ := newPackage(t, fc, requestTransform(llm.FormatOpenAIChat))
	got, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte(`{"model":"m","messages":[{"role":"user","content":"original"}]}`))
	if e != nil || string(got) != string(b) {
		t.Fatalf("body %q, error %+v", got, e)
	}
	if st := statusOf(p, "edit"); st.Replaced != 1 || st.Passed != 0 || st.Errors != 0 {
		t.Errorf("status %+v", st)
	}
}

func TestRequestTransformsRunInOrderEachOnTheLastOnesOutput(t *testing.T) {
	fc := &fakeCaller{}
	fc.reply = func(_ context.Context, s seen) (protocol.HookResult, []byte, *Error) {
		return protocol.HookResult{Action: protocol.HookReplace}, append(slices.Clone(s.body), []byte("+"+s.call.Hook)...), nil
	}
	a, b := requestTransform(llm.FormatOpenAIChat), requestTransform(llm.FormatOpenAIChat)
	a.ID, b.ID = "one", "two"
	p, _ := newPackage(t, fc, a, b)
	got, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte("start"))
	if e != nil || string(got) != "start+one+two" {
		t.Fatalf("body %q, error %+v", got, e)
	}
}

func TestRequestTransformRefusesAnAnswerWithoutAUsableBody(t *testing.T) {
	cases := []struct {
		name string
		res  protocol.HookResult
		body []byte
	}{
		{"replace with an empty body", protocol.HookResult{Action: protocol.HookReplace}, nil},
		{"replace with headers", protocol.HookResult{Action: protocol.HookReplace, Headers: map[string]string{"X-A": "b"}}, []byte(`{"model":"m"}`)},
		{"replace with a body over the limit", protocol.HookResult{Action: protocol.HookReplace}, []byte(strings.Repeat("x", 17))},
		{"continue with a body", protocol.HookResult{Action: protocol.HookContinue}, []byte("x")},
		{"refuse", refusal(403, "c", "m"), nil},
		{"headers", protocol.HookResult{Action: protocol.HookContinue, Headers: map[string]string{"X-A": "b"}}, nil},
		{"an unknown action", protocol.HookResult{Action: "rewrite"}, []byte("x")},
	}
	for _, c := range cases {
		t.Run(c.name+"/default", func(t *testing.T) {
			fc := &fakeCaller{}
			fc.answer(c.res, c.body)
			p, _ := newPackage(t, fc, requestTransform(llm.FormatOpenAIChat))
			p.MaxBody = 16
			got, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte("original"))
			if e != nil || string(got) != "original" {
				t.Errorf("body %q, error %+v: the request should go on unchanged", got, e)
			}
			if st := statusOf(p, "edit"); st.Errors != 1 || st.Replaced != 0 || st.Refused != 0 {
				t.Errorf("status %+v, want one error", st)
			}
		})
		t.Run(c.name+"/refuse", func(t *testing.T) {
			fc := &fakeCaller{}
			fc.answer(c.res, c.body)
			d := requestTransform(llm.FormatOpenAIChat)
			d.OnError = OnErrorRefuse
			p, _ := newPackage(t, fc, d)
			p.MaxBody = 16
			got, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte("original"))
			if e == nil || e.Status != http.StatusServiceUnavailable || e.RefusedBy != "acme/guard" || !strings.Contains(e.Message, "hook edit") {
				t.Errorf("body %q, error %+v: the request should be refused", got, e)
			}
			if st := statusOf(p, "edit"); st.Errors != 1 {
				t.Errorf("status %+v, want one error", st)
			}
		})
	}
}

func TestRequestTransformAcceptsABodyOfExactlyTheLimit(t *testing.T) {
	fc := &fakeCaller{}
	fc.answer(protocol.HookResult{Action: protocol.HookReplace}, []byte(strings.Repeat("y", 16)))
	p, _ := newPackage(t, fc, requestTransform(llm.FormatOpenAIChat))
	p.MaxBody = 16
	got, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte("x"))
	if e != nil || string(got) != strings.Repeat("y", 16) {
		t.Fatalf("body %q, error %+v", got, e)
	}
}

func TestRequestTransformsLimitDefaultsToTheLargestFrame(t *testing.T) {
	p, _ := newPackage(t, &fakeCaller{}, requestTransform(llm.FormatOpenAIChat))
	if p.MaxBody != protocol.MaxFrame {
		t.Errorf("MaxBody %d, want %d", p.MaxBody, protocol.MaxFrame)
	}
}

func TestRequestTransformFailureFollowsOnError(t *testing.T) {
	for _, kind := range []Failure{Failed, TimedOut, Overloaded} {
		fc := &fakeCaller{}
		fc.fail(kind)
		p, _ := newPackage(t, fc, requestTransform(llm.FormatOpenAIChat))
		got, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte("original"))
		if e != nil || string(got) != "original" {
			t.Errorf("kind %d with the default on_error: body %q, error %+v", kind, got, e)
		}
		d := requestTransform(llm.FormatOpenAIChat)
		d.OnError = OnErrorRefuse
		p, _ = newPackage(t, fc, d)
		if _, e := runBody(t, context.Background(), p, llm.FormatOpenAIChat, []byte("original")); e == nil || e.RefusedBy != "acme/guard" || e.Status != http.StatusServiceUnavailable {
			t.Errorf("kind %d with on_error refuse: %+v", kind, e)
		}
	}
}

func richRequest() *llm.Request {
	text := func(role, s string) llm.Item {
		return llm.Item{Type: llm.ItemTypeMessage, Role: role, Content: []llm.Part{{Type: llm.PartText, Text: s}}}
	}
	temp := 0.25
	return &llm.Request{
		Model:  "model-x",
		Stream: true,
		Items: []llm.Item{
			text(llm.RoleSystem, "system-text"),
			text(llm.RoleDeveloper, "developer-text"),
			text(llm.RoleUser, "first-user-text"),
			{Type: llm.ItemTypeToolCall, Role: llm.RoleAssistant, CallID: "call-1", Name: "lookup", Arguments: `{"q":"1"}`},
			{Type: llm.ItemTypeToolResult, CallID: "call-1", Content: []llm.Part{{Type: llm.PartText, Text: "tool-result-text"}}},
			text(llm.RoleUser, "last-user-text"),
		},
		Tools:   []llm.Tool{{Name: "lookup", Description: "looks things up"}},
		Options: llm.Options{Temperature: &temp},
		Native: &llm.Native{Format: llm.FormatOpenAIChat, Body: json.RawMessage(`{"native":"native-body-marker"}`),
			Headers: map[string]string{"anthropic-beta": "beta-marker"}, Parsed: json.RawMessage(`{"parsed":"parsed-marker"}`)},
	}
}

func decodeItems(t *testing.T, raw json.RawMessage) []llm.Item {
	t.Helper()
	var items []llm.Item
	if err := json.Unmarshal(raw, &items); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return items
}

func roles(items []llm.Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.Role+"/"+it.Type)
	}
	return out
}

func TestEveryDeclaredFieldHoldsItsPartOfTheRequest(t *testing.T) {
	check := map[string]func(t *testing.T, raw json.RawMessage){
		FieldSystem: func(t *testing.T, raw json.RawMessage) {
			items := decodeItems(t, raw)
			if got := roles(items); !slices.Equal(got, []string{"system/message", "developer/message"}) {
				t.Errorf("system holds %v", got)
			}
		},
		FieldMessages: func(t *testing.T, raw json.RawMessage) {
			items := decodeItems(t, raw)
			if got := roles(items); !slices.Equal(got, []string{"user/message", "assistant/tool_call", "/tool_result", "user/message"}) {
				t.Errorf("messages holds %v", got)
			}
		},
		FieldLast: func(t *testing.T, raw json.RawMessage) {
			var it llm.Item
			if err := json.Unmarshal(raw, &it); err != nil || it.Role != llm.RoleUser || len(it.Content) != 1 || it.Content[0].Text != "last-user-text" {
				t.Errorf("messages.last is %s (%v)", raw, err)
			}
		},
		FieldTools: func(t *testing.T, raw json.RawMessage) {
			var tools []llm.Tool
			if err := json.Unmarshal(raw, &tools); err != nil || len(tools) != 1 || tools[0].Name != "lookup" {
				t.Errorf("tools is %s (%v)", raw, err)
			}
		},
		FieldToolResults: func(t *testing.T, raw json.RawMessage) {
			items := decodeItems(t, raw)
			if len(items) != 1 || items[0].CallID != "call-1" || items[0].Content[0].Text != "tool-result-text" {
				t.Errorf("tool_results is %s", raw)
			}
		},
		FieldParams: func(t *testing.T, raw json.RawMessage) {
			var v struct {
				Model   string      `json:"model"`
				Stream  bool        `json:"stream"`
				Options llm.Options `json:"options"`
			}
			if err := json.Unmarshal(raw, &v); err != nil || v.Model != "model-x" || !v.Stream || v.Options.Temperature == nil || *v.Options.Temperature != 0.25 {
				t.Errorf("params is %s (%v)", raw, err)
			}
			if strings.Contains(string(raw), "last-user-text") {
				t.Errorf("params holds message text: %s", raw)
			}
		},
		FieldRequest: func(t *testing.T, raw json.RawMessage) {
			var r llm.Request
			if err := json.Unmarshal(raw, &r); err != nil || r.Model != "model-x" || len(r.Items) != 6 || len(r.Tools) != 1 {
				t.Errorf("request is %s (%v)", raw, err)
			}
			if r.Native != nil || strings.Contains(string(raw), "native-body-marker") {
				t.Errorf("request holds the client's native body: %s", raw)
			}
		},
		FieldNative: func(t *testing.T, raw json.RawMessage) {
			want := `{"format":"openai.chat","body":{"native":"native-body-marker"},"headers":{"anthropic-beta":"beta-marker"}}`
			if string(raw) != want {
				t.Errorf("native is %s, want %s", raw, want)
			}
		},
	}
	if len(check) != len(Fields) {
		t.Fatalf("the test knows %d fields, the package %d", len(check), len(Fields))
	}
	sets := [][]string{nil}
	for _, f := range Fields {
		sets = append(sets, []string{f})
	}
	sets = append(sets, Fields, []string{FieldTools, FieldSystem})

	runners := map[string]func(t *testing.T, fields []string) seen{
		"request gate": func(t *testing.T, fields []string) seen {
			fc := &fakeCaller{}
			d := requestGate(OnErrorPass)
			d.Fields = fields
			p, _ := newPackage(t, fc, d)
			runRequest(t, clientRequest(), p, richRequest())
			return fc.calls()[0]
		},
		"request observe": func(t *testing.T, fields []string) seen {
			fc := &fakeCaller{}
			p, _ := newPackage(t, fc, requestObserve(fields...))
			runRequest(t, clientRequest(), p, richRequest())
			eventually(t, "the observe call", func() bool { return fc.count() == 1 })
			return fc.calls()[0]
		},
		"attempt gate": func(t *testing.T, fields []string) seen {
			fc := &fakeCaller{}
			d := attemptGate(OnErrorPass)
			d.Fields = fields
			p, _ := newPackage(t, fc, d)
			runAttempt(t, clientRequest(), p, &contrib.Attempt{Account: "a", Public: "a", LLM: richRequest()})
			return fc.calls()[0]
		},
		"attempt observe": func(t *testing.T, fields []string) seen {
			fc := &fakeCaller{}
			p, _ := newPackage(t, fc, Decl{ID: "o", Phase: "attempt", Mode: "observe", Fields: fields})
			runAttempt(t, clientRequest(), p, &contrib.Attempt{Account: "a", Public: "a", LLM: richRequest()})
			eventually(t, "the observe call", func() bool { return fc.count() == 1 })
			return fc.calls()[0]
		},
		"attempt transform": func(t *testing.T, fields []string) seen {
			fc := &fakeCaller{}
			p, _ := newPackage(t, fc, Decl{ID: "t", Phase: "attempt", Mode: "transform", Fields: fields})
			runAttempt(t, clientRequest(), p, &contrib.Attempt{Account: "a", Public: "a", LLM: richRequest()})
			return fc.calls()[0]
		},
	}
	for name, run := range runners {
		for _, fields := range sets {
			t.Run(name+"/"+strings.Join(fields, ","), func(t *testing.T) {
				c := run(t, fields)
				got := slices.Sorted(maps.Keys(c.call.Fields))
				want := slices.Sorted(slices.Values(fields))
				if !slices.Equal(got, want) {
					t.Fatalf("the call holds fields %v, want exactly %v", got, want)
				}
				if c.body != nil || c.call.BodyBytes != 0 {
					t.Errorf("the call carries a body of %d bytes", len(c.body))
				}
				for _, f := range fields {
					check[f](t, c.call.Fields[f])
				}
			})
		}
	}
}

func TestEachHookGetsOnlyItsOwnFields(t *testing.T) {
	fc := &fakeCaller{}
	one, two := requestGate(OnErrorPass), requestGate(OnErrorPass)
	one.ID, one.Fields = "one", []string{FieldSystem, FieldTools}
	two.ID, two.Fields = "two", []string{FieldSystem, FieldLast}
	p, _ := newPackage(t, fc, one, two)
	runRequest(t, clientRequest(), p, richRequest())
	calls := fc.calls()
	if len(calls) != 2 {
		t.Fatalf("%d calls", len(calls))
	}
	if got := slices.Sorted(maps.Keys(calls[0].call.Fields)); !slices.Equal(got, []string{"system", "tools"}) {
		t.Errorf("first hook got %v", got)
	}
	if got := slices.Sorted(maps.Keys(calls[1].call.Fields)); !slices.Equal(got, []string{"messages.last", "system"}) {
		t.Errorf("second hook got %v", got)
	}
}

func TestFieldsOfARequestWithoutItemsAreEmptyNotMissing(t *testing.T) {
	fc := &fakeCaller{}
	d := requestGate(OnErrorPass)
	d.Fields = []string{FieldSystem, FieldMessages, FieldLast, FieldTools}
	p, _ := newPackage(t, fc, d)
	runRequest(t, clientRequest(), p, &llm.Request{Model: "m"})
	c := fc.calls()[0]
	if string(c.call.Fields[FieldSystem]) != "[]" || string(c.call.Fields[FieldMessages]) != "[]" || string(c.call.Fields[FieldLast]) != "null" {
		t.Errorf("fields %v", c.call.Fields)
	}
	if len(c.call.Fields) != 4 {
		t.Errorf("fields %v, want all four declared", c.call.Fields)
	}
}
