package span

import (
	"errors"
	"math"
	"testing"
	"time"
)

func TestFromMillisRefusesWhatWouldWrap(t *testing.T) {
	if got, want := ErrRange.Error(), "must be between 0 and 2592000000 ms (30 days)"; got != want {
		t.Errorf("ErrRange = %q, want %q", got, want)
	}
	for _, ms := range []int64{-1, Max.Milliseconds() + 1, 10000000000000, math.MaxInt64, math.MinInt64} {
		if d, err := FromMillis(ms); !errors.Is(err, ErrRange) {
			t.Errorf("FromMillis(%d) = %v, %v; want ErrRange", ms, d, err)
		}
	}
	for ms, want := range map[int64]time.Duration{0: 0, 1: time.Millisecond, 1500: 1500 * time.Millisecond, Max.Milliseconds(): Max} {
		if d, err := FromMillis(ms); err != nil || d != want {
			t.Errorf("FromMillis(%d) = %v, %v; want %v", ms, d, err, want)
		}
	}
}
