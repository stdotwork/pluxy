package usage

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestOlderPagesContinueFromTheDayFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	var seq uint64
	for back := 9; back >= 1; back-- {
		day := now.AddDate(0, 0, -back)
		var events []Event
		for i := range 4 {
			seq++
			e := Event{Seq: seq, Timestamp: day.Add(time.Duration(i) * time.Minute), Model: fmt.Sprintf("m%d", i), Provider: "p/a"}
			if back == 7 && i == 0 {
				e.Failed, e.ErrorCode, e.Provider = true, "rate_limit", "p/b"
			}
			events = append(events, e)
		}
		if back == 5 {
			events = append(events, Event{Timestamp: day, Model: "imported"})
		}
		appendEvents(t, filepath.Join(dir, day.Format(dayLayout)+daySuffix), events...)
	}
	s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := range 3 {
		s.Add(Event{Timestamp: now.Add(-time.Duration(i) * time.Minute), Model: "today", Provider: "p/a"})
	}

	if at := s.KeptSince(); at == nil || !at.Equal(time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("kept since %v, want the first day on disk", at)
	}

	all := func(f Filter, limit int) (seqs []uint64) {
		t.Helper()
		var before uint64
		for {
			p := s.EventsBefore(f, before, limit)
			for _, e := range p.Events {
				seqs = append(seqs, e.Seq)
			}
			if !p.More {
				return seqs
			}
			if len(p.Events) != limit || p.Next != seqs[len(seqs)-1] {
				t.Fatalf("a page of %d before %d ends at %d with more to come: %v", len(p.Events), before, p.Next, seqs)
			}
			before = p.Next
		}
	}
	for _, limit := range []int{1, 5, 7, 39, 100} {
		seqs := all(Filter{}, limit)
		if len(seqs) != 39 || seqs[0] != 39 || seqs[38] != 1 || !slices.IsSortedFunc(seqs, func(a, b uint64) int { return int(b) - int(a) }) {
			t.Fatalf("pages of %d list %v, want 39 down to 1", limit, seqs)
		}
	}
	for name, f := range map[string]Filter{
		"provider":     {Provider: "p/b"},
		"error code":   {ErrorCodes: []string{"rate_limit"}},
		"between days": {Since: now.AddDate(0, 0, -7), Until: now.AddDate(0, 0, -7).Add(time.Minute)},
	} {
		if seqs := all(f, 2); !slices.Equal(seqs, []uint64{9}) {
			t.Errorf("by %s: %v, want only 9", name, seqs)
		}
	}
	if seqs := all(Filter{ErrorCodes: []string{"quota"}}, 2); seqs != nil {
		t.Errorf("an error nobody met lists %v", seqs)
	}
}

func TestARequestThatRanPastMidnightKeepsItsPlaceInTheList(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	late := time.Date(2026, 12, 20, 23, 59, 0, 0, time.UTC)
	appendEvents(t, filepath.Join(dir, "2026-12-20.jsonl"), Event{Seq: 1, Timestamp: late.Add(-time.Hour)}, Event{Seq: 4, Timestamp: late, LatencyMS: 300_000})
	appendEvents(t, filepath.Join(dir, "2026-12-21.jsonl"), Event{Seq: 2, Timestamp: late.Add(2 * time.Minute)}, Event{Seq: 3, Timestamp: late.Add(3 * time.Minute)},
		Event{Seq: 5, Timestamp: late.Add(10 * time.Minute)})
	s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p := s.EventsBefore(Filter{}, 0, 2)
	if len(p.Events) != 2 || p.Events[0].Seq != 5 || p.Events[1].Seq != 4 || !p.More {
		t.Fatalf("first page %+v, want requests 5 and 4", p)
	}
	if p = s.EventsBefore(Filter{}, p.Next, 5); len(p.Events) != 3 || p.Events[0].Seq != 3 || p.More {
		t.Fatalf("second page %+v, want requests 3, 2 and 1", p)
	}
}

func TestHistoryIgnoresUnknownRecordVersionBeforeValidRequests(t *testing.T) {
	dir := t.TempDir()
	at := transferDay(-4, 12)
	path := filepath.Join(dir, at.Format(dayLayout)+daySuffix)
	if err := os.WriteFile(path, []byte("{\"v\":2,\"seq\":99}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	appendEvents(t, path, Event{Seq: 1, Timestamp: at, Model: "m"})
	s := openTransferStore(t, dir, nil)
	p := s.EventsBefore(Filter{}, 2, 10)
	if len(p.Events) != 1 || p.Events[0].Seq != 1 {
		t.Fatalf("history before 2: %+v, want request 1", p)
	}
}

func TestLocalHourFindsRequestsOutsideTheRing(t *testing.T) {
	zone := time.FixedZone("UTC+05:30", 5*3600+30*60)
	midnight := time.Date(2026, 11, 16, 0, 0, 0, 0, zone)
	dir := t.TempDir()
	seedDayFiles(t, dir, []Event{{Timestamp: midnight.Add(-time.Minute)}, {Timestamp: midnight}})
	s := openTransferStore(t, dir, nil)
	f := Filter{WeekHour: &WeekHour{Weekday: time.Monday, Hour: 0, Zone: zone}}
	if p := s.EventsBefore(f, 0, 10); len(p.Events) != 1 || p.Events[0].Seq != 2 {
		t.Errorf("history %+v, want request 2", p)
	}
}

func TestTraceFindsLateDeviceTurnsAfterRestart(t *testing.T) {
	const id = "20261225004607-4feb0e71520395da"
	now := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	opts := Options{Dir: t.TempDir()}
	open := func() *Store {
		s, err := openStore(opts, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	for i, ago := range []time.Duration{time.Hour, 48 * time.Hour, 72 * time.Hour, 96 * time.Hour, 120 * time.Hour} {
		s.Add(Event{Timestamp: now.Add(-ago), ID: id, Device: "laptop", Model: fmt.Sprint(i)})
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	var got []string
	var before uint64
	for range 6 {
		page := s.EventsBefore(Filter{Trace: id}, before, 1)
		if len(page.Events) != 1 {
			t.Fatalf("page before %d: %+v", before, page)
		}
		got = append(got, page.Events[0].Model)
		if !page.More {
			break
		}
		before = page.Next
	}
	if fmt.Sprint(got) != "[4 3 2 1 0]" {
		t.Errorf("turns %v, want all five by sequence, newest first", got)
	}
}
