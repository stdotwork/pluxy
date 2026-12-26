package route

import "time"

func TimeLeft(until, now time.Time) time.Duration {
	// The monotonic clock may stop while the computer sleeps: https://pkg.go.dev/time#hdr-Monotonic_Clocks
	awake, wall := until.Sub(now), until.Round(0).Sub(now.Round(0))
	return min(awake, wall)
}

func wallEnd(until, now time.Time) time.Time {
	return now.Round(0).Add(TimeLeft(until, now))
}
