package core

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
)

func TestAClockThatSkippedTimeIsNoticed(t *testing.T) {
	last := time.Now()
	for _, tc := range []struct {
		name          string
		awake, asleep time.Duration
		want          bool
	}{
		{"a normal look", clockLooked, 0, false},
		{"a late look", clockLooked + clockJump/2, 0, false},
		{"a night asleep", clockLooked, 8 * time.Hour, true},
		{"the process stood still", time.Hour, 0, true},
		{"the clock set back", clockLooked, -time.Hour, true},
		{"the clock corrected by a second", clockLooked, -time.Second, false},
	} {
		if got := clockJumped(last, testenv.MoveWallClock(t, last.Add(tc.awake), tc.asleep)); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
