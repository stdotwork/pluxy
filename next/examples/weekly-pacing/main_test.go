package main

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func pct(v float64) *float64 { return &v }

func weekLimit(used float64, leftOfWeek float64) protocol.QuotaLimit {
	return protocol.QuotaLimit{ID: "weekly", UsedPercent: pct(used), WindowSeconds: weekSeconds, ResetsAt: now.Unix() + int64(leftOfWeek*weekSeconds)}
}

func candidate(id string, active int, limits ...protocol.QuotaLimit) protocol.RouteCandidate {
	return protocol.RouteCandidate{ID: id, Active: active, Limits: limits}
}

func order(t *testing.T, candidates ...protocol.RouteCandidate) []string {
	t.Helper()
	res, err := pacing{now: func() time.Time { return now }}.order(context.Background(), &sdk.StrategyCall{Candidates: candidates})
	if err != nil {
		t.Fatal(err)
	}
	if res.Valid != time.Second {
		t.Errorf("valid %v, want 1s", res.Valid)
	}
	return res.Order
}

func TestOrdersByHeadroomHighToLow(t *testing.T) {
	got := order(t,
		candidate("on-plan", 0, weekLimit(50, 0.5)),
		candidate("ahead", 0, weekLimit(10, 0.5)),
		candidate("behind", 0, weekLimit(90, 0.5)),
		candidate("fresh-week", 0, weekLimit(5, 1)),
	)
	if want := []string{"ahead", "on-plan", "fresh-week", "behind"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestHeadroomIsTheShareLeftMinusTheShareOfTheWeekLeft(t *testing.T) {
	h, ok := headroom([]protocol.QuotaLimit{weekLimit(30, 0.25)}, now)
	if !ok || math.Abs(h-(0.7-0.25)) > 1e-9 {
		t.Errorf("headroom %v, %v; want 0.45", h, ok)
	}
}

func TestAccountsWithoutAReadingComeAfterThoseWithOne(t *testing.T) {
	got := order(t,
		candidate("a-none", 0),
		candidate("z-spent", 0, weekLimit(100, 1)),
		candidate("b-none", 0, protocol.QuotaLimit{ID: "weekly"}),
	)
	if want := []string{"z-spent", "a-none", "b-none"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestTiesGoToTheLessBusyThenTheLowerID(t *testing.T) {
	same := weekLimit(20, 0.5)
	got := order(t,
		candidate("c", 1, same),
		candidate("b", 2, same),
		candidate("a", 1, same),
		candidate("d", 0, same),
	)
	if want := []string{"d", "a", "c", "b"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestOnlyTheWeeklyLimitCounts(t *testing.T) {
	five := protocol.QuotaLimit{ID: "five_hour", UsedPercent: pct(99), WindowSeconds: 5 * 3600, ResetsAt: now.Unix() + 3600}
	month := protocol.QuotaLimit{ID: "monthly", UsedPercent: pct(1), WindowSeconds: 30 * 24 * 3600, ResetsAt: now.Unix() + 3600}
	feature := protocol.QuotaLimit{ID: "review", Feature: true, UsedPercent: pct(0), WindowSeconds: weekSeconds, ResetsAt: now.Unix() + weekSeconds/2}
	scoped := protocol.QuotaLimit{ID: "opus", Models: []string{"m"}, UsedPercent: pct(0), WindowSeconds: weekSeconds, ResetsAt: now.Unix() + weekSeconds/2}
	unlimited := protocol.QuotaLimit{ID: "u", Unlimited: true, WindowSeconds: weekSeconds, ResetsAt: now.Unix() + weekSeconds/2}
	for _, tc := range []struct {
		name   string
		limits []protocol.QuotaLimit
		want   float64
		has    bool
	}{
		{"a week beside a shorter window", []protocol.QuotaLimit{five, weekLimit(40, 0.5)}, 0.1, true},
		{"a week beside a longer window", []protocol.QuotaLimit{month, weekLimit(40, 0.5)}, 0.1, true},
		{"the longest window when there is no week", []protocol.QuotaLimit{five, {ID: "monthly", UsedPercent: pct(40), WindowSeconds: 4 * weekSeconds, ResetsAt: now.Unix() + 2*weekSeconds}}, 0.6 - 0.5, true},
		{"a feature limit is skipped", []protocol.QuotaLimit{feature, weekLimit(40, 0.5)}, 0.1, true},
		{"a limit for some models is skipped", []protocol.QuotaLimit{scoped, weekLimit(40, 0.5)}, 0.1, true},
		{"only skipped limits is no reading", []protocol.QuotaLimit{feature, scoped, unlimited}, 0, false},
		{"a limit with no window is no reading", []protocol.QuotaLimit{{ID: "x", UsedPercent: pct(1), ResetsAt: now.Unix() + 10}}, 0, false},
		{"a limit with no reset time is no reading", []protocol.QuotaLimit{{ID: "x", UsedPercent: pct(1), WindowSeconds: weekSeconds}}, 0, false},
		{"amounts stand in for a share", []protocol.QuotaLimit{{ID: "w", Used: pct(40), Limit: pct(100), WindowSeconds: weekSeconds, ResetsAt: now.Unix() + weekSeconds/2}}, 0.1, true},
		{"a reset time already past counts as no time left", []protocol.QuotaLimit{{ID: "w", UsedPercent: pct(40), WindowSeconds: weekSeconds, ResetsAt: now.Unix() - 10}}, 0.6, true},
		{"a reset time beyond the window counts as a whole window left", []protocol.QuotaLimit{{ID: "w", UsedPercent: pct(40), WindowSeconds: weekSeconds, ResetsAt: now.Unix() + 2*weekSeconds}}, 0.6 - 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ok := headroom(tc.limits, now)
			if ok != tc.has || (ok && math.Abs(h-tc.want) > 1e-9) {
				t.Errorf("headroom %v, %v; want %v, %v", h, ok, tc.want, tc.has)
			}
		})
	}
}

func TestEveryCandidateIsInTheOrder(t *testing.T) {
	got := order(t, candidate("b", 0), candidate("a", 0, weekLimit(1, 0.1)), candidate("c", 3))
	if want := []string{"a", "b", "c"}; !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}
