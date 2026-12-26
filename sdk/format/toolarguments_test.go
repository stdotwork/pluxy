package format_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClaudeToolArgumentsAreWholeJSON(t *testing.T) {
	const stop = `{"type":"content_block_stop","index":0}`
	input := func(s string) string {
		return `{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"list"` + s + `}}`
	}
	delta := func(s string) string {
		b, _ := json.Marshal(s)
		return `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":` + string(b) + `}}`
	}
	for _, c := range []struct {
		name, whole, want string
		block             []string
	}{
		{"an empty delta", `{}`, `{}`, []string{input(`,"input":{}`), delta(""), stop}},
		{"no delta", `{}`, `{}`, []string{input(`,"input":{}`), stop}},
		{"no input field", `{}`, `{}`, []string{input(``), stop}},
		{"no block stop", `{}`, `{}`, []string{input(`,"input":{}`), delta("")}},
		{"all input in the start block", `{"a":1}`, `{"a":1}`, []string{input(`,"input":{"a":1}`), stop}},
		{"input in deltas", `{"a":1}`, `{"a":1}`, []string{input(`,"input":{}`), delta(""), delta(`{"a"`), delta(`:1}`), stop}},
		{"input in the start block and in deltas", `{"a":1}`, `{"a":1}`, []string{input(`,"input":{"a":1}`), delta(`{"a":1}`), stop}},
	} {
		t.Run(c.name, func(t *testing.T) {
			claude, _ := wireFormatNamed(llm.FormatAnthropicMessages)
			sent := []string{`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`}
			sent = append(sent, c.block...)
			sent = append(sent, `{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":2}}`, `{"type":"message_stop"}`)
			frames := make([][]byte, len(sent))
			for i, s := range sent {
				frames[i] = []byte(s)
			}
			streamed, _, err := decodeFrames(claude, frames)
			if err != nil {
				t.Fatal(err)
			}
			whole, _, err := claude.decodeBody([]byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude","content":[{"type":"tool_use","id":"toolu_1","name":"list","input":` + c.whole + `}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":2}}`))
			if err != nil {
				t.Fatal(err)
			}
			for upstream, evs := range map[string][]llm.Event{"streamed": streamed, "whole": whole} {
				for client, read := range toolArgumentReaders {
					body, frames := renderBoth(t, client, evs)
					if got := read.body(t, body); got != c.want {
						t.Errorf("%s upstream, %s body: arguments %q, want %q", upstream, client, got, c.want)
					}
					var got strings.Builder
					for _, f := range frames {
						got.WriteString(read.frame(t, f))
					}
					if got.String() != c.want {
						t.Errorf("%s upstream, %s stream: arguments %q, want %q", upstream, client, got.String(), c.want)
					}
				}
			}
			_, passed := renderBoth(t, llm.FormatAnthropicMessages, streamed)
			var got []string
			for _, f := range passed {
				got = append(got, string(f))
			}
			if strings.Join(got, "\n") != strings.Join(sent, "\n") {
				t.Errorf("a Messages client got\n%s\nwant what the upstream sent\n%s", strings.Join(got, "\n"), strings.Join(sent, "\n"))
			}
		})
	}
}

func renderBoth(t *testing.T, client string, evs []llm.Event) ([]byte, [][]byte) {
	t.Helper()
	f, ok := wireFormatNamed(client)
	if !ok {
		t.Fatalf("no format %q", client)
	}
	body, _, err := renderBody(f, evs)
	if err != nil {
		t.Fatal(err)
	}
	frames, _, err := renderStream(f, evs)
	if err != nil {
		t.Fatal(err)
	}
	return body, frames
}

type toolArgumentReader struct {
	body, frame func(*testing.T, []byte) string
}

type chatToolCalls []struct {
	Function struct {
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (c chatToolCalls) arguments() string {
	var all strings.Builder
	for _, call := range c {
		all.WriteString(call.Function.Arguments)
	}
	return all.String()
}

func readJSON(t *testing.T, b []byte, v any) {
	t.Helper()
	if string(b) == "[DONE]" {
		return
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
}

func chatArguments(t *testing.T, b []byte) string {
	var r struct {
		Choices []struct {
			Message, Delta struct {
				ToolCalls chatToolCalls `json:"tool_calls"`
			}
		} `json:"choices"`
	}
	readJSON(t, b, &r)
	var all strings.Builder
	for _, c := range r.Choices {
		all.WriteString(c.Message.ToolCalls.arguments() + c.Delta.ToolCalls.arguments())
	}
	return all.String()
}

var toolArgumentReaders = map[string]toolArgumentReader{
	llm.FormatOpenAIChat: {body: chatArguments, frame: chatArguments},
	llm.FormatOpenAIResponses: {
		body: func(t *testing.T, b []byte) string {
			var r struct {
				Output []struct {
					Arguments string `json:"arguments"`
				} `json:"output"`
			}
			readJSON(t, b, &r)
			if len(r.Output) != 1 {
				t.Fatalf("%d output items: %s", len(r.Output), b)
			}
			return r.Output[0].Arguments
		},
		frame: func(t *testing.T, b []byte) string {
			var r struct {
				Type  string `json:"type"`
				Delta string `json:"delta"`
			}
			readJSON(t, b, &r)
			if r.Type != "response.function_call_arguments.delta" {
				return ""
			}
			return r.Delta
		},
	},
}
