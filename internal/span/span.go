// Package span range-checks millisecond durations that people set (timeouts, cooldowns, waits,
// intervals) so a huge or negative value is refused instead of wrapping into a different meaning.
package span

import (
	"fmt"
	"strconv"
	"time"
)

// Max is the longest duration a setting may hold: 30 days.
const Max = 30 * 24 * time.Hour

// ErrRange is the error every out-of-range value matches with errors.Is.
var ErrRange = fmt.Errorf("must be between 0 and %d ms (30 days)", Max.Milliseconds())

// FromMillis returns ms milliseconds, or an error matching ErrRange when ms is negative or more
// than Max.
func FromMillis(ms int64) (time.Duration, error) {
	if ms < 0 || ms > Max.Milliseconds() {
		return 0, fmt.Errorf("%s ms %w", strconv.FormatInt(ms, 10), ErrRange)
	}
	return time.Duration(ms) * time.Millisecond, nil
}
