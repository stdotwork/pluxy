package anthropicmessages

import (
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

type eventLog struct {
	events []string
}

func (l *eventLog) Write(p []byte) (int, error) {
	l.events = append(l.events, string(p))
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

const heldLimit = 1024

type heldStream struct {
	t   *testing.T
	log eventLog
	w   *StreamWriter
}

func newHeldStream(t *testing.T) *heldStream {
	s := &heldStream{t: t}
	s.w = NewStreamWriter(&s.log)
	s.w.held.Limit = heldLimit
	s.write(
		llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "c1", Model: "up", Format: llm.FormatOpenAIChat}},
		llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemMessage}})
	return s
}

func (s *heldStream) write(events ...llm.Event) {
	s.t.Helper()
	for _, ev := range events {
		if err := s.w.Write(ev); err != nil {
			s.t.Fatalf("%s: %v", ev.Type, err)
		}
	}
}

func (s *heldStream) overflows(ev llm.Event, later ...llm.Event) {
	s.t.Helper()
	err := s.w.Write(ev)
	var e *llm.Error
	if !errors.As(err, &e) || e.Code != llm.CodeUpstream || !strings.HasPrefix(e.Message, "the upstream stream held more than ") {
		s.t.Fatalf("%s returned %v, want the error that the stream held too much", ev.Type, err)
	}
	s.write(later...)
	if n := s.log.count("event: error\n"); n != 1 {
		s.t.Fatalf("%d error events, want 1", n)
	}
	if last := s.log.events[len(s.log.events)-1]; !strings.HasPrefix(last, "event: error\n") || !strings.Contains(last, `"message":"`+e.Message+`","type":"api_error"`) {
		s.t.Fatalf("last event = %q, want the error that the stream held too much", last)
	}
}

func (s *heldStream) noError() {
	s.t.Helper()
	if n := s.log.count("event: error\n"); n != 0 {
		s.t.Fatalf("%d error events, want none", n)
	}
}

func toolStart(i int) llm.Event {
	return llm.Event{Type: llm.EventItemStart, Index: i, Item: &llm.ItemStart{Kind: llm.ItemToolCall, CallID: "call", Name: "f"}}
}

func toolDelta(i, n int) llm.Event {
	return llm.Event{Type: llm.EventToolInputDelta, Index: i, Delta: strings.Repeat("a", n)}
}

func TestStreamWriterEndsAStreamThatHoldsMoreThanItsLimit(t *testing.T) {
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	t.Run("one byte past the limit", func(t *testing.T) {
		s := newHeldStream(t)
		s.write(toolStart(1), toolDelta(1, heldLimit/2), toolStart(2), toolDelta(2, heldLimit/2))
		s.noError()
		s.overflows(toolDelta(2, 1), llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: "after"}, llm.Event{Type: llm.EventItemEnd, Index: 0}, finish)
	})
	t.Run("the delta of the open block is not held", func(t *testing.T) {
		s := newHeldStream(t)
		s.write(llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: strings.Repeat("a", 2*heldLimit)}, toolStart(1), toolDelta(1, heldLimit))
		s.noError()
	})
	t.Run("held text is given back once its block opens", func(t *testing.T) {
		s := newHeldStream(t)
		s.write(toolStart(1), toolDelta(1, heldLimit), llm.Event{Type: llm.EventItemEnd, Index: 1}, llm.Event{Type: llm.EventItemEnd, Index: 0},
			llm.Event{Type: llm.EventItemStart, Index: 2, Item: &llm.ItemStart{Kind: llm.ItemMessage}}, toolStart(3),
			llm.Event{Type: llm.EventToolInputDelta, Index: 3, Delta: strings.Repeat("b", heldLimit)},
			llm.Event{Type: llm.EventItemEnd, Index: 3}, llm.Event{Type: llm.EventItemEnd, Index: 2}, finish)
		s.noError()
		events := strings.Join(s.log.events, "")
		for _, char := range []string{"a", "b"} {
			want := `"partial_json":"` + strings.Repeat(char, heldLimit) + `"`
			if n := strings.Count(events, want); n != 1 {
				t.Fatalf("got %d complete %q tool deltas, want 1", n, char)
			}
		}
		if last := s.log.events[len(s.log.events)-1]; !strings.HasPrefix(last, "event: message_stop\n") {
			t.Fatalf("last event = %q, want message_stop", last)
		}
	})
	t.Run("a waiting block started again still holds its text until it is sent", func(t *testing.T) {
		s := newHeldStream(t)
		s.write(toolStart(1), toolDelta(1, heldLimit), toolStart(1))
		s.overflows(toolDelta(1, 1), finish)
	})
	t.Run("the signature of a held block counts", func(t *testing.T) {
		s := newHeldStream(t)
		s.write(llm.Event{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			llm.Event{Type: llm.EventReasoningDelta, Index: 1, Delta: strings.Repeat("a", heldLimit/2)})
		s.overflows(llm.Event{Type: llm.EventItemEnd, Index: 1, Opaque: &llm.Opaque{Format: llm.FormatGeminiGenerate, Data: strings.Repeat("s", heldLimit/2+1)}}, finish)
	})
	t.Run("a held block that ends again counts only its latest signature", func(t *testing.T) {
		s := newHeldStream(t)
		sig := &llm.Opaque{Format: llm.FormatGeminiGenerate, Data: strings.Repeat("s", heldLimit/2+1)}
		s.write(llm.Event{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			llm.Event{Type: llm.EventItemEnd, Index: 1, Opaque: sig}, llm.Event{Type: llm.EventItemEnd, Index: 1, Opaque: sig},
			toolStart(2), toolDelta(2, heldLimit/2-1))
		s.noError()
		s.overflows(toolDelta(2, 1))
	})
	t.Run("a held signature is given back once its block opens", func(t *testing.T) {
		s := newHeldStream(t)
		s.write(llm.Event{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			llm.Event{Type: llm.EventItemEnd, Index: 1, Opaque: &llm.Opaque{Format: llm.FormatGeminiGenerate, Data: strings.Repeat("s", heldLimit)}},
			llm.Event{Type: llm.EventItemEnd, Index: 0}, toolStart(2), toolStart(3), toolDelta(3, heldLimit))
		s.noError()
	})
}
