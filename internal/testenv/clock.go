package testenv

import (
	"testing"
	"time"
	"unsafe"
)

func MoveWallClock(t testing.TB, now time.Time, by time.Duration) time.Time {
	t.Helper()
	moved := now.Add(by)
	(*struct {
		wall      uint64
		monotonic int64
		loc       *time.Location
	})(unsafe.Pointer(&moved)).monotonic -= int64(by)
	if moved.Sub(now) != 0 || moved.Round(0).Sub(now.Round(0)) != by {
		t.Fatalf("moving the wall clock of %v by %s gave %v", now, by, moved)
	}
	return moved
}
