package usage

import (
	"fmt"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

func BenchmarkSummarizeToday(b *testing.B) {
	now := time.Date(2026, 11, 19, 23, 0, 0, 0, time.UTC)
	week, month := now.Add(-7*24*time.Hour), now.Add(-30*24*time.Hour)
	shapes := []struct {
		name   string
		f      Filter
		bucket time.Duration
	}{
		{"all by hour", Filter{Since: week}, time.Hour},
		{"one account", Filter{Since: week, Account: "account-1"}, time.Hour},
		{"30 days by day", Filter{Since: month}, 24 * time.Hour},
	}
	for _, mix := range []struct {
		name                   string
		models, accounts, keys int
	}{{"usual", 5, 4, 5}, {"many keys", 20, 50, 100}} {
		for _, requests := range []int{5000, 15000, 50000} {
			dir := b.TempDir()
			opts := Options{Dir: dir, QueueSize: requests}
			s, err := openStore(opts, func() time.Time { return now }, nil)
			if err != nil {
				b.Fatal(err)
			}
			event := func(i int) Event {
				h := i * 7919
				return Event{Timestamp: now.Add(-time.Duration(requests-i%requests) * 23 * time.Hour / time.Duration(requests)),
					Endpoint: "/v1/responses", Model: fmt.Sprint("model-", h%mix.models), Provider: "provider", KeyID: fmt.Sprint("key-", h/3%mix.keys),
					Account: fmt.Sprint("account-", h/7%mix.accounts), LatencyMS: 900, TTFTMS: i64(80),
					Tokens: Tokens{Input: i64(1000), Output: i64(200), Total: i64(1200)}, CostUSD: f64(0.0123)}
			}
			for i := range requests {
				s.Add(event(i))
			}
			s.Flush()
			for _, shape := range shapes {
				b.Run(fmt.Sprintf("%s/%d/%s", mix.name, requests, shape.name), func(b *testing.B) {
					s.Summarize(shape.f, shape.bucket, 0)
					var longest atomic.Int64
					stop, stopped := make(chan struct{}), make(chan struct{})
					go func() {
						defer close(stopped)
						for {
							select {
							case <-stop:
								return
							default:
							}
							from := time.Now()
							s.mu.Lock()
							wait := int64(time.Since(from))
							s.mu.Unlock()
							longest.Store(max(longest.Load(), wait))
							runtime.Gosched()
						}
					}()
					var waits []int64
					b.ReportAllocs()
					for b.Loop() {
						longest.Store(0)
						s.Add(event(0))
						s.Summarize(shape.f, shape.bucket, 0)
						waits = append(waits, longest.Load())
					}
					close(stop)
					<-stopped
					slices.Sort(waits)
					b.ReportMetric(float64(waits[len(waits)/2])/1e3, "lock-wait-µs")
				})
			}
			if err := s.Close(); err != nil {
				b.Fatal(err)
			}
		}
	}
}
