package host

import (
	"bytes"
	"context"
	"net"
	"reflect"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func bufferedStream(t *testing.T, ctx context.Context, middle ...llm.Event) *Stream {
	t.Helper()
	ours, theirs := net.Pipe()
	t.Cleanup(func() { ours.Close(); theirs.Close() })
	var both bytes.Buffer
	events := []llm.Event{{Type: llm.EventResponseStart, Response: &llm.ResponseInfo{ID: "r", Model: "m"}}}
	events = append(events, middle...)
	events = append(events, llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}})
	for _, ev := range events {
		if err := protocol.WriteFrame(&both, protocol.Reply{Event: ev}); err != nil {
			t.Fatal(err)
		}
	}
	go func() { _, _ = theirs.Write(both.Bytes()) }()
	s := &Stream{conn: ours, ctx: ctx, ext: &Extension{manifest: &Manifest{ID: "hosttest/buffered"}}, redact: &liveRedactor{base: protocol.NewRedactor()}, account: "a"}
	if ev := s.Next(); ev.Type != llm.EventResponseStart {
		t.Fatalf("first event %+v, want response.start", ev)
	}
	return s
}

func TestBufferedFrameAfterCancelIsCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := bufferedStream(t, ctx)
	cancel()
	ev := s.Next()
	if ev.Type != llm.EventError || ev.Error == nil || ev.Error.Code != llm.CodeCancelled {
		t.Fatalf("event after cancel %+v, want an error with code %s", ev, llm.CodeCancelled)
	}
}

func TestBufferedFrameAfterCloseIsNotDelivered(t *testing.T) {
	s := bufferedStream(t, context.Background())
	s.Close()
	ev := s.Next()
	if ev.Type != llm.EventError || ev.Error == nil || ev.Error.Code != llm.CodeExtensionCrashed {
		t.Fatalf("event after Close %+v, want an error with code %s", ev, llm.CodeExtensionCrashed)
	}
}

func TestBufferedEventsStayIndependent(t *testing.T) {
	want := []llm.Event{
		{Type: llm.EventItemStart, Item: &llm.ItemStart{Kind: llm.ItemMessage}, Raw: []byte(`{"first":1}`)},
		{Type: llm.EventTextDelta, Delta: "first", Raw: []byte(`{"part":1}`)},
		{Type: llm.EventTextDelta, Delta: "second"},
		{Type: llm.EventItemEnd},
		{Type: llm.EventItemStart, Index: 1, Item: &llm.ItemStart{Kind: llm.ItemReasoning}, Raw: []byte(`{"last":2}`)},
		{Type: llm.EventItemEnd, Index: 1},
	}
	s := bufferedStream(t, t.Context(), want...)
	got := make([]llm.Event, len(want))
	for i := range got {
		got[i] = s.Next()
	}
	end := s.Next()
	if end.Type != llm.EventFinish || !reflect.DeepEqual(end, s.Next()) {
		t.Fatalf("terminal event did not repeat: %+v", end)
	}
	for i, ev := range got {
		if !reflect.DeepEqual(ev, want[i]) {
			t.Errorf("event %d: %+v, want %+v", i, ev, want[i])
		}
	}
}
