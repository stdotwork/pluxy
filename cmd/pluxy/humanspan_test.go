package main

import (
	"testing"
	"time"
)

func TestHumanSpanMatchesThePanelCountdown(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Minute:                    "0 seconds",
		0:                               "0 seconds",
		1500 * time.Millisecond:         "2 seconds",
		time.Minute:                     "1 minute",
		61 * time.Second:                "2 minutes",
		15 * time.Minute:                "15 minutes",
		59*time.Minute + 30*time.Second: "1 hour",
		61 * time.Minute:                "1 hour 1 minute",
		4*time.Hour + 17*time.Minute + 20*time.Second: "4 hours 18 minutes",
		5 * time.Hour: "5 hours",
		23*time.Hour + 59*time.Minute + 30*time.Second: "1 day",
		25 * time.Hour: "1 day 1 hour",
		6*24*time.Hour + 3*time.Hour + 18*time.Minute: "6 days 4 hours",
		7 * 24 * time.Hour:                            "7 days",
		48*time.Hour + 2*time.Hour:                    "2 days 2 hours",
	} {
		if got := humanSpan(d); got != want {
			t.Errorf("humanSpan(%v) = %q, want %q", d, got, want)
		}
	}
}
