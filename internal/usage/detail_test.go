package usage

import (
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
		})
	}
}
