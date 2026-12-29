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

func TestCalendarDatesAcrossClockChanges(t *testing.T) {
	for _, tc := range []struct {
		zone, midnight          string
		hoursBefore, hoursAfter time.Duration
	}{
		{"UTC", "2026-10-03T00:00:00Z", 24 * time.Hour, 24 * time.Hour},
		{"Asia/Kolkata", "2026-10-03T18:30:00Z", 24 * time.Hour, 24 * time.Hour},
		{"Asia/Kathmandu", "2026-10-03T18:15:00Z", 24 * time.Hour, 24 * time.Hour},
		{"Australia/Adelaide", "2026-10-03T14:30:00Z", 24 * time.Hour, 23 * time.Hour},
		{"Australia/Lord_Howe", "2026-04-05T13:30:00Z", 24*time.Hour + 30*time.Minute, 24 * time.Hour},
		{"America/St_Johns", "2026-11-01T02:30:00Z", 24 * time.Hour, 25 * time.Hour},
		{"America/Santiago", "2026-09-06T04:00:00Z", 24 * time.Hour, 23 * time.Hour},
	} {
		t.Run(tc.zone, func(t *testing.T) {
			zone, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			cut, err := time.Parse(time.RFC3339, tc.midnight)
			if err != nil {
				t.Fatal(err)
			}
			f := Filter{Since: cut.Add(-tc.hoursBefore), Until: cut.Add(tc.hoursAfter)}
			dir := t.TempDir()
			for i, at := range []time.Time{f.Since.Add(-time.Nanosecond), f.Since, cut.Add(-time.Nanosecond), cut, cut.Add(15 * time.Minute), f.Until.Add(-time.Nanosecond), f.Until} {
				appendEvents(t, filepath.Join(dir, at.Format(dayLayout)+daySuffix), Event{
					Seq: uint64(i + 1), Timestamp: at, Model: "m", KeyID: "k", Failed: i == 3, Tokens: Tokens{Total: i64(1 << i)}, CostUSD: f64(0.25),
				})
			}
			s, err := openStore(Options{Dir: dir}, func() time.Time { return cut.AddDate(0, 0, 4) }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			d := Detail{Zone: zone, Calendar: true, Clock: true, Flows: true, Split: ByModel}
			got := s.SummarizeDetail(f, 24*time.Hour, 0, d)
			want := []Bucket{{Start: f.Since, Requests: 2, Tokens: 6, CostUSD: 0.5}, {Start: cut, Requests: 3, Failure: 1, Tokens: 56, CostUSD: 0.75}}
			if got.DayBasis != "local" || got.Requests != 5 || got.Tokens.Total != 62 || got.Failure != 1 || !slices.Equal(got.Series, want) ||
				len(got.Split) != 1 || !slices.Equal(got.Split[0].Series, want) || len(got.Flows) != 1 || got.Flows[0].Requests != 5 {
				t.Fatalf("got %q %v and split %v, want %v", got.DayBasis, got.Series, got.Split, want)
			}
			d.Calendar = false
			if legacy := s.SummarizeDetail(f, 24*time.Hour, 0, d); got.ClockBasis != ClockBasis || !slices.Equal(got.Clock, legacy.Clock) {
				t.Fatalf("clock %v, legacy %v", got.Clock, legacy.Clock)
			}
		})
	}
}

func TestCalendarReusesOnlyUnchangedHours(t *testing.T) {
	dir := t.TempDir()
	zone, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 1, 0, 0, 0, 0, zone).UTC()
	now := first.AddDate(0, 0, 12)
	for i := range 8 {
		at := first.AddDate(0, 0, i)
		if i == 3 {
			at = at.Add(-time.Hour)
		}
		appendEvents(t, filepath.Join(dir, at.Format(dayLayout)+daySuffix),
			Event{Seq: uint64(i*2 + 1), Timestamp: at.Add(-time.Minute), Model: "m"},
			Event{Seq: uint64(i*2 + 2), Timestamp: at.Add(time.Minute), Model: "m"})
	}
	s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := s.Summarize(Filter{}, time.Hour, 0); got.Requests != 16 {
		t.Fatal(got.Requests)
	}
	reads := 0
	s.onReadRaw = func(string) { reads++ }
	d := Detail{Zone: zone, Calendar: true, Split: ByModel}
	f := Filter{Since: first, Until: first.AddDate(0, 0, 7)}
	check := func(basis string, want []int64, wantReads int) {
		t.Helper()
		got := s.SummarizeDetail(f, 24*time.Hour, 0, d)
		var sum int64
		var perDay []int64
		for _, day := range got.Series {
			perDay = append(perDay, day.Requests)
			sum += day.Requests
		}
		if got.DayBasis != basis || sum != got.Requests || !slices.Equal(perDay, want) || reads != wantReads {
			t.Fatalf("basis %q, counts %v, total %d, reads %d, want %q, %v, %d reads", got.DayBasis, perDay, got.Requests, reads, basis, want, wantReads)
		}
	}
	check("local", []int64{2, 2, 3, 1, 2, 2, 2}, 7)
	f.Model = "m"
	check("local", []int64{2, 2, 3, 1, 2, 2, 2}, 7)
	midnight := first.AddDate(0, 0, 2)
	s.Add(Event{Timestamp: midnight, Model: "m", Device: "d", DeviceName: "desk"})
	s.Flush()
	check("local", []int64{2, 2, 4, 1, 2, 2, 2}, 8)
	if res, err := s.Import([]Event{{Timestamp: midnight.Add(time.Second), Model: "m", Device: "d", DeviceName: "laptop"}}); err != nil || res.Imported != 1 {
		t.Fatalf("import %+v: %v", res, err)
	}
	check("local", []int64{2, 2, 5, 1, 2, 2, 2}, 9)
	check("local", []int64{2, 2, 5, 1, 2, 2, 2}, 9)
	device := Filter{Since: f.Since, Until: f.Until, Device: "d",
		WeekHour: &WeekHour{Weekday: time.Wednesday, Hour: 23, Zone: zone, UTCHourStart: true}}
	checkDevice := func(basis string, day int) {
		t.Helper()
		got := s.SummarizeDetail(device, 24*time.Hour, 0, Detail{Zone: zone, Calendar: true, Split: ByDevice, Clock: true})
		if got.DayBasis != basis || got.Requests != 2 || len(got.Series) != 7 || got.Series[day].Requests != 2 ||
			len(got.Split) != 1 || got.Split[0].Name != "d" || got.Split[0].Label != "laptop" ||
			!slices.Equal(got.Split[0].Series, got.Series[day:day+1]) ||
			!slices.Equal(got.Clock, []ClockHour{{Weekday: 3, Hour: 23, Requests: 2}}) {
			t.Fatalf("device usage: %s, %v, %v, %v", got.DayBasis, got.Series, got.Split, got.Clock)
		}
		chart := s.SummarizeDetail(device, 24*time.Hour, 0, Detail{Zone: zone, Calendar: true, OmitGroups: true})
		if chart.DayBasis != basis || !slices.Equal(chart.Series, got.Series) || chart.Totals != got.Totals ||
			len(chart.Devices) != 0 || len(chart.Models) != 0 {
			t.Fatalf("device chart: %s, %v, %v, %v", chart.DayBasis, chart.Series, chart.Devices, chart.Models)
		}
	}
	checkDevice("local", 2)
	s.keepDays.Store(1)
	s.prune()
	check("approximate", []int64{4, 4, 2, 2, 2, 2, 2}, 9)
	checkDevice("approximate", 1)
	f.Model = "absent"
	check("local", []int64{0, 0, 0, 0, 0, 0, 0}, 9)
}

func TestCalendarSplitsTodayAndPartialDates(t *testing.T) {
	cut := time.Date(2026, 12, 20, 18, 30, 0, 0, time.UTC)
	for _, maxEvents := range []int{1, 100} {
		now := cut.Add(time.Hour)
		s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: maxEvents}, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		for _, minute := range []int{-20, -1, 0, 15, 25} {
			s.Add(Event{Timestamp: cut.Add(time.Duration(minute) * time.Minute), Model: "m"})
		}
		s.Flush()
		f := Filter{Since: cut.AddDate(0, 0, -1)}
		zone, err := time.LoadLocation("Asia/Kolkata")
		if err != nil {
			t.Fatal(err)
		}
		check := func(local bool, first, second int64) {
			t.Helper()
			got := s.SummarizeDetail(f, 24*time.Hour, 0, Detail{Calendar: local, Zone: zone})
			if got.Requests != first+second || len(got.Series) != 2 || got.Series[0].Requests != first || got.Series[1].Requests != second {
				t.Fatalf("calendar %t: got %v, want %d and %d", local, got.Series, first, second)
			}
		}
		check(false, 5, 0)
		check(true, 2, 3)
		check(false, 5, 0)
		s.Add(Event{Timestamp: cut.Add(time.Second), Model: "m"})
		s.Flush()
		check(true, 2, 4)
		f.Since, f.Until = cut.Add(-15*time.Minute), cut.Add(20*time.Minute)
		check(true, 1, 3)
		now = now.AddDate(0, 0, 3)
		check(true, 1, 3)
	}
}

func TestCalendarDoesNotCountTomorrowOnToday(t *testing.T) {
	zone, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	midnight := time.Date(2026, 12, 21, 0, 0, 0, 0, zone)
	now := midnight.Add(-time.Minute)
	s, err := openStore(Options{Dir: t.TempDir()}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	events := []Event{{Timestamp: now, Model: "m"}, {Timestamp: midnight.Add(time.Minute), Model: "m"}}
	if result, err := s.Import(events); err != nil || result.Imported != 2 {
		t.Fatalf("imported %+v, %v", result, err)
	}
	for _, tc := range []struct {
		until time.Time
		count int64
	}{
		{time.Time{}, 1}, {midnight.Add(2 * time.Minute), 2},
	} {
		f := Filter{Since: midnight.AddDate(0, 0, -2), Until: tc.until}
		got := s.SummarizeDetail(f, 24*time.Hour, 0, Detail{Calendar: true, Zone: zone, Split: ByModel})
		if got.Requests != tc.count || got.Series[1].Requests != 1 || len(got.Split) != 1 || int64(len(got.Split[0].Series)) != tc.count {
			t.Fatalf("at %s until %v got %v and split %v", now, tc.until, got.Series, got.Split)
		}
	}
}
