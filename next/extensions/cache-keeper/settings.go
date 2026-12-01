package main

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/cache-keeper/windowstart"
)

type settings struct {
	keepWarm bool
	maxChats int
	keepFor  time.Duration
	interval time.Duration
	windows  windowstart.Config
}

var defaultSettings = settings{keepWarm: true, maxChats: 4, keepFor: 2 * time.Hour, interval: 50 * time.Minute, windows: windowstart.Config{Enabled: true}}

const minRetryMinutes = 0.016

type rawSettings struct {
	KeepChatsWarm     *bool    `json:"keep_chats_warm"`
	MaxChats          *int     `json:"max_chats"`
	KeepHours         *float64 `json:"keep_hours"`
	IntervalMinutes   *int     `json:"interval_minutes"`
	StartWindows      *bool    `json:"start_windows"`
	StartHour         *int     `json:"start_hour"`
	EndHour           *int     `json:"end_hour"`
	EndGraceMinutes   *float64 `json:"end_grace_minutes"`
	GraceSeconds      *float64 `json:"grace_seconds"`
	RetryMinutes      *float64 `json:"retry_minutes"`
	BackoffMultiplier *float64 `json:"backoff_multiplier"`
	MaxFailures       *int     `json:"max_failures"`
	HoldSeconds       *float64 `json:"hold_seconds"`
	WindowChoices     *string  `json:"window_choices"`
}

func parseSettings(raw json.RawMessage) (settings, error) {
	var in rawSettings
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &in); err != nil {
			return settings{}, err
		}
	}
	s := defaultSettings
	if in.KeepChatsWarm != nil {
		s.keepWarm = *in.KeepChatsWarm
	}
	if n := in.MaxChats; n != nil {
		if *n < 1 || *n > 32 {
			return settings{}, fmt.Errorf("max_chats is %d; want 1 to 32", *n)
		}
		s.maxChats = *n
	}
	if h := in.KeepHours; h != nil {
		if !(*h >= 0.25 && *h <= 24) {
			return settings{}, fmt.Errorf("keep_hours is %g; want 0.25 to 24", *h)
		}
		s.keepFor = time.Duration(*h * float64(time.Hour))
	}
	if m := in.IntervalMinutes; m != nil {
		if *m < 1 || *m > 59 {
			return settings{}, fmt.Errorf("interval_minutes is %d; want 1 to 59", *m)
		}
		s.interval = time.Duration(*m) * time.Minute
	}
	w, err := in.windows()
	if err != nil {
		return settings{}, err
	}
	s.windows = w
	return s, nil
}

func (in rawSettings) windows() (windowstart.Config, error) {
	c := windowstart.Config{Enabled: true}
	if in.StartWindows != nil {
		c.Enabled = *in.StartWindows
	}
	for _, h := range []struct {
		name string
		v    *int
		to   **int
	}{{"start_hour", in.StartHour, &c.StartHour}, {"end_hour", in.EndHour, &c.EndHour}} {
		if h.v == nil {
			continue
		}
		if *h.v < 0 || *h.v > 23 {
			return c, fmt.Errorf("%s is %d; want 0 to 23", h.name, *h.v)
		}
		*h.to = h.v
	}
	for _, d := range []struct {
		name     string
		v        *float64
		min, max float64
		unit     time.Duration
		to       **int64
	}{
		{"end_grace_minutes", in.EndGraceMinutes, 0, 1440, time.Minute, &c.EndGraceMS},
		{"grace_seconds", in.GraceSeconds, 0, 86400, time.Second, &c.GraceMS},
		{"retry_minutes", in.RetryMinutes, minRetryMinutes, 1440, time.Minute, &c.RetryMS},
		{"hold_seconds", in.HoldSeconds, 15, 86400, time.Second, &c.HoldMS},
	} {
		if d.v == nil {
			continue
		}
		if !(*d.v >= d.min && *d.v <= d.max) {
			return c, fmt.Errorf("%s is %g; want %g to %g", d.name, *d.v, d.min, d.max)
		}
		ms := int64(math.Round(*d.v * float64(d.unit/time.Millisecond)))
		*d.to = &ms
	}
	if m := in.BackoffMultiplier; m != nil {
		if !(*m >= 1 && *m <= 10) {
			return c, fmt.Errorf("backoff_multiplier is %g; want 1 to 10", *m)
		}
		c.BackoffMultiplier = m
	}
	if n := in.MaxFailures; n != nil {
		if *n < 1 || *n > 10 {
			return c, fmt.Errorf("max_failures is %d; want 1 to 10", *n)
		}
		c.MaxFailures = n
	}
	if in.WindowChoices != nil {
		choices, err := windowstart.ParseChoices(*in.WindowChoices)
		if err != nil {
			return c, fmt.Errorf("window_choices: %w", err)
		}
		c.Chosen = strings.TrimSpace(*in.WindowChoices) != ""
		c.Extensions, c.Accounts = choices.Extensions, choices.Accounts
	}
	return c, nil
}
