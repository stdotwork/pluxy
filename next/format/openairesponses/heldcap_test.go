package openairesponses

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

type eventLog struct {
	events []string
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.events = append(l.events, string(p[:min(len(p), 300)]))
	return len(p), nil
}

func (l *eventLog) count(prefix string) int {
	n := 0
	for _, e := range l.events {
		if strings.HasPrefix(e, prefix) {
			n++
		}
	}
	return n
}

func TestStreamWriterEndsAStreamThatKeepsMoreThanTheReplyLimit(t *testing.T) {
	const items = 8
	chunk := strings.Repeat("a", llm.MaxNonStreamedReplyBytes/items)
	const tail = "tail"
	write := func(t *testing.T, w *StreamWriter, events ...llm.Event) {
		t.Helper()
		for _, ev := range events {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill := func(t *testing.T, w *StreamWriter, short int) {
		t.Helper()
		write(t, w, llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "up", Format: llm.FormatOpenAIChat}})
		for i := range items {
			delta := chunk
			if i == items-1 {
				delta = chunk[short:]
			}
			write(t, w,
				llm.Event{Type: llm.EventItemStart, Index: i, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
				llm.Event{Type: llm.EventTextDelta, Index: i, Delta: delta})
		}
	}

	t.Run("one byte past the limit", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log, llm.Request{Model: "m"})
		fill(t, w, 0)
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events at the limit, want none", n)
		}
		write(t, w,
			llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: "b"},
			llm.Event{Type: llm.EventItemEnd, Index: 0},
			llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
		if n := log.count("event: error"); n != 1 {
			t.Fatalf("%d error events, want 1", n)
		}
		last := log.events[len(log.events)-1]
		if !strings.HasPrefix(last, "event: error\n") || !strings.Contains(last, `"message":"the upstream stream held more than 128 MiB of text that could not be sent yet, the limit for a streamed reply"`) {
			t.Fatalf("last event = %q, want the error that the stream kept too much", last)
		}
	})

	t.Run("at the limit", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log, llm.Request{Model: "m"})
		fill(t, w, len(tail))
		for i := range items {
			write(t, w, llm.Event{Type: llm.EventItemEnd, Index: i})
		}
		write(t, w,
			llm.Event{Type: llm.EventItemStart, Index: items, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			llm.Event{Type: llm.EventTextDelta, Index: items, Delta: tail})
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events, want none", n)
		}
		if n := log.count("event: response.output_item.done\n"); n != items {
			t.Fatalf("%d items done, want %d", n, items)
		}
		if last := log.events[len(log.events)-1]; !strings.HasPrefix(last, "event: response.output_text.delta\n") || !strings.Contains(last, `"delta":"tail"`) {
			t.Fatalf("last event = %q, want the tail delta", last)
		}
	})
}

func TestNativeStreamWriterEndsAStreamThatKeepsMoreThanTheReplyLimit(t *testing.T) {
	const items = 8
	item := func(i int, text string) string {
		return `{"id":"msg_` + strconv.Itoa(i) + `","type":"message","content":[{"type":"output_text","text":"` + text + `"}]}`
	}
	native := func(raw string) llm.Event { return llm.Event{Type: llm.EventNative, Raw: json.RawMessage(raw)} }
	done := func(i int, text string) llm.Event {
		return native(`{"type":"response.output_item.done","output_index":` + strconv.Itoa(i) + `,"item":` + item(i, text) + `}`)
	}
	text := strings.Repeat("a", llm.MaxNonStreamedReplyBytes/items-len(item(0, "")))
	write := func(t *testing.T, w *StreamWriter, events ...llm.Event) {
		t.Helper()
		for _, ev := range events {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	fill := func(t *testing.T, w *StreamWriter) {
		t.Helper()
		write(t, w, llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "up", Format: format},
			Raw: json.RawMessage(`{"type":"response.created","response":{"id":"r1","status":"in_progress","output":[]}}`)})
		for i := range items {
			write(t, w, done(i, text))
		}
	}

	t.Run("an item past the limit", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log, llm.Request{Model: "m"})
		fill(t, w)
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events at the limit, want none", n)
		}
		write(t, w,
			done(items, ""),
			native(`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[]}}`))
		if n := log.count("event: error"); n != 1 {
			t.Fatalf("%d error events, want 1", n)
		}
		last := log.events[len(log.events)-1]
		if !strings.HasPrefix(last, "event: error\n") || !strings.Contains(last, `"message":"the upstream stream held more than 128 MiB of text that could not be sent yet, the limit for a streamed reply"`) {
			t.Fatalf("last event = %q, want the error that the stream kept too much", last)
		}
	})

	t.Run("at the limit, and again once a kept item is replaced", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log, llm.Request{Model: "m"})
		fill(t, w)
		write(t, w,
			done(0, ""),
			done(items, text[len(item(items, "")):]),
			native(`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message"}]}}`))
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events, want none", n)
		}
		if n := log.count("event: response.output_item.done\n"); n != items+2 {
			t.Fatalf("%d items done, want %d", n, items+2)
		}
		if last := log.events[len(log.events)-1]; !strings.HasPrefix(last, "event: response.completed\n") {
			t.Fatalf("last event = %q, want response.completed", last)
		}
	})

	t.Run("nothing is kept when the client keeps the output", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log, llm.Request{Model: "m"})
		w.KeepOutput = true
		fill(t, w)
		write(t, w, done(items, text))
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events, want none", n)
		}
	})
}
