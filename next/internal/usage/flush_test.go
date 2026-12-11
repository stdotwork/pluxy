package usage

import (
	"testing"
	"time"
)

func TestFlushWaitsForAWriterThatIsSlowButWriting(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	s, err := openStore(Options{Dir: t.TempDir()}, c.now, func(string, []byte) error {
		time.Sleep(40 * time.Millisecond)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	s.flushTimeout = 500 * time.Millisecond

	const added = 20
	for range added {
		s.Add(Event{Timestamp: c.now(), Model: "m"})
	}
	s.flushWriter()

	if got := s.writtenSeq.Load(); got != added {
		t.Errorf("after a flush the writer has written up to record %d, want %d", got, added)
	}
}

func TestFlushGivesUpOnAWriterThatWritesNothing(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	release := make(chan struct{})
	s, err := openStore(Options{Dir: t.TempDir()}, c.now, func(string, []byte) error {
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		close(release)
		s.Close()
	})
	s.flushTimeout = 50 * time.Millisecond
	s.Add(Event{Timestamp: c.now(), Model: "m"})

	done := make(chan struct{})
	go func() {
		s.flushWriter()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a flush of a writer that writes nothing never returned")
	}
}
