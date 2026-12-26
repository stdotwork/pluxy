package usage

import (
	"testing"
	"time"
)

func BenchmarkOpenAfterTwoBusyDays(b *testing.B) {
	now := time.Date(2026, 11, 19, 23, 0, 0, 0, time.UTC)
	const each = 50_000
	dir := b.TempDir()
	at := now.Add(-47 * time.Hour)
	s, err := openStore(Options{Dir: dir, QueueSize: 2 * each}, func() time.Time { return at }, nil)
	if err != nil {
		b.Fatal(err)
	}
	ttft, cost := int64(800), 0.031
	for range 2 * each {
		at = at.Add(47 * time.Hour / (2 * each))
		s.Add(Event{Timestamp: at, Endpoint: "messages", Stream: true, Model: "claude-sonnet-4-6", UpstreamModel: "claude-sonnet-4-6",
			Provider: "pluxy/claude", Account: "account-1", AccountName: "Work", KeyID: "0123456789ab", Why: "session", Attempts: 1,
			Status: 200, LatencyMS: 9000, TTFTMS: &ttft, Tokens: Tokens{Input: i64(90_000), Output: i64(700)}, CostUSD: &cost})
	}
	if err := s.Close(); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		s, err := openStore(Options{Dir: dir}, func() time.Time { return now }, nil)
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		s.Close()
		b.StartTimer()
	}
}
