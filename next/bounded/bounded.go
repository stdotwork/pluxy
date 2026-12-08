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
func ReadAll(r io.Reader, limit int64) ([]byte, error) { return ReadAllSized(r, -1, limit) }

// ReadAllSized is ReadAll for a reader that says how many bytes it holds, such as an HTTP body
// with a Content-Length: when size is from 0 to limit, its buffer grows straight to that size
// once the first MiB has been read, instead of step by step. A negative size is unknown. A
// reader that holds a different number of bytes than it said is read as ReadAll reads it.
func ReadAllSized(r io.Reader, size, limit int64) ([]byte, error) {
	limit = max(limit, 0)
	lr := io.LimitReader(r, min(limit, math.MaxInt64-1)+1)
	var b []byte
	var err error
	if size >= 0 && size <= limit && size < math.MaxInt64 {
		b, err = readInto(make([]byte, 0, min(size+1, sizedStart)), size+1, lr)
	} else {
		b, err = io.ReadAll(lr)
	}
	if int64(len(b)) > limit {
		return b[:limit], &TooLargeError{Limit: limit}
	}
	return b, err
}

const sizedStart = 1 << 20

func readInto(b []byte, want int64, r io.Reader) ([]byte, error) {
	for {
		n, err := r.Read(b[len(b):cap(b)])
		b = b[:len(b)+n]
		if err != nil {
			if err == io.EOF {
				err = nil
			}
			return b, err
		}
		if len(b) == cap(b) && int64(cap(b)) < want {
			b = append(make([]byte, 0, want), b...)
		} else if len(b) == cap(b) {
			b = append(b, 0)[:len(b)]
		}
	}
}
