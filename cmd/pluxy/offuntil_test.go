package main

import (
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func TestTimeAheadReadsWhatPeopleSay(t *testing.T) {
	now := time.Date(2026, 12, 26, 17, 30, 0, 0, time.FixedZone("AEDT", 11*3600))
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 12, day, hour, minute, 0, 0, now.Location())
	}
	for said, want := range map[string]time.Time{
		"tomorrow": at(27, 0, 0), "8h": at(27, 1, 30), "18:00": at(26, 18, 0), "09:00": at(27, 9, 0), "2026-12-28T09:00:00+11:00": at(28, 9, 0),
	} {
		if got, ok := timeAhead(said, now); !ok || !got.Equal(want) {
			t.Errorf("%q is %v %v, want %v", said, got, ok, want)
		}
	}
	if _, ok := timeAhead("someday", now); ok {
		t.Error("someday is a time")
	}
}

func TestFullestResetTakesTheLimitWithLeastLeft(t *testing.T) {
	now := time.Unix(1000, 0)
	used := func(v float64) *float64 { return &v }
	got, ok := fullestReset([]protocol.QuotaLimit{{UsedPercent: used(40), ResetsAt: 9000}, {UsedPercent: used(95), ResetsAt: 2000}, {UsedPercent: used(99), ResetsAt: 500}}, now)
	if !ok || got.Unix() != 2000 {
		t.Errorf("reset at %v %v, want 2000", got, ok)
	}
	if _, ok := fullestReset(nil, now); ok {
		t.Error("no limits have a reset")
	}
}

func TestFullestResetComparesAmountsBeforeRounding(t *testing.T) {
	now := time.Unix(1000, 0)
	daily := protocol.QuotaLimit{ID: "daily", Remaining: new(0.0), Limit: new(100.0), ResetsAt: 3000}
	weekly := protocol.QuotaLimit{ID: "weekly", UsedPercent: new(95.0), ResetsAt: 4000}
	hourly := protocol.QuotaLimit{ID: "hourly", Used: new(951.0), Limit: new(1000.0), ResetsAt: 2000}
	for _, c := range []struct {
		name   string
		limits []protocol.QuotaLimit
		want   int64
	}{
		{"remaining alone", []protocol.QuotaLimit{daily}, 3000},
		{"nothing left", []protocol.QuotaLimit{weekly, daily}, 3000},
		{"95.1 beats 95", []protocol.QuotaLimit{weekly, hourly}, 2000},
		{"already reset", []protocol.QuotaLimit{weekly, {Remaining: new(0.0), Limit: new(100.0), ResetsAt: 1000}}, 4000},
		{"zero limit", []protocol.QuotaLimit{weekly, {Used: new(3.0), Limit: new(0.0), ResetsAt: 5000}}, 4000},
		{"unlimited", []protocol.QuotaLimit{weekly, {Unlimited: true, UsedPercent: new(100.0), ResetsAt: 5000}}, 4000},
		{"explicit percent wins", []protocol.QuotaLimit{weekly, {UsedPercent: new(10.0), Remaining: new(0.0), Limit: new(100.0), ResetsAt: 5000}}, 4000},
	} {
		if got, ok := fullestReset(c.limits, now); !ok || got.Unix() != c.want {
			t.Errorf("%s: reset at %v %v, want %d", c.name, got, ok, c.want)
		}
	}
}
