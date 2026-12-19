package usage

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"
)

func TestCloseWaitsForAWriterThatKeepsWriting(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	var written atomic.Int64
	s, err := openStore(Options{Dir: t.TempDir()}, c.now, func(_ string, _ []byte) error {
		time.Sleep(40 * time.Millisecond)
		written.Add(1)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.closeTimeout = 200 * time.Millisecond
	s.saveSeq = func([]byte) error { return nil }

	const events = 20
	for i := range events {
		s.Add(Event{Timestamp: c.now(), Model: fmt.Sprintf("m-%d", i)})
	}
	start := time.Now()
	if err := s.Close(); err != nil {
		t.Fatalf("Close after %v with the writer still writing: %v", time.Since(start), err)
	}
	if n := written.Load(); n != events {
		t.Fatalf("the writer wrote %d events before Close returned, want %d", n, events)
	}
}

func TestCloseGivesUpOnAWriterThatStopsWriting(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	release := make(chan struct{})
	writing := make(chan struct{}, 1)
	s, err := openStore(Options{Dir: t.TempDir()}, c.now, func(_ string, _ []byte) error {
		select {
		case writing <- struct{}{}:
		default:
		}
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	s.closeTimeout = 200 * time.Millisecond
	defer func() {
		close(release)
		<-s.done
	}()

	s.Add(Event{Timestamp: c.now(), Model: "stuck"})
	<-writing
	start := time.Now()
	if err := s.Close(); !errors.Is(err, ErrCloseTimeout) {
		t.Fatalf("Close with a stuck writer: %v, want ErrCloseTimeout", err)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("Close waited %v on a writer that wrote nothing, want about the close timeout", took)
	}
}
