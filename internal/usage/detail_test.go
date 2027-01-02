package usage

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

func TestSplitAndFlowsAddUpToTheTotals(t *testing.T) {
	now := time.Date(2026, 12, 25, 15, 20, 0, 0, time.UTC)
	total := int64(10)
	events := []Event{}
	for i, at := range []time.Duration{0, -30 * time.Minute, -25 * time.Hour, -49 * time.Hour, -49 * time.Hour} {
		events = append(events, Event{
			Timestamp: now.Add(at),
			Model:     "m",
			Provider:  []string{"p/a", "p/b"}[i%2],
			KeyID:     []string{"k1", "", "k2"}[i%3],
			Device:    []string{"", "laptop"}[i%2],
			Failed:    i == 1,
			Tokens:    Tokens{Total: &total},
		})
	}
	for name, dir := range map[string]string{"in memory": "", "on disk": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.SetLimits(100, 100*time.Hour)
			for _, e := range events {
				s.Add(e)
			}
			s.Flush()
			f := Filter{Since: now.Add(-72 * time.Hour)}
			sum := s.SummarizeDetail(f, time.Hour, 0, Detail{Split: ByKey, Flows: true})
			if sum.Requests != 5 {
				t.Fatalf("requests = %d, want 5", sum.Requests)
			}
			for i, split := range sum.Split {
				var requests, tokens int64
				for _, b := range split.Series {
					if b.Start.IsZero() || b.Requests == 0 {
						t.Fatalf("%s has an empty bucket: %+v", split.Name, b)
					}
					requests, tokens = requests+b.Requests, tokens+b.Tokens
				}
				if g := sum.Keys[i]; g.Name != split.Name || g.Requests != requests || g.Tokens.Total != tokens {
					t.Fatalf("split %+v does not add up to %+v", split, g)
				}
			}
			var requests, failed int64
			for _, f := range sum.Flows {
				requests, failed = requests+f.Requests, failed+f.Failure
			}
			if requests != sum.Requests || failed != sum.Failure || failed != 1 {
				t.Fatalf("flows add up to %d requests, %d failed; want %d and %d", requests, failed, sum.Requests, sum.Failure)
			}
			if len(sum.Split) != 2 || len(sum.Flows) != 5 {
				t.Fatalf("got %d series and %d flows, want 2 and 5: %+v", len(sum.Split), len(sum.Flows), sum.Flows)
			}
			if plain := s.Summarize(f, time.Hour, 0); plain.Split != nil || plain.Flows != nil {
				t.Fatal("a plain summary carries details nobody asked for")
			}

			retry := events[0]
			retry.Failed = true
			retry.Tokens.Total = i64(3)
			s.Add(retry)
			updated := s.SummarizeDetail(f, time.Hour, 0, Detail{Split: ByKey, Flows: true})
			wantFlow := Flow{Key: "k1", Provider: "p/a", Requests: 2, Failure: 1, Tokens: 13}
			if len(updated.Flows) != 5 || updated.Flows[0] != wantFlow {
				t.Fatalf("flows after another request: %+v, want %v first", updated.Flows, wantFlow)
			}
			wantSeries := []Bucket{
				{Start: now.Truncate(time.Hour).Add(-49 * time.Hour), Requests: 1, Tokens: 10},
				{Start: now.Truncate(time.Hour), Requests: 2, Failure: 1, Tokens: 13},
			}
			if len(updated.Split) != 2 || updated.Split[0].Name != "k1" || !slices.Equal(updated.Split[0].Series, wantSeries) {
				t.Fatalf("split after another request: %+v, want k1 with %v first", updated.Split, wantSeries)
			}
		})
	}
}

func TestLocalDaysAndHoursFollowTheAskedZone(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 26, 11, 30, 0, 0, time.UTC)
	dir := t.TempDir()
	s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	total := int64(7)
	for _, at := range []time.Time{
		time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC),
		time.Date(2026, 10, 25, 22, 30, 0, 0, time.UTC),
		time.Date(2026, 10, 25, 23, 30, 0, 0, time.UTC),
		time.Date(2026, 10, 26, 11, 0, 0, 0, time.UTC),
	} {
		s.Add(Event{Timestamp: at, Model: "m", KeyID: "k", Tokens: Tokens{Total: &total}})
	}
	s.Flush()
	since := time.Date(2026, 10, 24, 0, 0, 0, 0, zone)
	sum := s.SummarizeDetail(Filter{Since: since}, 24*time.Hour, 0, Detail{Split: ByKey, Clock: true, Zone: zone})
	if len(sum.Series) != 3 {
		t.Fatalf("%d days, want 3: %+v", len(sum.Series), sum.Series)
	}
	for i, want := range []int64{0, 2, 2} {
		start := time.Date(2026, 10, 24+i, 0, 0, 0, 0, zone)
		if b := sum.Series[i]; b.Requests != want || !b.Start.Equal(start) {
			t.Errorf("day %d is %+v, want %d requests from %s", i, b, want, start)
		}
	}
	want := []ClockHour{
		{Weekday: 0, Hour: 0, Requests: 1, Tokens: 7}, {Weekday: 0, Hour: 23, Requests: 1, Tokens: 7},
		{Weekday: 1, Hour: 0, Requests: 1, Tokens: 7}, {Weekday: 1, Hour: 12, Requests: 1, Tokens: 7},
	}
	if !slices.Equal(sum.Clock, want) {
		t.Errorf("hours of the week %+v, want %+v", sum.Clock, want)
	}
	lateSunday := Filter{Since: since, WeekHour: &WeekHour{Weekday: time.Sunday, Hour: 23, Zone: zone}}
	if p := s.EventsBefore(lateSunday, 0, 10); len(p.Events) != 1 || p.Events[0].Seq != 2 {
		t.Errorf("requests of Sundays from 23:00: %+v, want only the second", p.Events)
	}
	if sum := s.Summarize(lateSunday, 24*time.Hour, 0); sum.Requests != 1 {
		t.Errorf("%d requests on Sundays from 23:00, want 1", sum.Requests)
	}
}

func TestClockCountsTheSameHourInMemoryAndOnDiskWhenClocksJump(t *testing.T) {
	zone, err := time.LoadLocation("Australia/Lord_Howe")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 3, 15, 0, 0, 0, time.UTC)
	now := start.Add(2 * time.Hour)
	for name, dir := range map[string]string{"memory": "", "disk": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			for _, delta := range []time.Duration{-time.Minute, 0, 30 * time.Minute, time.Hour} {
				s.Add(Event{Timestamp: start.Add(delta)})
			}
			s.Flush()
			sum := s.SummarizeDetail(Filter{}, 24*time.Hour, 0, Detail{Clock: true, Zone: zone})
			want := []ClockHour{{Weekday: 0, Hour: 0, Requests: 1}, {Weekday: 0, Hour: 1, Requests: 2}, {Weekday: 0, Hour: 3, Requests: 1}}
			if !slices.Equal(sum.Clock, want) {
				t.Errorf("clock = %v, want %v", sum.Clock, want)
			}
			f := Filter{WeekHour: &WeekHour{Weekday: time.Sunday, Hour: 1, Zone: zone, UTCHourStart: true}}
			p := s.EventsBefore(f, 0, 10)
			if len(p.Events) != 2 || p.Events[0].Seq != 3 || p.Events[1].Seq != 2 {
				t.Errorf("hour starting at 01:30: %+v, want requests 3 and 2", p.Events)
			}
		})
	}
}

func TestMissingPricesByBucketSplitAndLocalHour(t *testing.T) {
	start := time.Date(2026, 10, 24, 22, 0, 0, 0, time.UTC)
	now := start.Add(3 * time.Hour)
	zone := time.FixedZone("UTC+2", 2*60*60)
	for name, dir := range map[string]string{"live": "", "closed day": t.TempDir()} {
		t.Run(name, func(t *testing.T) {
			s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
			if err != nil {
				t.Fatal(err)
			}
			s.SetLimits(100, 24*time.Hour)
			for range 2 {
				s.Add(Event{Timestamp: start, Model: "plan", Account: "a", AccountKind: KindSubscription, CostMissing: MissingPrice})
			}
			s.Add(Event{Timestamp: start, Model: "extra", Account: "a", AccountKind: KindSubscription, PaidExtra: true, CostMissing: MissingPrice})
			s.Add(Event{Timestamp: start.Add(time.Hour), Model: "plan", Account: "a", AccountKind: KindSubscription, CostUSD: f64(0)})
			s.Add(Event{Timestamp: start.Add(time.Hour), Model: "plan", Account: "a", AccountKind: KindSubscription, CostMissing: MissingTokens})
			s.Flush()
			f := Filter{Since: start, Until: start.Add(2 * time.Hour)}
			if dir != "" {
				s.Summarize(f, time.Hour, 0)
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				s, err = openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
				if err != nil {
					t.Fatal(err)
				}
				s.onReadRaw = func(day string) { t.Errorf("read raw events instead of the saved summary for %s", day) }
			}
			defer s.Close()
			sum := s.SummarizeDetail(f, time.Hour, 0, Detail{Split: ByModel, Clock: true, Zone: zone})
			if len(sum.Series) != 2 || len(sum.Clock) != 2 || len(sum.Split) != 2 ||
				sum.Clock[0].Weekday != int(time.Sunday) || sum.Clock[0].Hour != 0 || sum.Clock[1].Hour != 1 ||
				sum.Split[0].Name != "plan" || len(sum.Split[0].Series) != 2 || len(sum.Split[1].Series) != 1 {
				t.Fatalf("unexpected breakdown: %+v", sum)
			}
			check := func(v any, all, subscription string) {
				t.Helper()
				data, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				if string(fields["unpriced_requests"]) != all || string(fields["unpriced_subscription_requests"]) != subscription {
					t.Errorf("%s: want missing price counts %q and %q (empty means omitted)", data, all, subscription)
				}
			}
			check(sum.Series[0], "3", "2")
			check(sum.Series[1], "", "")
			check(sum.Split[0].Series[0], "2", "2")
			check(sum.Split[0].Series[1], "", "")
			check(sum.Split[1].Series[0], "1", "")
			check(sum.Clock[0], "3", "2")
			check(sum.Clock[1], "", "")
		})
	}
}
