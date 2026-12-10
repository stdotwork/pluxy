package anthropicmessages

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

func TestStreamWriterKeepsEachStartOfAnIndexAsItsOwnBlock(t *testing.T) {
	start := func(i int, kind, id string) llm.Event {
		return llm.Event{Type: llm.EventItemStart, Index: i, Item: &llm.ItemStart{Kind: kind, CallID: id, Name: "f"}}
	}
	input := func(i int, s string) llm.Event { return llm.Event{Type: llm.EventToolInputDelta, Index: i, Delta: s} }
	text := func(i int, s string) llm.Event { return llm.Event{Type: llm.EventTextDelta, Index: i, Delta: s} }
	end := func(i int) llm.Event { return llm.Event{Type: llm.EventItemEnd, Index: i} }
	begin := []llm.Event{
		{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "msg_1", Model: "up", Format: llm.FormatOpenAIChat}},
		start(0, llm.ItemMessage, ""), text(0, "a"),
	}
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishToolCalls}}
	textA := []string{
		`content_block_start {"content_block":{"text":"","type":"text"},"index":0,"type":"content_block_start"}`,
		`content_block_delta {"delta":{"text":"a","type":"text_delta"},"index":0,"type":"content_block_delta"}`,
		`content_block_stop {"index":0,"type":"content_block_stop"}`,
	}
	tool := func(index, id, input string) []string {
		return []string{
			`content_block_start {"content_block":{"id":"` + id + `","input":{},"name":"f","type":"tool_use"},"index":` + index + `,"type":"content_block_start"}`,
			`content_block_delta {"delta":{"partial_json":"` + input + `","type":"input_json_delta"},"index":` + index + `,"type":"content_block_delta"}`,
			`content_block_stop {"index":` + index + `,"type":"content_block_stop"}`,
		}
	}
	textB := func(index string) []string {
		return []string{
			`content_block_start {"content_block":{"text":"","type":"text"},"index":` + index + `,"type":"content_block_start"}`,
			`content_block_delta {"delta":{"text":"b","type":"text_delta"},"index":` + index + `,"type":"content_block_delta"}`,
			`content_block_stop {"index":` + index + `,"type":"content_block_stop"}`,
		}
	}
	for _, tc := range []struct {
		name   string
		events []llm.Event
		blocks [][]string
	}{
		{"a waiting block started again", []llm.Event{start(1, llm.ItemToolCall, "call_a"), input(1, `{"x":`), start(1, llm.ItemToolCall, "call_b"), input(1, `{}`), end(1), end(0)},
			[][]string{textA, tool("1", "call_a", `{\"x\":`), tool("2", "call_b", `{}`)}},
		{"a waiting block started again after it ended", []llm.Event{start(1, llm.ItemToolCall, "call_a"), input(1, `{}`), end(1), start(1, llm.ItemToolCall, "call_b"), input(1, `{}`), end(1), end(0)},
			[][]string{textA, tool("1", "call_a", `{}`), tool("2", "call_b", `{}`)}},
		{"the open block started again", []llm.Event{start(0, llm.ItemMessage, ""), text(0, "b"), end(0), start(1, llm.ItemToolCall, "call_a"), input(1, `{}`), end(1)},
			[][]string{textA, textB("1"), tool("2", "call_a", `{}`)}},
		{"the open block started again while another waits", []llm.Event{start(1, llm.ItemToolCall, "call_a"), input(1, `{}`), start(0, llm.ItemMessage, ""), text(0, "b"), end(0), end(1)},
			[][]string{textA, tool("1", "call_a", `{}`), textB("2")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := append(append(append([]llm.Event{}, begin...), tc.events...), finish)
			got := writeAll(t, events)
			want := []string{got[0]}
			for _, b := range tc.blocks {
				want = append(want, b...)
			}
			want = append(want,
				`message_delta {"delta":{"stop_reason":"tool_use","stop_sequence":null},"type":"message_delta","usage":{"input_tokens":0,"output_tokens":0}}`,
				`message_stop {"type":"message_stop"}`)
			if strings.Join(got, "\n") != strings.Join(want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
		})
	}
}
