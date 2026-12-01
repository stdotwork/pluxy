package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	weekSeconds = 7 * 24 * 3600
	validFor    = time.Second
)

type pacing struct {
	now func() time.Time
}

type reading struct {
	id       string
	active   int
	headroom float64
	ok       bool
}

func main() {
	p := pacing{now: time.Now}
	err := sdk.Serve(sdk.Extension{
		ID:         os.Getenv(protocol.EnvExtensionID),
		Version:    "0.1.0",
		Strategies: map[string]sdk.StrategyHandler{"weekly": p.order},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "weekly-pacing:", err)
		os.Exit(1)
	}
}

func (p pacing) order(_ context.Context, call *sdk.StrategyCall) (*sdk.StrategyResult, error) {
	now := p.now()
	readings := make([]reading, 0, len(call.Candidates))
	for _, c := range call.Candidates {
		h, ok := headroom(c.Limits, now)
		readings = append(readings, reading{id: c.ID, active: c.Active, headroom: h, ok: ok})
	}
	slices.SortStableFunc(readings, compare)
	order := make([]string, 0, len(readings))
	for _, r := range readings {
		order = append(order, r.id)
	}
	return &sdk.StrategyResult{Order: order, Valid: validFor}, nil
}

func compare(a, b reading) int {
	if a.ok != b.ok {
		if a.ok {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(b.headroom, a.headroom), cmp.Compare(a.active, b.active), cmp.Compare(a.id, b.id))
}

func headroom(limits []protocol.QuotaLimit, now time.Time) (float64, bool) {
	var weekly *protocol.QuotaLimit
	var used float64
	for i := range limits {
		l := &limits[i]
		u, ok := usedPercent(l)
		if !ok || l.Feature || len(l.Models) > 0 || l.Unlimited || l.WindowSeconds <= 0 || l.ResetsAt <= 0 {
			continue
		}
		if weekly == nil || better(l, weekly) {
			weekly, used = l, u
		}
	}
	if weekly == nil {
		return 0, false
	}
	left := min(max(float64(weekly.ResetsAt-now.Unix()), 0), float64(weekly.WindowSeconds))
	return (100-used)/100 - left/float64(weekly.WindowSeconds), true
}

func better(l, than *protocol.QuotaLimit) bool {
	if (l.WindowSeconds == weekSeconds) != (than.WindowSeconds == weekSeconds) {
		return l.WindowSeconds == weekSeconds
	}
	return l.WindowSeconds > than.WindowSeconds
}

func usedPercent(l *protocol.QuotaLimit) (float64, bool) {
	switch {
	case l.UsedPercent != nil:
		return *l.UsedPercent, true
	case l.Used != nil && l.Limit != nil && *l.Limit > 0:
		return *l.Used / *l.Limit * 100, true
	}
	return 0, false
}
