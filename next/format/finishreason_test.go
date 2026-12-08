package format_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/format/anthropicmessages"
	"github.com/stdotwork/pluxy/next/format/openaichat"
	"github.com/stdotwork/pluxy/next/llm"
)

func chatReplies(t *testing.T, events []llm.Event) (stream, whole string) {
	t.Helper()
	var out bytes.Buffer
	w := openaichat.NewStreamWriter(&out, false)
	agg := openaichat.NewAggregator()
	for _, ev := range events {
		if err := w.Write(ev); err != nil {
			t.Fatal(err)
		}
		agg.Add(ev)
	}
	b, err := agg.Response()
	if err != nil {
		t.Fatal(err)
	}
	return out.String(), string(b)
}

func TestMessagesStopReasonsReachChatAsChatValues(t *testing.T) {
	for raw, want := range map[string]string{"pause_turn": "stop", "sensitive": "content_filter"} {
		t.Run(raw, func(t *testing.T) {
			whole, err := anthropicmessages.DecodeResponse([]byte(`{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"hi"}],"stop_reason":"`+raw+`","usage":{"input_tokens":1,"output_tokens":1}}`), true)
			if err != nil {
				t.Fatal(err)
			}
			d := anthropicmessages.NewStreamDecoder()
			var streamed []llm.Event
			for _, s := range []string{
				`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"claude-opus-5-5","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`,
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
				`{"type":"content_block_stop","index":0}`,
				`{"type":"message_delta","delta":{"stop_reason":"` + raw + `","stop_sequence":null},"usage":{"output_tokens":1}}`,
				`{"type":"message_stop"}`,
			} {
				evs, err := d.Decode([]byte(s))
				if err != nil {
					t.Fatal(err)
				}
				streamed = append(streamed, evs...)
			}
			finish := `"finish_reason":"` + want + `"`
			if _, got := chatReplies(t, whole); !strings.Contains(got, finish) {
				t.Errorf("response = %s, want %s", got, finish)
			}
			if got, _ := chatReplies(t, streamed); !strings.Contains(got, finish) || strings.Contains(got, raw) {
				t.Errorf("stream = %s, want %s", got, finish)
			}
		})
	}
}

func TestChatUpstreamKeepsItsOwnFinishReason(t *testing.T) {
	events, err := openaichat.DecodeResponse([]byte(`{"id":"c","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"sensitive"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	stream, whole := chatReplies(t, events)
	for _, got := range []string{stream, whole} {
		if !strings.Contains(got, `"finish_reason":"sensitive"`) {
			t.Errorf("reply = %s, want the upstream's finish_reason", got)
		}
	}
}
