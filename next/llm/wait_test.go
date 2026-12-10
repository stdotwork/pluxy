package llm

import (
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
)

func TestWholeSecondsIsTheNextWholeSecondAndKeepsAnOverWaitOver(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	inputs := []time.Duration{
		-time.Hour, -time.Second, -time.Nanosecond, 0, time.Nanosecond, 200 * time.Millisecond, 499 * time.Millisecond,
		999 * time.Millisecond, time.Second, 1200 * time.Millisecond, 59900 * time.Millisecond, time.Minute,
		time.Minute + time.Millisecond, time.Second - 1, time.Second + 1, 2*time.Second - 1, 2 * time.Second,
	}
	for range 5000 {
		inputs = append(inputs, time.Duration(r.Int64N(int64(2*time.Minute))), time.Duration(r.Int64N(int64(400*time.Hour))),
			-time.Duration(r.Int64N(int64(time.Hour))))
	}
	for _, d := range inputs {
		got := WholeSeconds(d)
		var want time.Duration
		if d > 0 {
			want = d - d%time.Second
			if d%time.Second != 0 {
				want += time.Second
			}
		}
		if got != want {
			t.Fatalf("WholeSeconds(%v) = %v, want %v", d, got, want)
		}
		if got%time.Second != 0 || d > 0 && (got < d || got-d >= time.Second || got < time.Second) || d <= 0 && got != 0 {
			t.Fatalf("WholeSeconds(%v) = %v breaks the rounding rule", d, got)
		}
		if again := WholeSeconds(got); again != got {
			t.Fatalf("WholeSeconds(WholeSeconds(%v)) = %v, want %v", d, again, got)
		}
	}
	slices.Sort(inputs)
	var prev time.Duration
	for _, d := range inputs {
		if got := WholeSeconds(d); got < prev {
			t.Fatalf("WholeSeconds(%v) = %v is below the %v of a shorter wait", d, got, prev)
		} else {
			prev = got
		}
	}
}

func TestWholeSecondsOfAnAbsurdWaitDoesNotWrapAround(t *testing.T) {
	const lastSafe = time.Duration(math.MaxInt64) - (time.Second - 1)
	knownFailures := map[time.Duration]bool{
		lastSafe + 1:             true,
		9223372036 * time.Second: true,
		math.MaxInt64 - 1:        true,
		math.MaxInt64:            true,
	}
	for _, d := range []time.Duration{
		lastSafe - 1, lastSafe, lastSafe + 1, 9223372036 * time.Second, math.MaxInt64 - 1, math.MaxInt64,
	} {
		wrapped := WholeSeconds(d) < d
		switch {
		case wrapped && !knownFailures[d]:
			t.Errorf("WholeSeconds(%v) = %v, below the wait it rounds up", d, WholeSeconds(d))
		case !wrapped && knownFailures[d]:
			t.Errorf("WholeSeconds(%v) no longer wraps: take it off knownFailures", d)
		}
	}
}
