package usage

import (
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

type modelRecord struct {
	at      time.Time
	failed  bool
	in, out int64
}

func keptSince(now time.Time, keepDays int) time.Time {
	if keepDays == 0 {
		return time.Time{}
	}
	n := now.UTC()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -(keepDays - 1))
}

func TestRecordsAddUpAcrossRestartsAndPruning(t *testing.T) {
	for _, keepDays := range []int{0, 2, 4} {
		for seed := range uint64(6) {
			t.Run(fmt.Sprintf("keep%d/seed%d", keepDays, seed), func(t *testing.T) {
				r := rand.New(rand.NewPCG(seed, uint64(keepDays)))
				dir := t.TempDir()
				c := &clock{t: time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)}
				opts := Options{Dir: dir, MaxEvents: 5, MaxAge: 24 * time.Hour, KeepDays: intPtr(keepDays)}
				open := func() *Store {
					s, err := openStore(opts, c.now, nil)
					if err != nil {
						t.Fatal(err)
					}
					s.flushTimeout = time.Hour
					s.closeTimeout = time.Hour
					return s
				}
				s := open()
				t.Cleanup(func() { s.Close() })

				var added []modelRecord
				var lastSeq uint64
				check := func(step int) {
					t.Helper()
					since := keptSince(c.now(), keepDays)
					var want Totals
					var oldest *time.Time
					for _, m := range added {
						if since.IsZero() || !m.at.Before(since) {
							if oldest == nil || m.at.Before(*oldest) {
								at := m.at
								oldest = &at
							}
							want.Requests++
							if m.failed {
								want.Failure++
							} else {
								want.Success++
							}
							want.Tokens.Input += m.in
							want.Tokens.Output += m.out
							want.Tokens.Total += m.in + m.out
						}
					}
					s.flushWriter()
					sum := s.Summarize(Filter{Since: since}, 0, 0)
					got := sum.Totals
					if (sum.Oldest == nil) != (oldest == nil) || oldest != nil && !sum.Oldest.Equal(*oldest) {
						t.Fatalf("step %d, now %s: oldest record is %v, want %v", step, c.now().Format(time.RFC3339), sum.Oldest, oldest)
					}
					if got.Requests != want.Requests || got.Failure != want.Failure || got.Success != want.Success || got.Tokens != want.Tokens {
						t.Fatalf("step %d, now %s: kept records add up to %+v, want %+v", step, c.now().Format(time.RFC3339), got, want)
					}
					p := s.Events(Filter{}, 0, 1000)
					for i := 1; i < len(p.Events); i++ {
						if p.Events[i].Seq <= p.Events[i-1].Seq {
							t.Fatalf("step %d: listed seqs %v are not strictly increasing", step, seqs(p))
						}
					}
				}

				for step := range 40 {
					switch op := r.IntN(10); {
					case op < 5:
						at := c.now()
						if r.IntN(5) == 0 {
							at = at.Add(-time.Duration(r.Int64N(int64(72 * time.Hour))))
						}
						m := modelRecord{at: at, failed: r.IntN(4) == 0, in: r.Int64N(1000), out: r.Int64N(1000)}
						seq := s.Add(Event{Timestamp: m.at, Model: "m", Failed: m.failed,
							Tokens: TokensOf(&llm.Usage{InputTokens: &m.in, OutputTokens: &m.out})})
						if seq <= lastSeq {
							t.Fatalf("step %d: Add returned seq %d after %d: a seq was reused", step, seq, lastSeq)
						}
						lastSeq = seq
						added = append(added, m)
					case op < 7:
						c.add(time.Duration(r.Int64N(int64(30 * time.Hour))))
					case op < 9:
						if err := s.Close(); err != nil {
							t.Fatal(err)
						}
						s = open()
					}
					check(step)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				s = open()
				check(-1)
			})
		}
	}
}
