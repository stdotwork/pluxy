package main

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/management"
)

func TestARunningRequestSaysHowLongItsProviderHasBeenQuiet(t *testing.T) {
	now := time.Now()
	ago := func(d time.Duration) *time.Time { return new(now.Add(-d)) }
	for want, q := range map[string]management.RunningRequest{
		"waiting":             {},
		"uploading 45%":       {ProgressAt: ago(time.Second), Upload: &management.RequestUpload{Sent: 450, Size: 1000}},
		"waiting, quiet 40s":  {ProgressAt: ago(40 * time.Second)},
		"replying":            {ProgressAt: ago(12 * time.Second), Replying: true},
		"replying, quiet 15s": {ProgressAt: ago(15 * time.Second), Replying: true},
	} {
		if got := requestState(q, now); got != want {
			t.Errorf("state of %+v = %q, want %q", q, got, want)
		}
	}
}
