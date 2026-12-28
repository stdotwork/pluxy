package openairesponses

import (
	"encoding/json"
	"errors"
	"strconv"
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

func newHeldStream(t *testing.T, start llm.Event, keepOutput bool) *heldStream {
	s := &heldStream{t: t}
	s.w = NewStreamWriter(&s.log, llm.Request{Model: "m"})
	s.w.held.Limit = heldLimit
	s.w.KeepOutput = keepOutput
	s.write(start)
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
		s.t.Fatalf("%s returned %v, want the error that the stream kept too much", ev.Type, err)
	}
	s.write(later...)
	if n := s.log.count("event: error\n"); n != 1 {
		s.t.Fatalf("%d error events, want 1", n)
	}
	if last := s.log.events[len(s.log.events)-1]; !strings.HasPrefix(last, "event: error\n") || !strings.Contains(last, `"message":"`+e.Message+`"`) {
		s.t.Fatalf("last event = %q, want the error that the stream kept too much", last)
	}
}

func (s *heldStream) noError() {
	s.t.Helper()
	if n := s.log.count("event: error\n"); n != 0 {
		s.t.Fatalf("%d error events, want none", n)
	}
}

var translatedStart = llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "up", Format: llm.FormatOpenAIChat}}

func messageStart(i int) llm.Event {
	return llm.Event{Type: llm.EventItemStart, Index: i, Item: &llm.ItemStart{Kind: llm.ItemMessage}}
}

func textDelta(i, n int) llm.Event {
	return llm.Event{Type: llm.EventTextDelta, Index: i, Delta: strings.Repeat("a", n)}
}

func TestStreamWriterEndsAStreamThatKeepsMoreThanItsLimit(t *testing.T) {
	finish := llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}
	t.Run("one byte past the limit", func(t *testing.T) {
		s := newHeldStream(t, translatedStart, false)
		const tail = "tail"
		s.write(messageStart(0), textDelta(0, heldLimit-len(tail)), llm.Event{Type: llm.EventItemEnd, Index: 0},
			messageStart(1), llm.Event{Type: llm.EventTextDelta, Index: 1, Delta: tail})
		s.noError()
		if n := s.log.count("event: response.output_item.done\n"); n != 1 {
			t.Fatalf("got %d completed items, want 1", n)
		}
		last := s.log.events[len(s.log.events)-1]
		if !strings.HasPrefix(last, "event: response.output_text.delta\n") || !strings.Contains(last, `"delta":"tail"`) {
			t.Fatalf("last event at the limit = %q, want the complete tail delta", last)
		}
		s.overflows(textDelta(1, 1), llm.Event{Type: llm.EventItemEnd, Index: 1}, finish)
	})
	t.Run("at the limit", func(t *testing.T) {
		s := newHeldStream(t, translatedStart, false)
		s.write(messageStart(0), textDelta(0, heldLimit), llm.Event{Type: llm.EventItemEnd, Index: 0}, finish)
		s.noError()
		if last := s.log.events[len(s.log.events)-1]; !strings.HasPrefix(last, "event: response.completed\n") {
			t.Fatalf("last event = %q, want response.completed", last)
		}
	})
	t.Run("encrypted reasoning counts", func(t *testing.T) {
		s := newHeldStream(t, translatedStart, false)
		s.write(llm.Event{Type: llm.EventItemStart, Index: 0, Item: &llm.ItemStart{Kind: llm.ItemReasoning}},
			llm.Event{Type: llm.EventReasoningDelta, Index: 0, Delta: strings.Repeat("a", heldLimit/2)})
		s.overflows(llm.Event{Type: llm.EventItemEnd, Index: 0, Opaque: &llm.Opaque{Format: llm.FormatOpenAIResponses, Data: strings.Repeat("e", heldLimit/2+1)}}, finish)
	})
}

func TestNativeStreamWriterEndsAStreamThatKeepsMoreThanItsLimit(t *testing.T) {
	item := func(i int, text string) string {
		return `{"id":"msg_` + strconv.Itoa(i) + `","type":"message","content":[{"type":"output_text","text":"` + text + `"}]}`
	}
	native := func(raw string) llm.Event { return llm.Event{Type: llm.EventNative, Raw: json.RawMessage(raw)} }
	done := func(i int, size int) llm.Event {
		return native(`{"type":"response.output_item.done","output_index":` + strconv.Itoa(i) + `,"item":` + item(i, strings.Repeat("a", size-len(item(i, "")))) + `}`)
	}
	start := llm.Event{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r1", Model: "up", Format: format},
		Raw: json.RawMessage(`{"type":"response.created","response":{"id":"r1","status":"in_progress","output":[]}}`)}
	completed := native(`{"type":"response.completed","response":{"id":"r1","status":"completed","output":[]}}`)

	t.Run("an item past the limit", func(t *testing.T) {
		s := newHeldStream(t, start, false)
		s.write(done(0, heldLimit/2), done(1, heldLimit/2))
		s.noError()
		s.overflows(done(2, len(item(2, ""))), completed)
	})
	t.Run("at the limit, and again once a kept item is replaced", func(t *testing.T) {
		s := newHeldStream(t, start, false)
		s.write(done(0, heldLimit/2), done(1, heldLimit/2), done(0, len(item(0, ""))), done(2, heldLimit/2-len(item(0, ""))), completed)
		s.noError()
		if n := s.log.count("event: response.output_item.done\n"); n != 4 {
			t.Fatalf("got %d done events, want 4 including the replacement", n)
		}
		last := s.log.events[len(s.log.events)-1]
		if !strings.HasPrefix(last, "event: response.completed\n") || !strings.Contains(last, item(0, "")) || !strings.Contains(last, `"id":"msg_2"`) {
			t.Fatalf("last event = %q, want response.completed with the kept items", last)
		}
	})
	t.Run("nothing is kept when the client keeps the output", func(t *testing.T) {
		s := newHeldStream(t, start, true)
		s.write(done(0, heldLimit), done(1, heldLimit), completed)
		s.noError()
	})
}
