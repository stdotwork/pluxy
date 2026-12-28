package geminigenerate

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/format/openaichat"
	"github.com/stdotwork/pluxy/sdk/format/openairesponses"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func responseOrder(t *testing.T, body []byte, i int) []string {
	t.Helper()
	var b struct {
		Contents []struct {
			Parts []struct {
				FunctionResponse *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"functionResponse"`
			} `json:"parts"`
		} `json:"contents"`
	}
	if err := json.Unmarshal(body, &b); err != nil || len(b.Contents) <= i {
		t.Fatalf("no contents[%d] in %s (%v)", i, body, err)
	}
	var ids []string
	for _, p := range b.Contents[i].Parts {
		if p.FunctionResponse != nil {
			ids = append(ids, p.FunctionResponse.ID)
		}
	}
	return ids
}

func TestEncodeOrdersFunctionResponsesByCall(t *testing.T) {
	user := llm.Item{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Weather and time?"}}}
	for _, c := range []struct {
		name  string
		items []llm.Item
		want  string
	}{
		{"different functions", []llm.Item{user,
			{Type: llm.ItemTypeToolCall, CallID: "call_a", Name: "get_weather", Arguments: `{"city":"Oslo"}`},
			{Type: llm.ItemTypeToolCall, CallID: "call_b", Name: "get_time", Arguments: `{"city":"Oslo"}`},
			{Type: llm.ItemTypeToolResult, CallID: "call_b", Output: "12:00"},
			{Type: llm.ItemTypeToolResult, CallID: "call_a", Output: "4C"},
		}, "call_a call_b"},
		{"one function twice", []llm.Item{user,
			{Type: llm.ItemTypeToolCall, CallID: "call_1", Name: "get_weather", Arguments: `{"city":"Oslo"}`},
			{Type: llm.ItemTypeToolCall, CallID: "call_2", Name: "get_weather", Arguments: `{"city":"Bergen"}`},
			{Type: llm.ItemTypeToolCall, CallID: "call_3", Name: "get_weather", Arguments: `{"city":"Tromso"}`},
			{Type: llm.ItemTypeToolResult, CallID: "call_3", Output: "-2C"},
			{Type: llm.ItemTypeToolResult, CallID: "call_1", Output: "4C"},
			{Type: llm.ItemTypeToolResult, CallID: "call_2", Output: "6C"},
		}, "call_1 call_2 call_3"},
		{"results with text after them", []llm.Item{user,
			{Type: llm.ItemTypeToolCall, CallID: "call_a", Name: "get_weather", Arguments: `{}`},
			{Type: llm.ItemTypeToolCall, CallID: "call_b", Name: "get_time", Arguments: `{}`},
			{Type: llm.ItemTypeToolResult, CallID: "call_b", Output: "12:00"},
			{Type: llm.ItemTypeToolResult, CallID: "call_a", Output: "4C"},
			{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "Thanks"}}},
		}, "call_a call_b"},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, _, err := EncodeRequestWith(llm.Request{Model: "gemini-x", Items: c.items}, EncodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Join(responseOrder(t, body, 2), " "); got != c.want {
				t.Errorf("function responses in order %q, want %q: %s", got, c.want, body)
			}
		})
	}
}

func TestEncodeAnswersEveryFunctionCall(t *testing.T) {
	const noResult = `"response":{"error":"The client sent no result for this call."}}}`
	missing := func(id, name string) string {
		return `{"functionResponse":{"id":"` + id + `","name":"` + name + `",` + noResult
	}
	result := func(id, name string) string {
		return `{"functionResponse":{"id":"` + id + `","name":"` + name + `","response":{"result":"4C"}}}`
	}
	chat := func(after string) llm.Request {
		req, err := openaichat.ParseRequest([]byte(`{"model":"m","messages":[{"role":"user","content":"hi"},
			{"role":"assistant","tool_calls":[{"id":"a","type":"function","function":{"name":"f","arguments":"{}"}},
			{"id":"b","type":"function","function":{"name":"g","arguments":"{}"}}]}` + after + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	responses := func(after string) llm.Request {
		req, err := openairesponses.ParseRequest([]byte(`{"model":"m","input":[{"role":"user","content":"hi"},
			{"type":"function_call","call_id":"a","name":"f","arguments":"{}"},
			{"type":"function_call","call_id":"b","name":"g","arguments":"{}"}` + after + `]}`))
		if err != nil {
			t.Fatal(err)
		}
		return req
	}
	for _, c := range []struct {
		name  string
		req   llm.Request
		turns []string
		lost  int
	}{
		{"chat, the second call unanswered", chat(`,{"role":"tool","tool_call_id":"a","content":"4C"}`),
			[]string{`[` + result("a", "f") + `,` + missing("b", "g") + `]`}, 1},
		{"chat, the first call unanswered", chat(`,{"role":"tool","tool_call_id":"b","content":"4C"}`),
			[]string{`[` + missing("a", "f") + `,` + result("b", "g") + `]`}, 1},
		{"chat, no result before the next user message", chat(`,{"role":"user","content":"stop"}`),
			[]string{`[` + missing("a", "f") + `,` + missing("b", "g") + `,{"text":"stop"}]`}, 2},
		{"responses, one output and then a user message", responses(`,{"type":"function_call_output","call_id":"a","output":"4C"},{"role":"user","content":"stop"}`),
			[]string{`[` + result("a", "f") + `,` + missing("b", "g") + `,{"text":"stop"}]`}, 1},
		{"responses, a result after a later model message", responses(`,{"type":"function_call_output","call_id":"a","output":"4C"},{"role":"assistant","content":"wait"},{"type":"function_call_output","call_id":"b","output":"4C"}`),
			[]string{`[` + result("a", "f") + `]`, `[{"text":"wait"}]`, `[` + result("b", "g") + `]`}, 0},
		{"responses, the calls are the last turn", responses(""), nil, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			body, losses, err := EncodeRequestWith(c.req, EncodeOptions{})
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Contents []struct {
					Parts json.RawMessage `json:"parts"`
				} `json:"contents"`
			}
			if err := json.Unmarshal(body, &got); err != nil || len(got.Contents) != 2+len(c.turns) {
				t.Fatalf("want %d turns after the calls: %s (%v)", len(c.turns), body, err)
			}
			for i, want := range c.turns {
				sameJSON(t, "turn after the calls", got.Contents[2+i].Parts, want)
			}
			lost := 0
			for _, l := range losses {
				if l.Kind == llm.LossApproximated && strings.Contains(l.Detail, "no result") {
					lost++
				}
			}
			if lost != c.lost {
				t.Errorf("losses = %+v, want %d calls with no result", losses, c.lost)
			}
		})
	}
}

func TestEncodeAnswersMessagesToolUse(t *testing.T) {
	req, err := anthropicmessages.ParseRequest([]byte(`{"model":"m","max_tokens":9,"messages":[{"role":"user","content":"hi"},
		{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"f","input":{}},{"type":"tool_use","id":"b","name":"g","input":{}}]},
		{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"4C"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	body, _, err := EncodeRequestWith(req, EncodeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(responseOrder(t, body, 2), " "); got != "a b" {
		t.Errorf("function responses %q, want the client's own and one for the call it left unanswered: %s", got, body)
	}
}

func callIDs(events []llm.Event) []string {
	var ids []string
	for _, ev := range events {
		if ev.Type == llm.EventItemStart && ev.Item != nil && ev.Item.Kind == llm.ItemToolCall {
			ids = append(ids, ev.Item.CallID)
		}
	}
	return ids
}

func TestMadeCallIDsUniqueAcrossReplies(t *testing.T) {
	reply := func(responseID string) string {
		id := ""
		if responseID != "" {
			id = `,"responseId":"` + responseID + `"`
		}
		return `{"candidates":[{"content":{"role":"model","parts":[` +
			`{"functionCall":{"name":"get_weather","args":{"city":"Oslo"}}},` +
			`{"functionCall":{"name":"get_weather","args":{"city":"Bergen"}}}]},"finishReason":"STOP","index":0}]` + id + `}`
	}
	for _, c := range []struct{ name, first, second string }{
		{"with response IDs", "resp-1", "resp-2"},
		{"punctuation", "a.b", "ab"},
		{"long common prefix", strings.Repeat("a", 64) + "1", strings.Repeat("a", 64) + "2"},
		{"without response IDs", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			seen := map[string]bool{}
			for _, r := range []string{c.first, c.second} {
				d := NewStreamDecoder()
				events, err := d.Decode([]byte(reply(r)))
				if err != nil {
					t.Fatal(err)
				}
				end, err := d.Close()
				if err != nil {
					t.Fatal(err)
				}
				streamed := callIDs(append(events, end...))
				other := r
				if r != "" {
					other = r + "-whole"
				}
				whole, err := DecodeResponse([]byte(reply(other)))
				if err != nil {
					t.Fatal(err)
				}
				for _, id := range append(streamed, callIDs(whole)...) {
					if id == "" || seen[id] {
						t.Errorf("call ID %q made twice (or empty) across replies", id)
					}
					seen[id] = true
				}
			}
			if len(seen) != 8 {
				t.Errorf("%d distinct call IDs, want 8", len(seen))
			}
		})
	}
	d := NewStreamDecoder()
	events, _ := d.Decode([]byte(`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"id":"fc-1","name":"f","args":{}}}]},"finishReason":"STOP","index":0}],"responseId":"r"}`))
	if ids := callIDs(events); len(ids) != 1 || ids[0] != "fc-1" {
		t.Errorf("call IDs %q, want Gemini's own fc-1", ids)
	}
}

func TestMalformedFunctionCallIsAnError(t *testing.T) {
	const reply = `{"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"MALFORMED_FUNCTION_CALL",` +
		`"finishMessage":"Malformed function call: print(default_api.get_weather(city=))","index":0}],` +
		`"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":0,"totalTokenCount":10},"responseId":"r"}`
	check := func(name string, err error) {
		t.Helper()
		var e *llm.Error
		if !errors.As(err, &e) {
			t.Fatalf("%s: err = %v, want an *llm.Error", name, err)
		}
		if e.ProviderCode != "MALFORMED_FUNCTION_CALL" || !strings.Contains(e.Message, "MALFORMED_FUNCTION_CALL") ||
			!strings.Contains(e.Message, "default_api.get_weather(city=)") || e.Usage == nil {
			t.Errorf("%s: error %+v, want one naming MALFORMED_FUNCTION_CALL, with Gemini's finish message and the usage", name, e)
		}
	}
	d := NewStreamDecoder()
	if _, err := d.Decode([]byte(reply)); err != nil {
		t.Fatal(err)
	}
	end, err := d.Close()
	for _, ev := range end {
		if ev.Type == llm.EventFinish {
			t.Errorf("stream: finished with %+v", ev.Finish)
		}
	}
	check("stream", err)
	_, err = DecodeResponse([]byte(reply))
	check("response", err)
}

func TestCallWithoutArgsIsACall(t *testing.T) {
	events, err := DecodeResponse([]byte(`{"candidates":[{"content":{"role":"model","parts":[` +
		`{"functionCall":{"name":"list_files","args":null}},{"functionCall":{"name":"now"}}]},"finishReason":"STOP","index":0}],"responseId":"r"}`))
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	var finish *llm.Finish
	for _, ev := range events {
		if ev.Type == llm.EventToolInputDelta {
			args = append(args, ev.Delta)
		}
		if ev.Type == llm.EventFinish {
			finish = ev.Finish
		}
	}
	if strings.Join(args, " ") != "{} {}" || len(callIDs(events)) != 2 {
		t.Errorf("calls %q with arguments %q, want two calls with {}", callIDs(events), args)
	}
	if finish == nil || finish.Reason != llm.FinishToolCalls {
		t.Errorf("finish %+v, want tool calls", finish)
	}
}

func TestParseNamelessResponsePairsWithEarliestCall(t *testing.T) {
	call := func(name, id string) string {
		idField := ""
		if id != "" {
			idField = `"id":"` + id + `",`
		}
		return `{"functionCall":{` + idField + `"name":"` + name + `","args":{}}}`
	}
	response := func(name, id string) string {
		fields := `"response":{"result":"ok"}`
		if name != "" {
			fields = `"name":"` + name + `",` + fields
		}
		if id != "" {
			fields = `"id":"` + id + `",` + fields
		}
		return `{"functionResponse":{` + fields + `}}`
	}
	for _, c := range []struct {
		name      string
		calls     []string
		responses []string
		want      []string
	}{
		{"across name queues", []string{call("a", "ca"), call("b", "cb"), call("a", "ca2")},
			[]string{response("", ""), response("", ""), response("", "")}, []string{"ca", "cb", "ca2"}},
		{"after a named response took a later call", []string{call("a", "ca"), call("b", "cb")},
			[]string{response("b", ""), response("", "")}, []string{"cb", "ca"}},
		{"after an id response took the earliest call", []string{call("a", "ca"), call("b", "cb")},
			[]string{response("", "ca"), response("", "")}, []string{"ca", "cb"}},
		{"calls without ids", []string{call("a", ""), call("b", "")},
			[]string{response("", ""), response("", "")}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			body := `{"contents":[{"role":"user","parts":[{"text":"go"}]},` +
				`{"role":"model","parts":[` + strings.Join(c.calls, ",") + `]},` +
				`{"role":"user","parts":[` + strings.Join(c.responses, ",") + `]}]}`
			req, err := ParseRequest("gemini-2.5-pro", false, []byte(body))
			if err != nil {
				t.Fatal(err)
			}
			var calls, results []string
			for _, it := range req.Items {
				switch it.Type {
				case llm.ItemTypeToolCall:
					calls = append(calls, it.CallID)
				case llm.ItemTypeToolResult:
					results = append(results, it.CallID)
				}
			}
			want := c.want
			if want == nil {
				want = calls
			}
			if strings.Join(results, ",") != strings.Join(want, ",") {
				t.Errorf("result call IDs %q, want %q (calls %q)", results, want, calls)
			}
		})
	}
}

func TestParseNamelessResponseWithSharedIDTakesFirstCall(t *testing.T) {
	body := `{"contents":[{"role":"user","parts":[{"text":"go"}]},` +
		`{"role":"model","parts":[` +
		`{"functionCall":{"id":"x","name":"a","args":{}}},` +
		`{"functionCall":{"id":"y","name":"c","args":{}}},` +
		`{"functionCall":{"id":"x","name":"b","args":{}}}]},` +
		`{"role":"user","parts":[` +
		`{"functionResponse":{"id":"x","response":{"result":"1"}}},` +
		`{"functionResponse":{"response":{"result":"2"}}}]}]}`
	for run := 0; run < 50; run++ {
		req, err := ParseRequest("gemini-2.5-pro", false, []byte(body))
		if err != nil {
			t.Fatal(err)
		}
		var results []string
		for _, it := range req.Items {
			if it.Type == llm.ItemTypeToolResult {
				results = append(results, it.CallID)
			}
		}
		if got := strings.Join(results, ","); got != "x,y" {
			t.Fatalf("run %d: result call IDs %q, want x,y", run, got)
		}
	}
}
