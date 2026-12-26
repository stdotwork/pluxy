package sdk

import (
	"context"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func anthropicReplyStream(deltas int) string {
	var b strings.Builder
	event := func(name, data string) { b.WriteString("event: " + name + "\ndata: " + data + "\n\n") }
	event("message_start", `{"type":"message_start","message":{"id":"msg_01","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1200,"output_tokens":1}}}`)
	event("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`)
	for range deltas {
		event("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor\n"}}`)
	}
	event("content_block_stop", `{"type":"content_block_stop","index":0}`)
	event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":24000}}`)
	event("message_stop", `{"type":"message_stop"}`)
	return b.String()
}

type countingSender struct{ events int }

func (c *countingSender) Send(llm.Event) error {
	c.events++
	return nil
}

func BenchmarkRelayStream(b *testing.B) {
	body := anthropicReplyStream(2000)
	for _, c := range []struct {
		name string
		opts []RelayOption
	}{
		{"without StreamFailures", nil},
		{"with StreamFailures", []RelayOption{StreamFailures(StatusOptions{})}},
	} {
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				out := &countingSender{}
				if err := RelayStream(context.Background(), strings.NewReader(body), out, anthropicmessages.NewStreamDecoder(), c.opts...); err != nil || out.events < 2000 {
					b.Fatalf("err %v after %d events", err, out.events)
				}
			}
		})
	}
}
