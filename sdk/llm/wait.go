package llm

import (
	"math"
	"time"
)

// WholeSeconds is the wait d as a client is told it: rounded up to whole seconds and at least one
// second while any is left. A wait that is over (0 or less) stays 0.
func WholeSeconds(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	if d > time.Duration(math.MaxInt64).Truncate(time.Second) {
		return math.MaxInt64
	}
	return (d - 1).Truncate(time.Second) + time.Second
}
