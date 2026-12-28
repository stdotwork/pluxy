package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/contrib"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func startTap(t *testing.T, ctx context.Context, p *Package) func(llm.Event) {
	t.Helper()
	steps := p.Steps()
	if len(steps.Reply) != 1 {
		t.Fatalf("the package has %d reply steps, want 1", len(steps.Reply))
	}
	tap := steps.Reply[0].Reply(ctx, &contrib.Reply{Entry: contrib.EntryGenerate, Model: "m"})
	if tap == nil {
		t.Fatal("no tap")
	}
	return tap
}

func deltas(from, n int) []llm.Event {
	var out []llm.Event
	for i := from; i < from+n; i++ {
		out = append(out, llm.Event{Type: llm.EventTextDelta, Index: 0, Delta: fmt.Sprintf("e%d", i)})
	}
	return out
}

var finishEvent = llm.Event{Type: llm.EventFinish, Finish: &llm.Finish{Reason: llm.FinishStop}}

func delivered(fc *fakeCaller) (batches [][]llm.Event, all []llm.Event) {
	for _, c := range fc.calls() {
		batches = append(batches, c.call.Events)
		all = append(all, c.call.Events...)
	}
	return
}

func endsWithTerminal(fc *fakeCaller) bool {
	_, all := delivered(fc)
	return len(all) > 0 && all[len(all)-1].Terminal()
}

func TestReplyTapSendsEventsInOrderInBatchesOfAtMostSixteen(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, replyTap())
	ctx := contrib.WithInfo(context.Background(), &contrib.Info{ID: "req-9", Entry: contrib.EntryGenerate, Format: llm.FormatOpenAIChat, Model: "m"})
	tap := startTap(t, ctx, p)
	in := append(deltas(0, 100), finishEvent)
	for _, ev := range in {
		tap(ev)
	}
	eventually(t, "the terminal event to arrive", func() bool { return endsWithTerminal(fc) })
	batches, all := delivered(fc)
	if len(all) != len(in) {
		t.Fatalf("%d events delivered, want %d", len(all), len(in))
	}
	for i, ev := range all {
		if ev.Type != in[i].Type || ev.Delta != in[i].Delta {
			t.Fatalf("event %d is %+v, want %+v", i, ev, in[i])
		}
	}
	for i, b := range batches {
		if len(b) == 0 || len(b) > 16 {
			t.Errorf("batch %d holds %d events, want 1 to 16", i, len(b))
		}
		for _, ev := range b[:len(b)-1] {
			if ev.Terminal() {
				t.Errorf("batch %d holds a terminal event before its end", i)
			}
		}
	}
	if len(batches) < 7 {
		t.Errorf("%d batches for %d events", len(batches), len(in))
	}
	for _, c := range fc.calls() {
		if c.call.Hook != "tap" || c.call.Phase != protocol.HookPhaseReply || c.call.Mode != protocol.HookObserve || c.call.Request.ID != "req-9" || c.call.Fields != nil || c.body != nil {
			t.Fatalf("call %+v", c.call)
		}
	}
}

func TestReplyTapSendsWhatHasGatheredWithoutWaitingForASixteenth(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, replyTap())
	tap := startTap(t, clientRequest(), p)
	for _, ev := range deltas(0, 3) {
		tap(ev)
	}
	start := time.Now()
	eventually(t, "3 events to arrive without a terminal event or 16 events", func() bool {
		_, all := delivered(fc)
		return len(all) == 3
	})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("3 events took %v to arrive", took)
	}
	for _, b := range func() [][]llm.Event { b, _ := delivered(fc); return b }() {
		if len(b) > 3 {
			t.Errorf("a batch of %d events", len(b))
		}
	}
}

func TestReplyTapFlushesAtTheTerminalEventWhateverItIs(t *testing.T) {
	for name, terminal := range map[string]llm.Event{
		"finish": finishEvent,
		"error":  {Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "upstream failed"}},
	} {
		t.Run(name, func(t *testing.T) {
			fc := &fakeCaller{}
			p, _ := newPackage(t, fc, replyTap())
			tap := startTap(t, clientRequest(), p)
			for _, ev := range deltas(0, 2) {
				tap(ev)
			}
			tap(terminal)
			eventually(t, "the terminal event to arrive", func() bool { return endsWithTerminal(fc) })
			_, all := delivered(fc)
			if len(all) != 3 || all[2].Type != terminal.Type {
				t.Errorf("delivered %+v", all)
			}
		})
	}
}

func TestReplyTapNeverHoldsTheClientsStream(t *testing.T) {
	fc, _, release := blockingCaller()
	defer release()
	p, _ := newPackage(t, fc, replyTap())
	tap := startTap(t, clientRequest(), p)
	const total = 5000
	done := make(chan struct{})
	go func() {
		for _, ev := range deltas(0, total) {
			tap(ev)
		}
		tap(finishEvent)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream waited for a tap whose program does not answer")
	}
	if len(p.async) != 1 {
		t.Errorf("%d calls hold the semaphore, want the one blocked call", len(p.async))
	}
	st := statusOf(p, "tap")
	if st.Dropped == 0 {
		t.Errorf("status %+v: nothing was dropped though the program answered nothing for %d events", st, total)
	}
	release()
	eventually(t, "the terminal event to arrive after the program answered", func() bool { return endsWithTerminal(fc) })
	_, all := delivered(fc)
	if int64(len(all))+st.Dropped < total+1 {
		t.Errorf("%d events delivered and %d dropped, want every one of %d accounted for", len(all), st.Dropped, total+1)
	}
	if len(all) >= total {
		t.Errorf("%d events delivered, want the tap to have dropped some", len(all))
	}
}

func TestReplyTapDropsAndCountsWhenNoAsyncSlotIsFree(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, replyTap())
	for range AsyncQueue {
		p.async <- struct{}{}
	}
	tap := startTap(t, clientRequest(), p)
	for _, ev := range deltas(0, 40) {
		tap(ev)
	}
	if fc.count() != 0 {
		t.Fatalf("the program was called with every slot taken")
	}
	if st := statusOf(p, "tap"); st.Dropped == 0 {
		t.Fatalf("status %+v: nothing counted as dropped", st)
	}
	for range AsyncQueue {
		<-p.async
	}
	tap(finishEvent)
	eventually(t, "the terminal event after the slots freed", func() bool { return endsWithTerminal(fc) })
}

func TestReplyTapCallsOutliveTheRequestThatStartedThem(t *testing.T) {
	var mu sync.Mutex
	var ctxErrs []error
	fc := &fakeCaller{}
	fc.reply = func(ctx context.Context, _ seen) (protocol.HookResult, []byte, *Error) {
		time.Sleep(20 * time.Millisecond)
		mu.Lock()
		ctxErrs = append(ctxErrs, ctx.Err())
		mu.Unlock()
		return protocol.HookResult{Action: protocol.HookContinue}, nil, nil
	}
	p, _ := newPackage(t, fc, replyTap())
	ctx, cancel := context.WithCancel(clientRequest())
	tap := startTap(t, ctx, p)
	for _, ev := range deltas(0, 3) {
		tap(ev)
	}
	tap(finishEvent)
	cancel()
	eventually(t, "the calls to end", func() bool { return statusOf(p, "tap").Passed >= 1 && endsWithTerminal(fc) && len(p.async) == 0 })
	mu.Lock()
	defer mu.Unlock()
	for _, err := range ctxErrs {
		if err != nil {
			t.Errorf("a tap call saw the request's cancel: %v", err)
		}
	}
	if st := statusOf(p, "tap"); st.Errors != 0 {
		t.Errorf("status %+v", st)
	}
}

func TestReplyTapFailureNeverReachesTheStream(t *testing.T) {
	for _, kind := range []Failure{Failed, TimedOut, Overloaded} {
		fc := &fakeCaller{}
		fc.fail(kind)
		p, _ := newPackage(t, fc, replyTap())
		tap := startTap(t, clientRequest(), p)
		for _, ev := range deltas(0, 20) {
			tap(ev)
		}
		tap(finishEvent)
		eventually(t, "the failed calls to end", func() bool { return fc.count() > 0 && len(p.async) == 0 && endsWithTerminal(fc) })
	}
}

func TestEveryReplyHookGetsTheEvents(t *testing.T) {
	fc := &fakeCaller{}
	one, two := replyTap(), replyTap()
	one.ID, two.ID = "one", "two"
	p, _ := newPackage(t, fc, one, two)
	tap := startTap(t, clientRequest(), p)
	for _, ev := range deltas(0, 5) {
		tap(ev)
	}
	tap(finishEvent)
	eventually(t, "both hooks to get the terminal event", func() bool {
		got := map[string]int{}
		for _, c := range fc.calls() {
			for _, ev := range c.call.Events {
				if ev.Terminal() {
					got[c.call.Hook]++
				}
			}
		}
		return got["one"] == 1 && got["two"] == 1
	})
}

func quotedRaw(n int) json.RawMessage {
	b := bytes.Repeat([]byte{'r'}, n)
	b[0], b[n-1] = '"', '"'
	return b
}

func TestReplyTapSplitsEscapedDeltas(t *testing.T) {
	fc, _, release := blockingCaller()
	defer release()
	p, _ := newPackage(t, fc, replyTap())
	tap := startTap(t, clientRequest(), p)
	tap(deltas(0, 1)[0])
	eventually(t, "the first call", func() bool { return fc.count() == 1 })
	delta := strings.Repeat("\x01", 6<<20)
	raw := quotedRaw(29 << 20)
	tap(llm.Event{Type: llm.EventTextDelta, Delta: delta})
	tap(llm.Event{Type: llm.EventTextDelta, Delta: delta, Raw: raw})
	tap(llm.Event{Type: llm.EventTextDelta, Delta: strings.Repeat("\x01", 11<<20)})
	tap(finishEvent)
	release()
	eventually(t, "the terminal event", func() bool { return endsWithTerminal(fc) })
	if dropped := statusOf(p, "tap").Dropped; dropped != 1 {
		t.Errorf("dropped %d, want only the event too large for a frame on its own", dropped)
	}
	_, all := delivered(fc)
	if len(all) != 4 || all[1].Delta != delta || all[2].Delta != delta {
		t.Fatalf("got %d events, want both deltas intact between the first and last events", len(all))
	}
	if all[2].Raw != nil {
		t.Errorf("kept %d bytes of raw alongside the escaped delta", len(all[2].Raw))
	}
	for i, c := range fc.calls() {
		if n := protocol.JSONSize(c.call); n > protocol.MaxFrame {
			t.Errorf("call %d takes %d bytes, over the %d-byte frame", i, n, protocol.MaxFrame)
		}
	}
}

func TestReplyTapKeepsEveryCallWithinOneFrame(t *testing.T) {
	fc := &fakeCaller{}
	p, _ := newPackage(t, fc, replyTap())
	tap := startTap(t, clientRequest(), p)
	in := []llm.Event{
		{Type: llm.EventTextDelta, Index: 0, Delta: "a", Raw: quotedRaw(protocol.MaxFrame + 1<<20)},
		{Type: llm.EventTextDelta, Index: 0, Delta: "b", Raw: quotedRaw(24 << 20)},
		{Type: llm.EventTextDelta, Index: 0, Delta: "c", Raw: quotedRaw(24 << 20)},
		{Type: llm.EventTextDelta, Index: 0, Delta: "d", Raw: quotedRaw(24 << 20)},
		finishEvent,
	}
	for _, ev := range in {
		tap(ev)
	}
	eventually(t, "the terminal event to arrive", func() bool { return endsWithTerminal(fc) })
	batches, all := delivered(fc)
	if len(all) != len(in) {
		t.Fatalf("%d events delivered, want %d", len(all), len(in))
	}
	for i, ev := range all {
		if ev.Delta != in[i].Delta {
			t.Fatalf("event %d has delta %q, want %q", i, ev.Delta, in[i].Delta)
		}
	}
	if all[0].Raw != nil {
		t.Errorf("the event whose raw passes a frame reached the hook with %d bytes of raw, want none", len(all[0].Raw))
	}
	for i := 1; i < 4; i++ {
		if len(all[i].Raw) != len(in[i].Raw) {
			t.Errorf("event %d reached the hook with %d bytes of raw, want its %d", i, len(all[i].Raw), len(in[i].Raw))
		}
	}
	for i, b := range batches {
		if n := protocol.JSONSize(protocol.HookCall{Events: b}); n > protocol.MaxFrame {
			t.Errorf("batch %d takes %d bytes, over the %d-byte frame", i, n, protocol.MaxFrame)
		}
	}
}
