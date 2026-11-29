// Package bounded reads a whole body up to a size limit and says when the body was larger,
// rather than cutting it short without a word.
package bounded

import (
	"errors"
	"fmt"
	"io"
	"math"
)

// ErrTooLarge is the error every *TooLargeError matches with errors.Is.
var ErrTooLarge = errors.New("larger than the limit")

// TooLargeError reports a body larger than Limit bytes.
type TooLargeError struct {
	Limit int64
}

func (e *TooLargeError) Error() string { return fmt.Sprintf("larger than %d bytes", e.Limit) }

func (e *TooLargeError) Is(target error) bool { return target == ErrTooLarge }

// ReadAll reads r to its end, as io.ReadAll does, but never more than limit bytes (a negative
// limit is 0). When r holds more, it returns the first limit bytes and a *TooLargeError; a
// caller that only needs a prefix, such as the start of an error reply, can use them. Any other
// error is r's.
func ReadAll(r io.Reader, limit int64) ([]byte, error) {
	limit = max(limit, 0)
	b, err := io.ReadAll(io.LimitReader(r, min(limit, math.MaxInt64-1)+1))
	if int64(len(b)) > limit {
		return b[:limit], &TooLargeError{Limit: limit}
	}
	return b, err
}
