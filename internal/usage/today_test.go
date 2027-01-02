package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"
)

func TestHourlyOverflowMatchesFullReplay(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	c := &clock{t: now}
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 3}, c.now, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	check := func() Summary {
		t.Helper()
		s.Flush()
		f := Filter{Since: c.now().Add(-7 * 24 * time.Hour)}
		want := replaySummary(s, f, time.Hour, 169)
		got := s.Summarize(f, time.Hour, 0)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("incremental summary differs from full replay at %v: got %+v, want %+v", c.now(), got, want)
		}
		return got
	}
	for i := range 12 {
		cost := 0.0000000004
		e := Event{
			Timestamp: now.Add(-time.Duration(i) * time.Hour), Model: fmt.Sprintf("m%d", i%3),
			Provider: "p", Account: "a", KeyID: "k", Device: "d", DeviceName: "old",
			LatencyMS: int64(100 + i), TTFTMS: i64(int64(i)), Failed: i%4 == 0,
			Tokens: Tokens{Input: i64(3), Output: i64(4), Total: i64(7)}, CostUSD: &cost,
		}
		if i%2 == 0 {
			e.AccountKind = KindSubscription
		}
		s.Add(e)
	}
	got := check()
	got.Series[len(got.Series)-1].Requests = 42
	got.Accounts[0].Label = "changed"
	*got.Oldest = time.Time{}
	c.add(time.Minute)
	check()
	s.Add(Event{Timestamp: now.Add(-11 * time.Hour), Model: "late", Device: "d", DeviceName: "renamed", CostMissing: MissingPrice})
	check()
	if _, err := s.Import([]Event{{Timestamp: now.Add(-11*time.Hour - time.Minute), Model: "import"}}); err != nil {
		t.Fatal(err)
	}
	check()
	s.Add(Event{Timestamp: now.Add(-24 * time.Hour), Model: "yesterday"})
	check()
	s.Add(Event{Timestamp: now.Add(-25 * time.Hour), Model: "late yesterday"})
	check()
	if got := s.Summarize(Filter{Since: now.Add(-90 * time.Minute)}, time.Hour, 0); got.Requests != 2 {
		t.Fatalf("partial day counted %d requests, want 2", got.Requests)
	}
	c.add(time.Hour)
	check()
	c.add(12 * time.Hour)
	for range 5 {
		s.Add(Event{Timestamp: c.now(), Model: "new day"})
	}
	check()
	check()
}

func TestHourlyOverflowPendingWritesAndConcurrentReaders(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-11-19.jsonl")
	appendEvents(t, path, Event{Seq: 1, Timestamp: now}, Event{Seq: 2, Timestamp: now})
	w := dayWriter{dir: dir}
	defer w.close()
	release := make(chan struct{})
	s, err := openStore(Options{Dir: dir, MaxEvents: 1}, func() time.Time { return now }, func(day string, line []byte) error {
		<-release
		return w.append(day, line)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	s.flushTimeout = 25 * time.Millisecond
	f := Filter{Since: now.Add(-7 * 24 * time.Hour)}
	check := func(want int64) {
		t.Helper()
		got := s.Summarize(f, time.Hour, 0)
		if got.Requests != want || got.Series[len(got.Series)-1].Requests != want {
			t.Errorf("got %d requests (%d this hour), want %d", got.Requests, got.Series[len(got.Series)-1].Requests, want)
		}
		got.Series[0].Requests++
	}
	check(2)
	s.Add(Event{Timestamp: now})
	check(3)
	check(3)
	unblock()
	s.Flush()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { check(3) })
	}
	wg.Wait()
}

func TestHourlyOverflowFallsBackToRingAndRecovers(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-11-19.jsonl")
	appendEvents(t, path, Event{Seq: 1, Timestamp: now}, Event{Seq: 2, Timestamp: now})
	s, err := openStore(Options{Dir: dir, MaxEvents: 1}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := func(want int64) {
		t.Helper()
		got := s.Summarize(Filter{Since: now.Add(-7 * 24 * time.Hour)}, time.Hour, 0)
		if got.Requests != want {
			t.Fatalf("got %d requests, want %d", got.Requests, want)
		}
	}
	check(2)
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	check(1)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	appendEvents(t, path, Event{Seq: 1, Timestamp: now}, Event{Seq: 2, Timestamp: now}, Event{Seq: 3, Timestamp: now})
	check(3)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".old", path); err != nil {
		t.Fatal(err)
	}
	check(2)
}

func TestSpendSnapshotDuringPaidCompletion(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 1}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	yesterday := now.Add(-24 * time.Hour)
	s.Add(Event{Timestamp: yesterday, Model: "old"})
	e := Event{Timestamp: now, Model: "paid", Account: "a", KeyID: "local", HomeKey: &Key{ID: "shared"}, CostUSD: new(.25)}
	s.Add(e)
	s.Add(Event{Timestamp: now, Model: "free"})
	s.Flush()

	written := make(chan struct{})
	release := make(chan struct{})
	s.OnAdd(func(e Event) {
		if e.CostUSD == nil {
			return
		}
		s.Flush()
		close(written)
		<-release
	})
	var completion chan uint64
	s.onReadRaw = func(day string) {
		if day != yesterday.Format(dayLayout) || completion != nil {
			return
		}
		completion = make(chan uint64, 1)
		started := make(chan struct{})
		go func() {
			close(started)
			completion <- s.Add(e)
		}()
		<-started
		s.Add(Event{Timestamp: now, Model: "free"})
		select {
		case <-written:
		case <-time.After(150 * time.Millisecond):
		}
	}
	f := Filter{Since: now.Truncate(24 * time.Hour).Add(-48 * time.Hour)}
	snap := s.SpendSnapshot(f)
	close(release)
	if completion == nil {
		t.Fatal("did not read yesterday")
	}
	seq := <-completion
	want := .25
	if seq <= snap.Through {
		want = .5
	}
	if local, shared, account := snap.Spent("key", "local"), snap.Spent("key", "shared"), snap.Spent("account", "a"); local != want || shared != want || account != want {
		t.Errorf("through %d, completion %d: local %v, shared %v, account %v, want %v each", snap.Through, seq, local, shared, account, want)
	}
	if got := s.SpendSnapshot(f).Spent("key", "shared"); got != .5 {
		t.Errorf("after completion: shared %v, want .5", got)
	}
}
