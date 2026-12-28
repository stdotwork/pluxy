package usage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestSummaryRespectsPartialHoursOnClosedDays(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	appendEvents(t, filepath.Join(dir, day.Format(dayLayout)+daySuffix),
		Event{Seq: 1, Timestamp: day.Add(5 * time.Minute), Model: "m"},
		Event{Seq: 2, Timestamp: day.Add(45 * time.Minute), Model: "m"})
	s, err := openStore(Options{Dir: dir}, func() time.Time { return day.AddDate(0, 0, 4) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := Filter{Since: day.Add(30 * time.Minute)}
	p := s.EventsBefore(f, 0, 10)
	got := s.Summarize(f, time.Hour, 0)
	if len(p.Events) != 1 || p.Events[0].Seq != 2 || got.Requests != 1 {
		t.Fatalf("since 00:30, summary counts %d, list shows %d, want only the 00:45 request", got.Requests, len(p.Events))
	}
}

func TestClosedEdgesShareRecordsAcrossFiltersAndOffsets(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC)
	now := day.AddDate(0, 0, 5)
	var seq uint64
	for d := range 3 {
		start := day.AddDate(0, 0, d)
		for _, minute := range []int{45, 14, 15, 15, 44, 75} {
			seq++
			appendEvents(t, filepath.Join(dir, start.Format(dayLayout)+daySuffix),
				Event{Seq: seq, Timestamp: start.Add(time.Duration(minute) * time.Minute), Model: "m", Provider: "p",
					Account: "a", KeyID: "k", Device: "d", DeviceName: "desk", Failed: minute == 15,
					Tokens: Tokens{Total: i64(int64(minute))}, CostUSD: f64(0.25), TTFTMS: i64(10)})
		}
	}
	open := func() *Store {
		t.Helper()
		s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	all := Filter{Since: day, Until: day.AddDate(0, 0, 2).Add(2 * time.Hour)}
	if got := s.Summarize(all, time.Hour, 0); got.Requests != 18 {
		t.Fatalf("all: %d", got.Requests)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	var reads []string
	s.onReadRaw = func(day string) { reads = append(reads, day) }
	if got := s.Summarize(all, time.Hour, 0); got.Requests != 18 || len(reads) != 0 {
		t.Fatalf("aligned read after restart: %d requests, files %v", got.Requests, reads)
	}
	zone := time.FixedZone("Nepal", 345*60)
	start := day.Add(15 * time.Minute).In(zone)
	end := day.AddDate(0, 0, 2).Add(45 * time.Minute).In(time.FixedZone("quarter", 315*60))
	f := Filter{Since: start, Until: end}
	detail := Detail{Split: ByModel, Flows: true, Clock: true, Zone: zone}
	got := s.SummarizeDetail(f, 24*time.Hour, 0, detail)
	if got.Requests != 15 || got.Failure != 6 || got.CostUSD != 3.75 || got.AverageTTFTMS != 10 || got.Tokens.Total != 490 {
		t.Fatalf("both boundaries and the day between: %+v", got.Totals)
	}
	if len(got.Series) != 3 || got.Series[0].Requests != 10 || got.Series[1].Requests != 5 || got.Series[2].Requests != 0 {
		t.Fatalf("days grouped by the start of each UTC hour: %v", got.Series)
	}
	if len(got.Flows) != 1 || got.Flows[0].Requests != 15 || len(got.Split) != 1 ||
		!slices.Equal(got.Split[0].Series, got.Series[:2]) || got.ClockBasis != ClockBasis {
		t.Fatalf("flows %v, split %v, series %v, clock basis %q", got.Flows, got.Split, got.Series, got.ClockBasis)
	}
	var clockRequests int64
	for _, cell := range got.Clock {
		cellFilter := f
		cellFilter.WeekHour = &WeekHour{Weekday: time.Weekday(cell.Weekday), Hour: cell.Hour, Zone: zone, UTCHourStart: true}
		if p := s.EventsBefore(cellFilter, 0, 30); int64(len(p.Events)) != cell.Requests {
			t.Fatalf("clock cell %+v opened %d requests", cell, len(p.Events))
		}
		clockRequests += cell.Requests
	}
	if clockRequests != 15 {
		t.Fatalf("clock total %d", clockRequests)
	}
	yes := true
	f.Model, f.Provider, f.Account, f.Device, f.KeyID, f.Failed = "m", "p", "a", "desk", "k", &yes
	if got := s.Summarize(f, time.Hour, 0); got.Requests != 6 || got.Tokens.Total != 90 {
		t.Fatalf("filter: %+v", got.Totals)
	}
	f.Since = start.Add(time.Nanosecond)
	f.Until = day.AddDate(0, 0, 2).Add(15 * time.Minute)
	if got := s.Summarize(f, time.Hour, 0); got.Requests != 2 || got.Tokens.Total != 30 {
		t.Fatalf("shifted: %+v", got.Totals)
	}
	slices.Sort(reads)
	if !slices.Equal(reads, []string{"2026-12-20", "2026-12-22"}) {
		t.Fatalf("raw reads %v, want the two edges once each", reads)
	}
	if got := s.Summarize(all, time.Hour, 0); got.Requests != 18 || len(reads) != 2 {
		t.Fatalf("full summaries after partial reads: %d requests, files %v", got.Requests, reads)
	}
}

func TestClosedBoundaryAfterLateRecordsAndPruning(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 20, 0, 30, 0, 0, time.UTC)
	now := at.AddDate(0, 0, 5)
	path := filepath.Join(dir, at.Format(dayLayout)+daySuffix)
	appendEvents(t, path, Event{Seq: 1, Timestamp: at.Add(-time.Minute), Model: "m"}, Event{Seq: 2, Timestamp: at, Model: "m"})
	s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := Filter{Since: at, Until: at.Add(time.Minute)}
	reads := 0
	s.onReadRaw = func(string) { reads++ }
	check := func(want int64) {
		t.Helper()
		if got := s.Summarize(f, time.Hour, 0); got.Requests != want {
			t.Fatalf("%d requests, want %d", got.Requests, want)
		}
	}
	check(1)
	check(1)
	if reads != 1 {
		t.Fatalf("both edges in one hour: %d raw reads, want one", reads)
	}
	s.Add(Event{Timestamp: at.Add(time.Second), Model: "late"})
	s.Flush()
	check(2)
	if res, err := s.Import([]Event{{Timestamp: at.Add(2 * time.Second), Model: "import"}}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v: %v", res, err)
	}
	check(3)
	if p := s.EventsBefore(f, 0, 10); len(p.Events) != 2 {
		t.Fatalf("list shows %d requests including imports", len(p.Events))
	}
	s.keepDays.Store(1)
	s.prune()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("raw file after pruning: %v", err)
	}
	check(4)
}

func TestPartialHourDuringClosedDayAppend(t *testing.T) {
	for _, cached := range []bool{false, true} {
		dir := t.TempDir()
		day := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
		appendEvents(t, filepath.Join(dir, day.Format(dayLayout)+daySuffix),
			Event{Seq: 1, Timestamp: day.Add(5 * time.Minute), Model: "m"},
			Event{Seq: 2, Timestamp: day.Add(45 * time.Minute), Model: "m"})
		s, err := openStore(Options{Dir: dir}, func() time.Time { return day.AddDate(0, 0, 2) }, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if cached && s.Summarize(Filter{}, time.Hour, 0).Requests != 2 {
			t.Fatal("could not warm the hourly summary")
		}
		w := &dayWriter{dir: dir}
		defer w.close()
		reads := 0
		s.onReadRaw = func(day string) {
			reads++
			if reads == 1 {
				if err := w.append(day, []byte(`{"v":1,"seq":3,"timestamp":"2026-12-20T00:06:00Z","model":"m"}`+"\n")); err != nil {
					t.Error(err)
				}
			}
		}
		f := Filter{Since: day.Add(30 * time.Minute)}
		if got := s.Summarize(f, time.Hour, 0); got.Requests != 1 || reads != 1 {
			t.Errorf("cached %t: during append got %d requests in %d reads, want only 00:45 in one read", cached, got.Requests, reads)
		}
		if got := s.Summarize(Filter{}, time.Hour, 0); got.Requests != 3 {
			t.Errorf("cached %t: after append got %d requests, want 3", cached, got.Requests)
		}
	}
}

func TestPartialHourCrossesIntoToday(t *testing.T) {
	start := time.Date(2026, 12, 20, 23, 30, 0, 0, time.UTC)
	now := start.Add(3 * time.Hour)
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 1}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, delta := range []time.Duration{-time.Nanosecond, 0, time.Hour - time.Nanosecond, time.Hour} {
		s.Add(Event{Timestamp: start.Add(delta), Model: "m"})
	}
	s.Flush()
	for _, tc := range []struct {
		from, to time.Duration
		want     int64
	}{
		{0, time.Hour, 2}, {0, 0, 0}, {time.Minute, 0, 0}, {-time.Minute, time.Hour + time.Minute, 4},
	} {
		f := Filter{Since: start.Add(tc.from), Until: start.Add(tc.to)}
		got := s.Summarize(f, time.Hour, 0)
		page := s.EventsBefore(f, 0, 10)
		if got.Requests != tc.want || int64(len(page.Events)) != tc.want {
			t.Fatalf("%v to %v: summary %d, list %d, want %d", f.Since, f.Until, got.Requests, len(page.Events), tc.want)
		}
	}
}

func TestBusyClosedHourKeepsOnlyTheRequestedTotals(t *testing.T) {
	dir := t.TempDir()
	day := time.Date(2026, 12, 20, 7, 0, 0, 0, time.UTC)
	events := make([]Event, 5000)
	for i := range events {
		events[i] = Event{Seq: uint64(i + 1), Timestamp: day.Add(time.Duration(i%60) * time.Minute), Model: "m"}
	}
	appendEvents(t, filepath.Join(dir, day.Format(dayLayout)+daySuffix), events...)
	s, err := openStore(Options{Dir: dir}, func() time.Time { return day.AddDate(0, 0, 3) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	reads := 0
	s.onReadRaw = func(string) { reads++ }
	for _, tc := range []struct {
		from int
		want int64
	}{{30, 2490}, {15, 3740}} {
		before := reads
		for range 2 {
			got := s.Summarize(Filter{Since: day.Add(time.Duration(tc.from) * time.Minute)}, time.Hour, 0)
			if got.Requests != tc.want {
				t.Fatalf("from minute %d: got %d, want %d", tc.from, got.Requests, tc.want)
			}
		}
		if reads-before > 1 {
			t.Fatalf("read the raw day %d times for the same range", reads-before)
		}
	}
}

func TestTwoPartialHoursInOneClosedDay(t *testing.T) {
	start := time.Date(2026, 12, 20, 10, 15, 0, 0, time.UTC)
	until := start.Add(150 * time.Minute)
	dir := t.TempDir()
	for i, at := range []time.Time{start.Add(-time.Nanosecond), start, start.Add(time.Hour), until.Add(-time.Nanosecond), until} {
		appendEvents(t, filepath.Join(dir, start.Format(dayLayout)+daySuffix), Event{Seq: uint64(i + 1), Timestamp: at.In(time.FixedZone("local", -3*3600-1800)), Tokens: Tokens{Total: i64(int64(1 << i))}})
	}
	s, err := openStore(Options{Dir: dir}, func() time.Time { return start.AddDate(0, 0, 3) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, tc := range []struct {
		since, until time.Time
		tokens       int64
	}{
		{start, until, 14}, {time.Time{}, until, 15}, {start, time.Time{}, 30},
		{until.Add(-time.Nanosecond), until, 8}, {until, until, 0}, {until, start, 0},
	} {
		if got := s.Summarize(Filter{Since: tc.since, Until: tc.until}, time.Hour, 0); got.Tokens.Total != tc.tokens {
			t.Fatalf("from %s to %s got %d tokens, want %d", tc.since, tc.until, got.Tokens.Total, tc.tokens)
		}
	}
}
