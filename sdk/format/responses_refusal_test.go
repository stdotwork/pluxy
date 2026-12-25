package format_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestClientsGetAResponsesRefusal(t *testing.T) {
	const (
		message  = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"refusal","refusal":"I can't help."}]}`
		response = `{"id":"resp_1","object":"response","model":"m","created_at":1,"status":"%s","output":[%s]}`
	)
	body := fmt.Sprintf(response, "completed", message)
	from, _ := wireFormatNamed(llm.FormatOpenAIResponses)
	whole, _, err := from.decodeBody([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	streamed, _, err := decodeFrames(from, [][]byte{
		[]byte(`{"type":"response.created","response":` + fmt.Sprintf(response, "in_progress", "") + `}`),
		[]byte(`{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}}`),
		[]byte(`{"type":"response.refusal.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"I can't help."}`),
		[]byte(`{"type":"response.refusal.done","item_id":"msg_1","output_index":0,"content_index":0,"refusal":"I can't help."}`),
		[]byte(`{"type":"response.output_item.done","output_index":0,"item":` + message + `}`),
		[]byte(`{"type":"response.completed","response":` + body + `}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	for client, want := range map[string][]string{
		llm.FormatOpenAIChat:        {`"content":"I can't help."`, `"finish_reason":"content_filter"`},
		llm.FormatAnthropicMessages: {`"text":"I can't help."`, `"stop_reason":"refusal"`},
		llm.FormatGeminiGenerate:    {`"text":"I can't help."`, `"finishReason":"SAFETY"`},
		llm.FormatOpenAIResponses:   {`"refusal":"I can't help."`, `"status":"completed"`},
	} {
		t.Run(client, func(t *testing.T) {
			to, _ := wireFormatNamed(client)
			reply, _, err := renderBody(to, whole)
			if err != nil {
				t.Fatal(err)
			}
			frames, _, err := renderStream(to, streamed)
			if err != nil {
				t.Fatal(err)
			}
			for _, w := range want {
				if !strings.Contains(string(reply), w) {
					t.Errorf("no %s in the body\n%s", w, reply)
				}
				if stream := bytes.Join(frames, []byte("\n")); !strings.Contains(string(stream), w) {
					t.Errorf("no %s in the stream\n%s", w, stream)
				}
			}
		})
	}
}
