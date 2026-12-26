package core

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/usage"
)

func TestTheRequestThatStartsAnOutageCountsThoughItsLatencyIsCutToMilliseconds(t *testing.T) {
	since := time.Date(2026, 12, 26, 4, 28, 42, 232_117_100, time.UTC)
	for name, c := range map[string]struct {
		started time.Time
		latency int64
		want    bool
	}{
		"ended just after the outage began":     {since.Add(-1200 * time.Microsecond), 1, true},
		"started and failed in one millisecond": {since.Add(-300 * time.Microsecond), 0, true},
		"ended before the outage began":         {since.Add(-10 * time.Millisecond), 5, false},
	} {
		if got := endedAfter(usage.Event{Timestamp: c.started, LatencyMS: c.latency}, since); got != c.want {
			t.Errorf("%s: counted %v, want %v", name, got, c.want)
		}
	}
}
