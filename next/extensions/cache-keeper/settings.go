package main

import (
	"encoding/json"
	"fmt"
	"time"
)

type settings struct {
	keepWarm bool
	maxChats int
	keepFor  time.Duration
	interval time.Duration
}

var defaultSettings = settings{keepWarm: true, maxChats: 4, keepFor: 2 * time.Hour, interval: 50 * time.Minute}

func parseSettings(raw json.RawMessage) (settings, error) {
	var in struct {
		KeepChatsWarm   *bool    `json:"keep_chats_warm"`
		MaxChats        *int     `json:"max_chats"`
		KeepHours       *float64 `json:"keep_hours"`
		IntervalMinutes *int     `json:"interval_minutes"`
	}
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
	return s, nil
}
