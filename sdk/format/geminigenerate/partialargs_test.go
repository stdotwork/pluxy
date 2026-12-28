package geminigenerate

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func partChunk(finish string, parts ...string) string {
	c := `{"candidates":[{"index":0,"content":{"role":"model","parts":[` + strings.Join(parts, ",") + `]}`
	if finish != "" {
		c += `,"finishReason":"` + finish + `"`
	}
	return c + `}],"responseId":"r1"}`
}

func toolCalls(t *testing.T, chunks []string) (calls []string, deltas int, finish *llm.Finish, err error) {
	t.Helper()
	d := NewStreamDecoder()
	at, open := map[int]int{}, map[int]bool{}
	see := func(events []llm.Event) {
		for _, ev := range events {
			switch {
			case ev.Type == llm.EventItemStart:
				for i := range open {
					t.Errorf("item %d started while call %d was open", ev.Index, i)
				}
				if ev.Item.Kind == llm.ItemToolCall {
					at[ev.Index], open[ev.Index] = len(calls), true
					calls = append(calls, ev.Item.CallID+" "+ev.Item.Name+" ")
				}
			case ev.Type == llm.EventToolInputDelta:
				deltas++
				calls[at[ev.Index]] += ev.Delta
			case ev.Type == llm.EventItemEnd:
				delete(open, ev.Index)
			case ev.Type == llm.EventFinish:
				finish = ev.Finish
			}
		}
	}
	for _, c := range chunks {
		events, err := d.Decode([]byte(c))
		if err != nil {
			return calls, deltas, finish, err
		}
		see(events)
	}
	events, err := d.Close()
	see(events)
	if len(open) > 0 {
		t.Errorf("calls left open: %v", open)
	}
	return calls, deltas, finish, err
}

func TestPartialArgs(t *testing.T) {
	begin := func(id, name string) string {
		return fmt.Sprintf(`{"functionCall":{"id":%q,"name":%q,"willContinue":true},"thoughtSignature":"c2ln"}`, id, name)
	}
	more := func(pieces string) string {
		return `{"functionCall":{"partialArgs":[` + pieces + `],"willContinue":true}}`
	}
	for _, c := range []struct {
		name   string
		chunks []string
		want   []string
	}{
		{"text in pieces, ended by an empty call", []string{
			partChunk("", begin("a", "write")),
			partChunk("", more(`{"jsonPath":"$.path","stringValue":"/a","willContinue":true}`)),
			partChunk("", more(`{"jsonPath":"$.path","stringValue":""}`)),
			partChunk("", more(`{"jsonPath":"$.content","stringValue":"one \"é\"\n","willContinue":true}`)),
			partChunk("", more(`{"jsonPath":"$.content","stringValue":"two"}`)),
			partChunk("", `{"functionCall":{}}`),
			partChunk("STOP", `{"text":""}`),
		}, []string{`a write {"path":"/a","content":"one \"é\"\ntwo"}`}},
		{"every type, nested", []string{
			partChunk("", begin("a", "f")),
			partChunk("", more(`{"jsonPath":"$.n","numberValue":2.5},{"jsonPath":"$.b","boolValue":false},{"jsonPath":"$.z","nullValue":null}`)),
			partChunk("", more(`{"jsonPath":"$.list[0].text","stringValue":"x","willContinue":true}`)),
			partChunk("", more(`{"jsonPath":"$.list[0].text","stringValue":"y"},{"jsonPath":"$.list[0].n","numberValue":1}`)),
			partChunk("", more(`{"jsonPath":"$.list[1]","stringValue":"z"},{"jsonPath":"$['a b'][\"c.d\"]","stringValue":""}`)),
			partChunk("STOP", `{"functionCall":{"partialArgs":[{"jsonPath":"$"}]}}`),
		}, []string{`a f {"n":2.5,"b":false,"z":null,"list":[{"text":"xy","n":1},"z"],"a b":{"c.d":""}}`}},
		{"the last pieces without willContinue, then an empty call", []string{
			partChunk("", begin("a", "f")),
			partChunk("", `{"functionCall":{"partialArgs":[{"jsonPath":"$.l[0]","stringValue":"x"}]}}`),
			partChunk("STOP", `{"functionCall":{}}`),
		}, []string{`a f {"l":["x"]}`}},
		{"only the piece says it goes on", []string{
			partChunk("", `{"functionCall":{"name":"f","partialArgs":[{"jsonPath":"$.s","stringValue":"x","willContinue":true}]}}`),
			partChunk("STOP", `{"functionCall":{"partialArgs":[{"jsonPath":"$.s","stringValue":"y"}]}}`),
		}, []string{`call_r1_0 f {"s":"xy"}`}},
		{"two calls, one whole, and text after them", []string{
			partChunk("", begin("a", "f")),
			partChunk("", more(`{"jsonPath":"$.s","stringValue":"x"}`)),
			partChunk("", begin("b", "f")),
			partChunk("", more(`{"jsonPath":"$.s","stringValue":"y"}`)),
			partChunk("", `{"functionCall":{"id":"c","name":"g","args":{"k":1}}}`, `{"text":"done"}`),
			partChunk("STOP"),
		}, []string{`a f {"s":"x"}`, `b f {"s":"y"}`, `c g {"k":1}`}},
		{"no arguments", []string{partChunk("", begin("a", "f")), partChunk("STOP", `{"functionCall":{}}`)}, []string{`a f {}`}},
		{"it ends with the reply", []string{partChunk("", begin("a", "f")), partChunk("STOP", more(`{"jsonPath":"$.s","stringValue":"x"}`))}, []string{`a f {"s":"x"}`}},
		{"cut off by the token limit", []string{partChunk("", begin("a", "f")), partChunk("MAX_TOKENS", more(`{"jsonPath":"$.s","stringValue":"half"}`))}, []string{`a f {"s":"half`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, _, finish, err := toolCalls(t, c.chunks)
			if err != nil || finish == nil {
				t.Fatalf("finish %v, err %v", finish, err)
			}
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("calls\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(c.want, "\n"))
			}
		})
	}
}

func TestPartialArgsArriveAsTheyAreWritten(t *testing.T) {
	d := NewStreamDecoder()
	if _, err := d.Decode([]byte(partChunk("", `{"functionCall":{"name":"write","willContinue":true}}`))); err != nil {
		t.Fatal(err)
	}
	for _, piece := range []string{"one", "two"} {
		events, err := d.Decode([]byte(partChunk("", `{"functionCall":{"partialArgs":[{"jsonPath":"$.content","stringValue":"`+piece+`","willContinue":true}],"willContinue":true}}`)))
		if err != nil || len(events) != 1 || !strings.HasSuffix(events[0].Delta, piece) {
			t.Fatalf("after %q: %+v, %v", piece, events, err)
		}
	}
}

func TestPartialArgsThatDoNotFitAreAnError(t *testing.T) {
	for _, pieces := range []string{
		`{"jsonPath":"$.a","stringValue":"x"},{"jsonPath":"$.b","stringValue":"y"},{"jsonPath":"$.a","stringValue":"z"}`,
		`{"jsonPath":"$.l[3]","stringValue":"x"}`,
		`{"jsonPath":"$.l[99999999999999999999]","stringValue":"x"}`,
		`{"jsonPath":"a.b","stringValue":"x"}`,
		`{"jsonPath":"$..b","stringValue":"x"}`,
		`{"jsonPath":"$[0]","stringValue":"x"}`,
		`{"jsonPath":"$.a.b","stringValue":"x"},{"jsonPath":"$.a[0]","stringValue":"x"}`,
		`{"jsonPath":"$.a","numberValue":2},{"jsonPath":"$.a","stringValue":"x"}`,
		`{"jsonPath":"$.a","stringValue":"x"},{"jsonPath":"$.a","numberValue":2}`,
		`{"jsonPath":"$.a.b","stringValue":"y"},{"jsonPath":"$.a","stringValue":"x"}`,
		`{"jsonPath":"$.a","nullValue":null},{"jsonPath":"$.a","stringValue":"x"}`,
	} {
		got, _, _, err := toolCalls(t, []string{partChunk("", `{"functionCall":{"name":"f","willContinue":true}}`),
			partChunk("STOP", `{"functionCall":{"partialArgs":[`+pieces+`]}}`)})
		if err == nil || !strings.Contains(err.Error(), "cannot put together") {
			t.Errorf("%s gave %v, %v", pieces, got, err)
		}
		if len(got) == 1 && json.Valid([]byte(strings.SplitN(got[0], " ", 3)[2])) {
			t.Errorf("%s gave a call a client could run: %s", pieces, got[0])
		}
	}
}

func TestPartialArgsOfALaterCandidate(t *testing.T) {
	d := NewStreamDecoder()
	args := ""
	for _, c := range []string{
		`{"candidates":[{"index":1,"content":{"parts":[{"functionCall":{"name":"f","willContinue":true}}]}}]}`,
		`{"candidates":[{"index":1,"content":{"parts":[{"functionCall":{"partialArgs":[{"jsonPath":"$.s","stringValue":"x"}],"willContinue":true}}]}}]}`,
		`{"candidates":[{"index":1,"content":{"parts":[{"functionCall":{}}]},"finishReason":"STOP"}]}`,
	} {
		events, err := d.Decode([]byte(c))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range events {
			if ev.Candidate != nil {
				args += ev.Candidate.Delta
			}
		}
	}
	if args != `{"s":"x"}` {
		t.Errorf("arguments %s", args)
	}
}

func TestStreamedArgumentsAreAskedFor(t *testing.T) {
	tools := []llm.Tool{{Name: "f", Parameters: json.RawMessage(`{"type":"object"}`)}}
	for _, c := range []struct {
		name, model string
		choice      *llm.ToolChoice
		tools       []llm.Tool
		on          bool
		want        string
	}{
		{"a new model", "gemini-helium", nil, tools, true, `{"mode":"AUTO","streamFunctionCallArguments":true}`},
		{"a tool choice", "gemini-3.8-flash", &llm.ToolChoice{Mode: llm.ToolChoiceRequired}, tools, true, `{"mode":"ANY","streamFunctionCallArguments":true}`},
		{"no call wanted", "gemini-3.8-flash", &llm.ToolChoice{Mode: llm.ToolChoiceNone}, tools, true, `{"mode":"NONE"}`},
		{"an old model", "gemini-2.5-pro", nil, tools, true, ``},
		{"no tools", "gemini-3.8-flash", nil, nil, true, ``},
		{"not Vertex AI", "gemini-3.8-flash", nil, tools, false, ``},
	} {
		body, _, err := EncodeRequestWith(llm.Request{Model: c.model, Tools: c.tools, Options: llm.Options{ToolChoice: c.choice},
			Items: []llm.Item{{Type: llm.ItemTypeMessage, Role: llm.RoleUser, Content: []llm.Part{{Type: llm.PartText, Text: "hi"}}}}}, EncodeOptions{StreamArguments: c.on})
		if err != nil {
			t.Fatal(err)
		}
		var sent struct {
			ToolConfig struct {
				Calling json.RawMessage `json:"functionCallingConfig"`
			} `json:"toolConfig"`
		}
		_ = json.Unmarshal(body, &sent)
		if string(sent.ToolConfig.Calling) != c.want {
			t.Errorf("%s: %s, want %s", c.name, sent.ToolConfig.Calling, c.want)
		}
		plain, had := WithoutStreamedArguments(body)
		if strings.Contains(string(plain), streamArgumentsField) || had != strings.Contains(c.want, streamArgumentsField) {
			t.Errorf("%s: taken out %v: %s", c.name, had, plain)
		}
	}
}
