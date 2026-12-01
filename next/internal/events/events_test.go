package events

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

func next(t *testing.T, s *Subscription) management.Event {
	t.Helper()
	select {
	case ev, ok := <-s.Events():
		if !ok {
			t.Fatal("the subscription ended")
		}
		return ev
	default:
		t.Fatal("no event waiting")
	}
	return management.Event{}
}

func TestPublishReachesOnlySubscribersOfTheType(t *testing.T) {
	b := New()
	all := b.Subscribe(nil, "")
	pkgs := b.Subscribe([]string{management.EventPackageChanged}, "")
	other := b.Subscribe([]string{"account.changed"}, "")
	if err := b.Publish(management.EventPackageChanged, management.PackageChanged{ID: "acme/sunset", OldState: management.PackageNotInstalled, State: "active"}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []*Subscription{all, pkgs} {
		ev := next(t, s)
		var d management.PackageChanged
		if err := json.Unmarshal(ev.Data, &d); err != nil {
			t.Fatal(err)
		}
		if ev.ID != 1 || ev.Type != management.EventPackageChanged || d.ID != "acme/sunset" || d.State != "active" || ev.At.IsZero() {
			t.Fatalf("event = %+v, data %+v", ev, d)
		}
	}
	if len(other.Events()) != 0 {
		t.Fatal("a subscriber of another type got the event")
	}
}

func TestASubscriberAboutOnePackageGetsOnlyItsEvents(t *testing.T) {
	b := New()
	mine := b.Subscribe([]string{management.EventPackageLog}, "acme/mine")
	every := b.Subscribe(nil, "")
	for _, id := range []string{"acme/other", "acme/mine"} {
		if err := b.PublishAbout(management.EventPackageLog, id, management.PackageLog{ID: id, Line: "hello"}); err != nil {
			t.Fatal(err)
		}
	}
	_ = b.Publish(management.EventPackageLog, management.PackageLog{Line: "about no package"})
	var d management.PackageLog
	if ev := next(t, mine); json.Unmarshal(ev.Data, &d) != nil || d.ID != "acme/mine" || len(mine.Events()) != 0 {
		t.Fatalf("the subscriber about acme/mine got %s and %d more", ev.Data, len(mine.Events()))
	}
	if n := len(every.Events()); n != 3 {
		t.Fatalf("a subscriber about every package got %d events, want 3", n)
	}
}

func TestAFullQueueDropsAndTheNextEventCountsTheLoss(t *testing.T) {
	b := New()
	s := b.Subscribe(nil, "")
	for range QueueSize + 3 {
		_ = b.Publish("x", struct{}{})
	}
	for range QueueSize {
		next(t, s)
	}
	_ = b.Publish("x", struct{}{})
	if ev := next(t, s); ev.Lost != 3 || ev.ID != QueueSize+4 {
		t.Fatalf("event after the drops = id %d lost %d, want id %d lost 3", ev.ID, ev.Lost, QueueSize+4)
	}
	_ = b.Publish("x", struct{}{})
	if ev := next(t, s); ev.Lost != 0 {
		t.Fatalf("lost = %d after a delivered event, want 0", ev.Lost)
	}
}

func TestNoSubscriberMeansNothingIsBuilt(t *testing.T) {
	b := New()
	if err := b.Publish("x", func() {}); err != nil {
		t.Fatalf("publish with no subscriber = %v, want nothing marshalled", err)
	}
	s := b.Subscribe(nil, "")
	if err := b.Publish("x", func() {}); err == nil {
		t.Fatal("an unmarshallable event published without an error")
	}
	s.Close()
	if b.Listening() {
		t.Fatal("still listening after the only subscription closed")
	}
}

func TestDisconnectEndsTheStreamsButNotTheBus(t *testing.T) {
	b := New()
	s := b.Subscribe(nil, "")
	b.Disconnect()
	if _, ok := <-s.Events(); ok {
		t.Fatal("subscription still open after a disconnect")
	}
	s.Close()
	again := b.Subscribe(nil, "")
	if err := b.Publish("x", struct{}{}); err != nil {
		t.Fatal(err)
	}
	if ev := next(t, again); ev.Type != "x" {
		t.Fatalf("event after reconnecting = %+v", ev)
	}
}

func TestDisconnectKeepsKeptSubscriptions(t *testing.T) {
	b := New()
	stream := b.Subscribe(nil, "")
	kept := b.SubscribeKept([]string{"x"})
	b.Disconnect()
	if _, ok := <-stream.Events(); ok {
		t.Fatal("a management stream is still open after a disconnect")
	}
	if err := b.Publish("x", struct{}{}); err != nil {
		t.Fatal(err)
	}
	if ev := next(t, kept); ev.Type != "x" {
		t.Fatalf("kept subscription got %+v", ev)
	}
	b.Close()
	if _, ok := <-kept.Events(); ok {
		t.Fatal("a kept subscription is still open after the bus closed")
	}
	if b.Listening() {
		t.Fatal("still listening after close")
	}
}

func TestCloseEndsEverySubscription(t *testing.T) {
	b := New()
	s := b.Subscribe(nil, "")
	b.Close()
	if _, ok := <-s.Events(); ok {
		t.Fatal("subscription still open after the bus closed")
	}
	s.Close()
	late := b.Subscribe(nil, "")
	if _, ok := <-late.Events(); ok {
		t.Fatal("a subscription made after close is open")
	}
	if err := b.Publish("x", struct{}{}); err != nil || b.Listening() {
		t.Fatalf("publish after close = %v, listening %v", err, b.Listening())
	}
}
