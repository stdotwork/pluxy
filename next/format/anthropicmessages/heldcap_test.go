package anthropicmessages

import (
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

type eventLog struct {
	events []string
	sizes  []int
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.events = append(l.events, string(p[:min(len(p), 300)]))
	l.sizes = append(l.sizes, len(p))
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

const heldCapMessage = `"message":"the upstream stream held more than 128 MiB of text that could not be sent yet, the limit for a streamed reply"`

func TestStreamWriterEndsAStreamThatHoldsMoreThanTheReplyLimit(t *testing.T) {
	const queued = 8
	chunk := strings.Repeat("a", llm.MaxNonStreamedReplyBytes/queued)
	fillQueue := func(t *testing.T, w *StreamWriter) {
		t.Helper()
		events := []llm.Event{
			{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "c1", Model: "up", Format: llm.FormatOpenAIChat}},
			{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
		}
		for i := 1; i <= queued; i++ {
			events = append(events,
				llm.Event{Type: llm.EventItemStart, Index: i, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call_" + strconv.Itoa(i), Name: "f"}},
				llm.Event{Type: llm.EventToolInputDelta, Index: i, Delta: chunk})
		}
		for _, ev := range events {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}
	write := func(t *testing.T, w *StreamWriter, events ...llm.Event) {
		t.Helper()
		for _, ev := range events {
			if err := w.Write(ev); err != nil {
				t.Fatal(err)
			}
		}
	}

	t.Run("one byte past the limit", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log)
		fillQueue(t, w)
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events at the limit, want none", n)
		}
		write(t, w,
			llm.Event{Type: llm.EventToolInputDelta, Index: 1, Delta: "b"},
			llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: "after"},
			llm.Event{Type: llm.EventItemEnd, Index: 0},
			llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
		if n := log.count("event: error"); n != 1 {
			t.Fatalf("%d error events, want 1", n)
		}
		last := log.events[len(log.events)-1]
		if !strings.HasPrefix(last, "event: error\n") || !strings.Contains(last, `"type":"api_error"`) || !strings.Contains(last, heldCapMessage) {
			t.Fatalf("last event = %q, want the error that the stream held too much", last)
		}
	})

	t.Run("at the limit, and again once the held text is sent", func(t *testing.T) {
		var log eventLog
		w := NewStreamWriter(&log)
		fillQueue(t, w)
		for i := 1; i <= queued; i++ {
			write(t, w, llm.Event{Type: llm.EventItemEnd, Index: i})
		}
		write(t, w,
			llm.Event{Type: llm.EventItemEnd, Index: 0},
			llm.Event{Type: llm.EventItemStart, Index: queued + 1, Item: &llm.ItemStart{Kind: llm.ItemMessage}},
			llm.Event{Type: llm.EventItemStart, Index: queued + 2, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call_last", Name: "f"}},
			llm.Event{Type: llm.EventToolInputDelta, Index: queued + 2, Delta: chunk},
			llm.Event{Type: llm.EventItemEnd, Index: queued + 2},
			llm.Event{Type: llm.EventItemEnd, Index: queued + 1},
			llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
		if n := log.count("event: error"); n != 0 {
			t.Fatalf("%d error events, want none", n)
		}
		if last := log.events[len(log.events)-1]; !strings.HasPrefix(last, "event: message_stop\n") {
			t.Fatalf("last event = %q, want message_stop", last)
		}
		whole := 0
		for i, e := range log.events {
			if strings.HasPrefix(e, "event: content_block_delta\n") && log.sizes[i] > len(chunk) {
				whole++
			}
		}
		if whole != queued+1 {
			t.Fatalf("%d deltas carry a whole held chunk, want %d", whole, queued+1)
		}
	})
}
