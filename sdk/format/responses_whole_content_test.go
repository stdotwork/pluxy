package format_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClientsGetResponsesContentThatArrivesWhole(t *testing.T) {
	const (
		message = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Listing files","annotations":[]}]}`
		call    = `{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"Bash","arguments":"{\"command\":\"ls\"}"}`
	)
	var frames [][]byte
	for _, f := range []string{
		`{"type":"response.created","response":{"id":"resp_1","object":"response","model":"m","created_at":1,"status":"in_progress","output":[]}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.done","item_id":"msg_1","output_index":0,"content_index":0,"text":"Listing files"}`,
		`{"type":"response.output_item.done","output_index":0,"item":` + message + `}`,
		`{"type":"response.output_item.done","output_index":1,"item":` + call + `}`,
		`{"type":"response.completed","response":{"id":"resp_1","object":"response","model":"m","created_at":1,"status":"completed","output":[]}}`,
	} {
		frames = append(frames, []byte(f))
	}
	from, _ := wireFormatNamed(llm.FormatOpenAIResponses)
	evs, _, err := decodeFrames(from, frames)
	if err != nil {
		t.Fatal(err)
	}
	for client, finish := range map[string]string{
		llm.FormatOpenAIChat:        `"finish_reason":"tool_calls"`,
		llm.FormatAnthropicMessages: `"stop_reason":"tool_use"`,
		llm.FormatGeminiGenerate:    `"finishReason":"STOP"`,
	} {
		to, _ := wireFormatNamed(client)
		body, _, err := renderBody(to, evs)
		if err != nil {
			t.Fatal(err)
		}
		streamed, _, err := renderStream(to, evs)
		if err != nil {
			t.Fatal(err)
		}
		for kind, reply := range map[string]string{"body": string(body), "stream": string(bytes.Join(streamed, []byte("\n")))} {
			t.Run(client+" "+kind, func(t *testing.T) {
				plain := strings.ReplaceAll(reply, `\"`, `"`)
				for _, want := range []string{"Listing files", `"command":"ls"`, finish} {
					if n := strings.Count(plain, want); n != 1 {
						t.Errorf("the reply holds %s %d times, want once:\n%s", want, n, reply)
					}
				}
			})
		}
	}
}
