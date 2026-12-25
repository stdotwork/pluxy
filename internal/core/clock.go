package core

import (
	"context"
	"time"
)

const (
	clockLooked = 5 * time.Second
	clockJump   = 5 * time.Second
)

func watchClock(ctx context.Context, jumped func()) {
	t := time.NewTicker(clockLooked)
	defer t.Stop()
	last := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := time.Now()
		if clockJumped(last, now) {
			jumped()
		}
		last = now
	}
}

func clockJumped(last, now time.Time) bool {
	wall := now.Round(0).Sub(last.Round(0))
	return wall < -clockJump || wall > clockLooked+clockJump
}
