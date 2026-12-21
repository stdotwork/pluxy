package main

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/format/anthropicmessages"
	"github.com/stdotwork/pluxy/sdk/llm"
)

func claudeReplyStream(deltas int, search bool) string {
	var b strings.Builder
	event := func(name, data string) { b.WriteString("event: " + name + "\ndata: " + data + "\n\n") }
	event("message_start", `{"type":"message_start","message":{"id":"msg_01","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1200,"output_tokens":1}}}`)
	text := 0
	if search {
		event("content_block_start", `{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srvtoolu_01","name":"web_search","input":{}}}`)
		event("content_block_delta", `{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"pluxy\"}"}}`)
		event("content_block_stop", `{"type":"content_block_stop","index":0}`)
		var results []string
		for i := range 10 {
			results = append(results, fmt.Sprintf(`{"type":"web_search_result","url":"https://example.com/%d","title":"Result %d","encrypted_content":"%s","page_age":null}`, i, i, strings.Repeat(fmt.Sprintf("Enc%dContent", i), 100)))
		}
		event("content_block_start", `{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srvtoolu_01","content":[`+strings.Join(results, ",")+`]}}`)
		event("content_block_stop", `{"type":"content_block_stop","index":1}`)
		text = 2
	}
	event("content_block_start", fmt.Sprintf(`{"type":"content_block_start","index":%d,"content_block":{"type":"text","text":""}}`, text))
	for i := range deltas {
		if search && i%50 == 0 {
			event("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"citations_delta","citation":{"type":"web_search_result_location","cited_text":"lorem ipsum","url":"https://example.com/%d","title":"Result","encrypted_index":"Idx%dEncryptedIndex"}}}`, text, i%10, i))
		}
		event("content_block_delta", fmt.Sprintf(`{"type":"content_block_delta","index":%d,"delta":{"type":"text_delta","text":"lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor\n"}}`, text))
	}
	event("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, text))
	event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"end_turn","stop_sequence":null},"usage":{"output_tokens":24000}}`)
	event("message_stop", `{"type":"message_stop"}`)
	return b.String()
}

type searchRemembering struct {
	account string
	events  int
}

func (s *searchRemembering) Send(ev llm.Event) error {
	rememberSearchResults(ev.Raw, s.account)
	s.events++
	return nil
}

func BenchmarkReplyStream(b *testing.B) {
	for _, c := range []struct {
		name   string
		search bool
	}{
		{"without search", false},
		{"with search", true},
	} {
		body := claudeReplyStream(2000, c.search)
		b.Run(c.name, func(b *testing.B) {
			b.SetBytes(int64(len(body)))
			b.ReportAllocs()
			for b.Loop() {
				out := &searchRemembering{account: "account-a"}
				err := sdk.RelayStream(context.Background(), strings.NewReader(body), out, anthropicmessages.NewStreamDecoder(),
					sdk.StreamFailuresAs(streamFailure(http.Header{}, "claude-sonnet-4-6", false)))
				if err != nil || out.events < 2000 {
					b.Fatalf("err %v after %d events", err, out.events)
				}
			}
		})
	}
}
