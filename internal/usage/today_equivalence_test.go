package usage

import (
	"cmp"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"
)

func replaySummary(s *Store, f Filter, bucket time.Duration, buckets int) Summary {
	s.mu.Lock()
	s.expire()
	nowUTC := s.now().UTC()
	start := nowUTC.Truncate(24 * time.Hour)
	day := start.Format(dayLayout)
	evicted, openSeq, incomplete := s.evicted, s.openSeq, s.incompleteToday(day)
	var ring []Event
	for _, e := range s.events() {
		if !e.Timestamp.Before(start) {
			ring = append(ring, e)
		}
	}
	s.mu.Unlock()

	var oldest *time.Time
	seen := func(at time.Time) {
		if !at.IsZero() && (oldest == nil || at.Before(*oldest)) {
			oldest = &at
		}
	}
	closed := s.summaryDays(f, day, incomplete)
	for _, ds := range closed {
		if ds.Oldest != nil {
			seen(*ds.Oldest)
		}
	}
	var events []Event
	if f.Until.IsZero() || f.Until.After(start) {
		events = ring
		if incomplete {
			var fromFile []Event
			if last, ok := s.readToday(day, start, func(e Event) { fromFile = append(fromFile, e) }); ok {
				for _, e := range ring {
					if e.Seq > openSeq && e.Seq > last {
						fromFile = append(fromFile, e)
					}
				}
				events = fromFile
			}
		}
	}
	for _, e := range events {
		seen(e.Timestamp)
	}

	window := resolveWindow(f, nowUTC, oldest, bucket, buckets, nil)
	first := window.starts[0]
	bucket, buckets = window.bucket, len(window.starts)
	state := summaryState{Series: make([]Bucket, buckets), window: window, groups: [5]map[string]*Group{{}, {}, {}, {}, {}}}
	for i := range state.Series {
		state.Series[i].Start = first.Add(time.Duration(i) * bucket).UTC()
	}
	for _, ds := range closed {
		date, _ := time.Parse(dayLayout, ds.Day)
		for i := range ds.Rows {
			r := &ds.Rows[i]
			from := date.Add(time.Duration(r.Hour) * time.Hour)
			to := from.Add(time.Hour)
			if !f.matchSummaryRow(r, from, to) {
				continue
			}
			state.Totals.addRow(r)
			for g, name := range [5]string{r.Model, r.Provider, r.Account, r.KeyID, r.Device} {
				if name != "" {
					state.groupFor(g, name, r.Provider, r.DeviceName).addRow(r)
				}
			}
			b := -1
			if !from.Before(first) {
				b = int(from.Sub(first) / bucket)
			} else if to.After(first) {
				b = 0
			}
			if b >= 0 && b < buckets {
				state.Series[b].Requests += r.Requests
				if r.Failed {
					state.Series[b].Failure += r.Requests
				}
				state.Series[b].Tokens += r.Total
				state.Series[b].CostUSD += r.CostUSD
				state.Series[b].SubscriptionCostUSD += r.SubscriptionCostUSD
				state.Series[b].Unpriced += r.Unpriced
				state.Series[b].UnpricedSubscription += r.UnpricedSubscription
			}
		}
	}
	for i := range events {
		if f.match(&events[i]) {
			state.addEvent(&events[i])
		}
	}

	sum := Summary{Totals: state.Totals, BucketSeconds: int64(bucket / time.Second), Series: state.Series, Oldest: oldest,
		Evicted: evicted, Dropped: s.dropped.Load(), WriteErrors: s.writeErrs.Load() + s.unwritten.Load()}
	sum.Totals.finish()
	for i := range sum.Series {
		sum.Series[i].CostUSD = roundUSD(sum.Series[i].CostUSD)
		sum.Series[i].SubscriptionCostUSD = roundUSD(sum.Series[i].SubscriptionCostUSD)
	}
	for g, out := range [5]*[]Group{&sum.Models, &sum.Providers, &sum.Accounts, &sum.Keys, &sum.Devices} {
		*out = []Group{}
		for _, group := range state.groups[g] {
			group.finish()
			*out = append(*out, *group)
		}
		slices.SortFunc(*out, func(a, b Group) int {
			return cmp.Or(cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Name, b.Name))
		})
	}
	return sum
}

type usageQuery struct {
	f       Filter
	bucket  time.Duration
	buckets int
}

func usageQueries(now time.Time) []usageQuery {
	yes, no := true, false
	today := now.UTC().Truncate(24 * time.Hour)
	week := now.Add(-7 * 24 * time.Hour)
	filters := []Filter{
		{}, {Since: week}, {Since: now.Add(-30 * 24 * time.Hour)}, {Since: now.Add(-24 * time.Hour)},
		{Since: now.Add(-90 * time.Minute)}, {Since: today}, {Since: today.Add(3 * time.Hour)},
		{Since: now.Add(time.Hour)}, {Until: now}, {Until: today}, {Until: today.Add(2 * time.Hour)},
		{Since: week, Until: today.Add(24 * time.Hour)}, {Since: today.Add(time.Hour), Until: now.Add(time.Hour)},
		{Since: week, Model: "m1"}, {Since: week, Provider: "p1"}, {Since: week, Account: "a1"}, {Account: "a2"},
		{Since: week, KeyID: "k1"}, {Since: week, Device: "d1"}, {Since: week, Device: "laptop"},
		{Since: week, ThisPluxy: true}, {Since: week, Failed: &yes}, {Since: week, Failed: &no},
		{Since: week, Model: "none"}, {Since: week, ErrorCodes: []string{"rate_limited"}},
		{Since: today, Until: today.Add(6 * time.Hour), Model: "m0", Account: "a0", Failed: &no, ThisPluxy: true},
	}
	var out []usageQuery
	for _, f := range filters {
		for _, bucket := range []time.Duration{0, time.Minute, 7 * time.Minute, time.Hour, 90 * time.Minute, 5 * time.Hour, 24 * time.Hour} {
			for _, buckets := range []int{0, 9} {
				out = append(out, usageQuery{f, bucket, buckets})
			}
		}
	}
	return out
}

func randomEvent(r *rand.Rand, now time.Time) Event {
	pick := func(prefix string, n int) string {
		if i := r.IntN(n + 1); i < n {
			return fmt.Sprint(prefix, i)
		}
		return ""
	}
	e := Event{
		Timestamp: now, Model: pick("m", 3), Provider: pick("p", 2), Account: pick("a", 3), KeyID: pick("k", 2),
		Failed: r.IntN(4) == 0, LatencyMS: r.Int64N(5000),
	}
	switch r.IntN(6) {
	case 0:
		e.Timestamp = now.Add(-time.Duration(r.Int64N(int64(30 * time.Hour))))
	case 1:
		e.Timestamp = now.Add(time.Duration(r.Int64N(int64(5 * time.Minute))))
	case 2:
		e.Timestamp = now.UTC().Truncate(time.Hour)
	}
	if r.IntN(3) == 0 {
		e.Device, e.DeviceName = fmt.Sprint("d", r.IntN(2)), [...]string{"laptop", "desk", ""}[r.IntN(3)]
	}
	if e.Failed {
		e.ErrorCode = "rate_limited"
	}
	if r.IntN(2) == 0 {
		e.AccountKind = KindSubscription
	}
	if r.IntN(3) != 0 {
		e.TTFTMS = i64(r.Int64N(900))
		e.Tokens = Tokens{Input: i64(r.Int64N(1000)), Output: i64(r.Int64N(1000)), Reasoning: i64(1), Cached: i64(2), CacheWrite: i64(3), Total: i64(r.Int64N(2000))}
	}
	switch r.IntN(4) {
	case 0:
		e.CostMissing = MissingPrice
	case 1:
		e.CostUSD = f64(0.0000000004)
	case 2:
		e.CostUSD = f64(roundUSD(r.Float64()))
	}
	return e
}

func TestTodayRowsMatchReplayOfRandomEvents(t *testing.T) {
	for seed := range uint64(12) {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 1))
			c := &clock{t: time.Date(2026, 11, 18, 20, 0, 0, 0, time.UTC).Add(time.Duration(r.IntN(300)) * time.Minute)}
			opts := Options{Dir: t.TempDir(), MaxEvents: []int{3, 40, 100000}[seed%3], KeepDays: intPtr(2)}
			var s *Store
			var w *dayWriter
			failWrites := false
			open := func() {
				w = &dayWriter{dir: opts.Dir}
				var err error
				s, err = openStore(opts, c.now, func(day string, line []byte) error {
					if failWrites {
						return errors.New("disk refused the line")
					}
					return w.append(day, line)
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			shut := func() {
				if err := s.Close(); err != nil {
					t.Error(err)
				}
				w.close()
			}
			open()
			defer func() { shut() }()
			for step := range 14 {
				c.add(time.Duration(r.IntN(100)) * time.Minute)
				s.Flush()
				failWrites = r.IntN(6) == 0
				for range r.IntN(30) {
					s.Add(randomEvent(r, c.now()))
				}
				s.Flush()
				failWrites = false
				switch r.IntN(7) {
				case 0:
					shut()
					open()
				case 1:
					e := randomEvent(r, c.now().Add(-time.Hour))
					e.Model = "imported"
					if _, err := s.Import([]Event{e}); err != nil {
						t.Fatal(err)
					}
				case 2:
					if opts.MaxEvents > 40 {
						s.SetLimits(20+r.IntN(200), 0)
					}
				}
				queries := usageQueries(c.now())
				r.Shuffle(len(queries), func(i, j int) { queries[i], queries[j] = queries[j], queries[i] })
				for _, q := range queries[:25] {
					got, want := s.Summarize(q.f, q.bucket, q.buckets), replaySummary(s, q.f, q.bucket, q.buckets)
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("step %d, %+v:\n got %+v\nwant %+v", step, q, got, want)
					}
				}
			}
		})
	}
}

func TestTodayFileIsReadOnceForEveryHourlyShape(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 20, 0, 0, time.UTC)
	today := now.Truncate(24 * time.Hour)
	dir := t.TempDir()
	r := rand.New(rand.NewPCG(1, 2))
	for range 2 {
		s, err := openStore(Options{Dir: dir, MaxEvents: 5}, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		reads := 0
		s.onReadRaw = func(day string) {
			if day == today.Format(dayLayout) {
				reads++
			}
		}
		for range 3 {
			for range 20 {
				s.Add(randomEvent(r, now))
			}
			for _, q := range usageQueries(now) {
				if q.f.wholeHours(today, q.bucket) {
					s.Summarize(q.f, q.bucket, q.buckets)
				}
			}
		}
		if reads != 1 {
			t.Errorf("today's file was read %d times, want once", reads)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTodayRowsFollowTheFile(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	path := filepath.Join(dir, "2026-11-19.jsonl")
	event := func(seq uint64, model string) Event { return Event{Seq: seq, Timestamp: now, Model: model} }
	appendEvents(t, path, event(1, "a"), event(2, "a"))
	s, err := openStore(Options{Dir: dir, MaxEvents: 1}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := Filter{Since: now.Add(-7 * 24 * time.Hour)}
	check := func(step string, want int64) {
		t.Helper()
		for range 2 {
			got := s.Summarize(f, 24*time.Hour, 0)
			if !reflect.DeepEqual(got, replaySummary(s, f, 24*time.Hour, 0)) || got.Requests != want {
				t.Fatalf("%s: got %d requests, want %d", step, got.Requests, want)
			}
		}
	}
	check("filled", 2)

	whole, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	unended := append(slices.Clone(whole), whole[:len(whole)/2-1]...)
	if err := os.WriteFile(path, unended, 0o600); err != nil {
		t.Fatal(err)
	}
	check("a record without its line end", 3)
	if err := os.WriteFile(path, append(unended, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	check("its line end written", 3)
	if err := os.WriteFile(path, append(unended[:len(unended)-20:len(unended)-20], "\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	check("a torn record", 2)

	var other []byte
	for range 9 {
		other = append(other, `{"v":1,"seq":1,"timestamp":"2026-11-19T01:00:00Z","model":"rewritten in place"}`+"\n"...)
	}
	if err := os.WriteFile(path, other, 0o600); err != nil {
		t.Fatal(err)
	}
	check("rewritten in place", 9)
}

func TestTodayRowsOverTheMemoryLimitAreNotKept(t *testing.T) {
	s := &Store{}
	s.keepToday(&todayRows{hourRows: hourRows{bytes: maxTodayBytes}})
	if s.today == nil {
		t.Fatal("rows at the limit were not kept")
	}
	s.keepToday(&todayRows{hourRows: hourRows{bytes: maxTodayBytes + 1}})
	if s.today != nil {
		t.Fatal("rows over the limit were kept")
	}
}

func TestSummariesCountEveryRequestWhileOthersAreAdded(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 100, QueueSize: 10000}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const requests = 4000
	seq := func() int64 {
		s.mu.Lock()
		defer s.mu.Unlock()
		return int64(s.seq)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := range requests {
			s.Add(Event{Timestamp: now, Model: fmt.Sprint("m", i%3), Account: "a"})
			if i%50 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
	})
	for i := range 4 {
		f := []Filter{{Since: now.Add(-7 * 24 * time.Hour)}, {Since: now.Add(-7 * 24 * time.Hour), Account: "a"}}[i%2]
		wg.Go(func() {
			for {
				before := seq()
				got := s.Summarize(f, 24*time.Hour, 0).Requests
				if after := seq(); got < before || got > after {
					t.Errorf("counted %d requests, want %d to %d", got, before, after)
					return
				}
				if before == requests {
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestTodayRowsShowTheDeviceNameOfItsLastRequest(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	for _, limit := range []int{2, 100} {
		s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: limit}, func() time.Time { return now }, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"laptop", "desk", "laptop", ""} {
			s.Add(Event{Timestamp: now, Model: "m", Device: laptopID, DeviceName: name})
		}
		s.Flush()
		got := s.Summarize(Filter{Since: now.Add(-7 * 24 * time.Hour)}, time.Hour, 0).Devices
		if len(got) != 1 || got[0].Label != "laptop" || got[0].Requests != 4 {
			t.Errorf("ring %d: devices %+v, want laptop with 4 requests", limit, got)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestTodayRowsForgetAnEvictedRequestDatedTomorrow(t *testing.T) {
	now := time.Date(2026, 11, 19, 23, 58, 0, 0, time.UTC)
	s, err := openStore(Options{Dir: t.TempDir(), MaxEvents: 3}, func() time.Time { return now }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := Filter{Since: now.Add(-7 * 24 * time.Hour)}
	for i, ahead := range []time.Duration{3 * time.Minute, 0, 0, 0} {
		s.Add(Event{Timestamp: now.Add(ahead), Model: "m"})
		s.Flush()
		got, want := s.Summarize(f, time.Hour, 0), replaySummary(s, f, time.Hour, 0)
		if !reflect.DeepEqual(got, want) || got.Requests != int64(min(i+1, 3)) {
			t.Errorf("after %d requests: got %+v, want %+v", i+1, got.Totals, want.Totals)
		}
	}
}
