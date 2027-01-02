package usage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/synctest"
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
	s.Flush()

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
		s.Flush()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a flush of a writer that writes nothing never returned")
	}
}

func TestSyncPutsEveryDayWrittenSinceOnTheDisk(t *testing.T) {
	c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
	s, err := openStore(Options{Dir: t.TempDir()}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	var synced []string
	s.syncFile = func(f *os.File) error {
		synced = append(synced, filepath.Base(f.Name()))
		return f.Sync()
	}
	s.Add(Event{Timestamp: c.now().Add(-24 * time.Hour), Model: "m"})
	s.Add(Event{Timestamp: c.now(), Model: "m"})
	s.Flush()
	if len(synced) != 0 {
		t.Fatalf("a flush synced %v", synced)
	}
	s.Sync()
	slices.Sort(synced)
	if want := []string{"2026-11-18" + daySuffix, "2026-11-19" + daySuffix}; !slices.Equal(synced, want) {
		t.Fatalf("synced %v, want %v", synced, want)
	}
	s.Sync()
	if len(synced) != 2 {
		t.Fatalf("a second sync with nothing new synced again: %v", synced)
	}
}

func TestSpendSnapshotWaitsForTheFirstRecordAcrossMidnight(t *testing.T) {
	dir := t.TempDir()
	synctest.Test(t, func(t *testing.T) {
		c := &clock{t: time.Date(2026, 11, 18, 23, 59, 59, 0, time.UTC)}
		w := dayWriter{dir: dir}
		defer w.close()
		s, err := openStore(Options{Dir: dir}, c.now, func(day string, line []byte) error {
			time.Sleep(time.Second)
			return w.append(day, line)
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		seq := s.Add(Event{Timestamp: c.now(), Model: "m", KeyID: "local", HomeKey: &Key{ID: "home"}, CostUSD: new(.25)})
		c.add(2 * time.Second)
		snap := s.SpendSnapshot(Filter{Since: c.now().AddDate(0, 0, -1)})
		if snap.Through != seq || snap.Spent("key", "home") != .25 || snap.Requests != 1 {
			t.Fatalf("through %d, charged %v for %d requests, want .25 for the first request", snap.Through, snap.Spent("key", "home"), snap.Requests)
		}
	})
}
