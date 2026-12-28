package openairesponses

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	streamCreated   = `{"type":"response.created","response":{"id":"r1","model":"m","status":"in_progress","output":[]}}`
	callStarted     = `{"id":"fc_1","type":"function_call","status":"in_progress","call_id":"call_1","name":"Bash","arguments":""}`
	callFinished    = `{"id":"fc_1","type":"function_call","status":"completed","call_id":"call_1","name":"Bash","arguments":"{\"command\":\"ls\"}"}`
	messageStarted  = `{"id":"msg_1","type":"message","status":"in_progress","role":"assistant","content":[]}`
	messageFinished = `{"id":"msg_1","type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":"Hel"},{"type":"output_text","text":"lo"}]}`
	thoughtStarted  = `{"id":"rs_1","type":"reasoning","summary":[]}`
	thoughtFinished = `{"id":"rs_1","type":"reasoning","summary":[{"type":"summary_text","text":"Think"},{"type":"summary_text","text":"ing"}],"encrypted_content":"gAAA"}`
	wholeCall       = `tool_call Bash {"command":"ls"}`
)

func itemAdded(index int, item string) string {
	return fmt.Sprintf(`{"type":"response.output_item.added","output_index":%d,"item":%s}`, index, item)
}

func itemDone(index int, item string) string {
	return fmt.Sprintf(`{"type":"response.output_item.done","output_index":%d,"item":%s}`, index, item)
}

func content(event string, index, part int, field, text string) string {
	return fmt.Sprintf(`{"type":"response.%s","output_index":%d,"content_index":%d,"%s":%q}`, event, index, part, field, text)
}

func streamCompleted(items ...string) string {
	return `{"type":"response.completed","response":{"id":"r1","model":"m","status":"completed","output":[` + strings.Join(items, ",") + `]}}`
}

func decodedReply(t *testing.T, stream ...string) []string {
	t.Helper()
	d := NewStreamDecoder()
	var seq llm.Sequence
	var reply []string
	at := map[int]int{}
	for _, data := range stream {
		evs, err := d.Decode([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		raws := 0
		for _, ev := range evs {
			if err := seq.Check(ev); err != nil {
				t.Fatal(err)
			}
			if len(ev.Raw) > 0 {
				raws++
			}
			switch ev.Type {
			case llm.EventItemStart:
				at[ev.Index] = len(reply)
				reply = append(reply, strings.TrimSpace(ev.Item.Kind+" "+ev.Item.Name)+" ")
			case llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta:
				reply[at[ev.Index]] += ev.Delta
			case llm.EventFinish:
				reply = append(reply, ev.Finish.Reason)
			}
		}
		if raws != 1 {
			t.Errorf("%s came back in the raw of %d events, want 1", data, raws)
		}
	}
	return reply
}

func TestStreamContentThatArrivesWhole(t *testing.T) {
	secondCall := strings.NewReplacer("fc_1", "fc_2", "call_1", "call_2", "Bash", "Read").Replace(callFinished)
	for _, c := range []struct {
		name   string
		stream []string
		want   []string
	}{
		{"arguments in their done event", []string{
			itemAdded(0, callStarted), content("function_call_arguments.done", 0, 0, "arguments", `{"command":"ls"}`), itemDone(0, callFinished), streamCompleted(callFinished),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"arguments in their done event only", []string{
			itemAdded(0, callStarted), content("function_call_arguments.done", 0, 0, "arguments", `{"command":"ls"}`), itemDone(0, callStarted), streamCompleted(),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"arguments in the finished item", []string{
			itemAdded(0, callStarted), itemDone(0, callFinished), streamCompleted(callFinished),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"arguments in the added item", []string{
			itemAdded(0, callFinished), itemDone(0, callFinished), streamCompleted(callFinished),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"arguments in the added item only", []string{
			itemAdded(0, callFinished), streamCompleted(),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"placeholder arguments in the added item", []string{
			itemAdded(0, strings.Replace(callStarted, `"arguments":""`, `"arguments":"{}"`, 1)),
			content("function_call_arguments.delta", 0, 0, "delta", `{"command":"ls"}`), itemDone(0, callFinished), streamCompleted(callFinished),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"an item in the completed response that never ended", []string{
			itemAdded(0, callStarted), streamCompleted(callFinished),
		}, []string{wholeCall, llm.FinishToolCalls}},
		{"calls that were never added", []string{
			itemDone(0, callFinished), itemDone(1, secondCall), streamCompleted(callFinished, secondCall),
		}, []string{wholeCall, `tool_call Read {"command":"ls"}`, llm.FinishToolCalls}},
		{"calls that were never added and share an output index", []string{
			itemDone(0, callFinished), itemDone(0, secondCall), streamCompleted(),
		}, []string{wholeCall, `tool_call Read {"command":"ls"}`, llm.FinishToolCalls}},
		{"parallel calls, one streamed", []string{
			itemAdded(0, callStarted), itemAdded(1, strings.Replace(secondCall, `"{\"command\":\"ls\"}"`, `""`, 1)),
			content("function_call_arguments.delta", 1, 0, "delta", `{"command":"ls"}`), itemDone(1, secondCall), itemDone(0, callFinished), streamCompleted(callFinished, secondCall),
		}, []string{wholeCall, `tool_call Read {"command":"ls"}`, llm.FinishToolCalls}},
		{"text in its done events", []string{
			itemAdded(0, messageStarted), content("output_text.done", 0, 0, "text", "Hel"), content("output_text.done", 0, 1, "text", "lo"), itemDone(0, messageFinished), streamCompleted(messageFinished),
		}, []string{"message Hello", llm.FinishStop}},
		{"text in the finished item", []string{
			itemAdded(0, messageStarted), itemDone(0, messageFinished), streamCompleted(messageFinished),
		}, []string{"message Hello", llm.FinishStop}},
		{"text of the second part", []string{
			itemAdded(0, messageStarted), content("output_text.delta", 0, 0, "delta", "Hel"), content("output_text.done", 0, 0, "text", "Hel"), itemDone(0, messageFinished), streamCompleted(messageFinished),
		}, []string{"message Hello", llm.FinishStop}},
		{"reasoning in its done events", []string{
			itemAdded(0, thoughtStarted), content("reasoning_summary_text.done", 0, 0, "text", "Think"), itemDone(0, thoughtFinished), streamCompleted(thoughtFinished),
		}, []string{"reasoning Thinking", llm.FinishStop}},
		{"raw reasoning in its done event", []string{
			itemAdded(0, thoughtStarted), content("reasoning_text.done", 0, 0, "text", "Hmm"), itemDone(0, thoughtStarted), streamCompleted(thoughtStarted),
		}, []string{"reasoning Hmm", llm.FinishStop}},
		{"items that were never added", []string{
			itemDone(0, thoughtFinished), itemDone(1, messageFinished), itemDone(2, callFinished), streamCompleted(),
		}, []string{"reasoning Thinking", "message Hello", wholeCall, llm.FinishToolCalls}},
		{"items in the completed response only", []string{
			streamCompleted(thoughtFinished, messageFinished, callFinished),
		}, []string{"reasoning Thinking", "message Hello", wholeCall, llm.FinishToolCalls}},
		{"streamed reasoning, the answer in the completed response only", []string{
			itemAdded(0, thoughtStarted), itemDone(0, thoughtFinished), streamCompleted(thoughtFinished, messageFinished, callFinished),
		}, []string{"reasoning Thinking", "message Hello", wholeCall, llm.FinishToolCalls}},
		{"one of two calls in the completed response only", []string{
			itemAdded(0, callStarted), itemDone(0, callFinished), streamCompleted(callFinished, secondCall),
		}, []string{wholeCall, `tool_call Read {"command":"ls"}`, llm.FinishToolCalls}},
		{"streamed items under other IDs in the completed response", []string{
			itemDone(0, thoughtFinished), itemDone(1, messageFinished), itemDone(2, callFinished),
			streamCompleted(strings.Replace(thoughtFinished, "rs_1", "rs_9", 1), strings.Replace(messageFinished, "msg_1", "msg_9", 1), strings.Replace(callFinished, "fc_1", "fc_9", 1)),
		}, []string{"reasoning Thinking", "message Hello", wholeCall, llm.FinishToolCalls}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := decodedReply(t, append([]string{streamCreated}, c.stream...)...); !reflect.DeepEqual(got, c.want) {
				t.Errorf("reply = %q, want %q", got, c.want)
			}
		})
	}
}

func TestStreamedContentIsNotRepeatedByDoneEvents(t *testing.T) {
	message := func(text string) string {
		return strings.Replace(messageFinished, `{"type":"output_text","text":"Hel"},{"type":"output_text","text":"lo"}`, fmt.Sprintf(`{"type":"output_text","text":%q}`, text), 1)
	}
	call := func(arguments string) string {
		return strings.Replace(callStarted, `"arguments":""`, fmt.Sprintf(`"arguments":%q`, arguments), 1)
	}
	for _, c := range []struct{ name, streamed, done string }{
		{"the same", `{"command": "ls"}`, `{"command": "ls"}`},
		{"trailing whitespace", `{"command": "ls"}`, `{"command": "ls"}` + "\n"},
		{"less trailing whitespace", `{"command": "ls"}` + "\n", `{"command": "ls"}`},
		{"other spacing", `{"command": "ls"}`, `{"command":"ls"}`},
		{"another text", `{"command": "ls"}`, `{"command": "rm", "force": true}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			half := len(c.streamed) / 2
			got := decodedReply(t, streamCreated,
				itemAdded(0, messageStarted),
				content("output_text.delta", 0, 1, "delta", c.streamed[:half]),
				content("output_text.delta", 0, 1, "delta", c.streamed[half:]),
				content("output_text.done", 0, 1, "text", c.done),
				itemDone(0, message(c.done)),
				itemDone(0, message(c.done)),
				itemAdded(1, callStarted),
				content("function_call_arguments.delta", 1, 0, "delta", c.streamed[:half]),
				content("function_call_arguments.delta", 1, 0, "delta", c.streamed[half:]),
				content("function_call_arguments.done", 1, 0, "arguments", c.done),
				itemDone(1, call(c.done)),
				itemDone(0, call(c.done)),
				streamCompleted(message(c.done), call(c.done)))
			if want := []string{"message " + c.streamed, "tool_call Bash " + c.streamed, llm.FinishToolCalls}; !reflect.DeepEqual(got, want) {
				t.Errorf("reply = %q, want %q", got, want)
			}
		})
	}
}

func TestStreamKeepsReasoningOfAnItemThatWasNeverAdded(t *testing.T) {
	d := NewStreamDecoder()
	for _, data := range []string{streamCreated, itemDone(0, thoughtFinished)} {
		evs, err := d.Decode([]byte(data))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if ev.Type == llm.EventItemEnd && ev.Opaque != nil && ev.Opaque.Data == "gAAA" {
				return
			}
		}
	}
	t.Error("the item's encrypted reasoning is lost")
}

func TestReasoningClosedByFinalResponse(t *testing.T) {
	for _, c := range []struct {
		name, added, final string
		want               *llm.Opaque
	}{
		{"matching item", thoughtStarted, thoughtFinished, &llm.Opaque{Format: llm.FormatOpenAIResponses, Data: "gAAA"}},
		{"another item", thoughtStarted, strings.Replace(thoughtFinished, "rs_1", "rs_2", 1), nil},
		{"another kind", strings.Replace(messageStarted, "msg_1", "rs_1", 1), thoughtFinished, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := NewStreamDecoder()
			var ends []*llm.Opaque
			for _, data := range []string{streamCreated, itemAdded(0, c.added), streamCompleted(c.final)} {
				evs, err := d.Decode([]byte(data))
				if err != nil {
					t.Fatal(err)
				}
				for _, ev := range evs {
					if ev.Type == llm.EventItemEnd {
						ends = append(ends, ev.Opaque)
					}
				}
			}
			if len(ends) != 1 {
				t.Fatalf("got %d item ends, want one", len(ends))
			}
			if !reflect.DeepEqual(ends[0], c.want) {
				t.Errorf("reasoning metadata = %+v, want %+v", ends[0], c.want)
			}
		})
	}
}
