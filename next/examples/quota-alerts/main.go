package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	defaultLowPercent = 20
	levelLow          = "low"
	levelOut          = "out"
)

type alerts struct {
	lowPercent atomic.Int64
	mu         sync.Mutex
}

type armed struct {
	Level    string `json:"level"`
	ResetsAt int64  `json:"resets_at"`
}

func main() {
	a := &alerts{}
	a.lowPercent.Store(defaultLowPercent)
	err := sdk.Serve(sdk.Extension{
		ID:        os.Getenv(protocol.EnvExtensionID),
		Version:   "0.1.0",
		Configure: a.configure,
		Events:    a.event,
		Attached:  a.attached,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "quota-alerts:", err)
		os.Exit(1)
	}
}

func (a *alerts) configure(_ context.Context, settings json.RawMessage) error {
	var s struct {
		LowPercent *int `json:"low_percent"`
	}
	if err := json.Unmarshal(settings, &s); err != nil {
		return err
	}
	low := defaultLowPercent
	if s.LowPercent != nil {
		low = *s.LowPercent
	}
	if low < 1 || low > 99 {
		return fmt.Errorf("low_percent is %d; want 1 to 99", low)
	}
	a.lowPercent.Store(int64(low))
	return nil
}

func (a *alerts) attached(ctx context.Context, h *sdk.Host) {
	readings, err := h.Quota(ctx, "")
	if err != nil {
		logf("reading the quota at startup: %v", err)
		return
	}
	for _, r := range readings {
		a.apply(ctx, h, r)
	}
}

func (a *alerts) event(ctx context.Context, ev protocol.Event) {
	if ev.Type != protocol.EventQuotaUpdated {
		return
	}
	var r protocol.QuotaReading
	if err := json.Unmarshal(ev.Data, &r); err != nil {
		logf("event %d: %v", ev.ID, err)
		return
	}
	a.apply(ctx, sdk.HostFrom(ctx), r)
}

func (a *alerts) apply(ctx context.Context, h *sdk.Host, r protocol.QuotaReading) {
	if r.Quota == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, l := range r.Quota.Limits {
		a.check(ctx, h, r, l)
	}
}

func (a *alerts) check(ctx context.Context, h *sdk.Host, r protocol.QuotaReading, l protocol.QuotaLimit) {
	left, ok := percentLeft(l)
	if !ok {
		return
	}
	key := stateKey(r.Account, l.ID)
	raw, found, err := h.StateGet(ctx, key)
	if err != nil {
		logf("%s: reading state: %v", key, err)
		return
	}
	var prev armed
	if found && json.Unmarshal(raw, &prev) == nil && prev.ResetsAt != l.ResetsAt {
		prev.Level = ""
	}
	level := levelFor(left, int(a.lowPercent.Load()))
	switch {
	case level == "":
		if found {
			if _, err := h.StateDelete(ctx, key); err != nil {
				logf("%s: clearing state: %v", key, err)
			}
		}
		return
	case rank(prev.Level) >= rank(level):
		return
	}
	if _, err := h.Notify(ctx, message(r, l, level, left)); err != nil {
		logf("%s: notifying: %v", key, err)
		return
	}
	if err := h.StatePut(ctx, key, armed{Level: level, ResetsAt: l.ResetsAt}); err != nil {
		logf("%s: remembering the alert: %v", key, err)
	}
}

func percentLeft(l protocol.QuotaLimit) (float64, bool) {
	var used float64
	switch {
	case l.Unlimited:
		return 0, false
	case l.UsedPercent != nil:
		used = *l.UsedPercent
	case l.Used != nil && l.Limit != nil && *l.Limit > 0:
		used = *l.Used / *l.Limit * 100
	default:
		return 0, false
	}
	return math.Min(100, math.Max(0, math.Round(100-used))), true
}

func levelFor(left float64, low int) string {
	switch {
	case left <= 0:
		return levelOut
	case left <= float64(low):
		return levelLow
	}
	return ""
}

func rank(level string) int {
	switch level {
	case levelLow:
		return 1
	case levelOut:
		return 2
	}
	return 0
}

func stateKey(account, limit string) string {
	return "limit/" + url.QueryEscape(account) + "/" + url.QueryEscape(limit)
}

func message(r protocol.QuotaReading, l protocol.QuotaLimit, level string, left float64) protocol.Notify {
	who := r.Label
	if who == "" {
		who = r.Account
	}
	name := l.Label
	if name == "" {
		name = l.ID
	}
	resets := resetsText(l.ResetsAt, r.FetchedAt)
	n := protocol.Notify{Title: "Running low", Tone: protocol.ToneWarn}
	n.Body = fmt.Sprintf("%s: %d%% of the %s left%s.", who, int(left), name, resets)
	if level == levelOut {
		n.Title, n.Tone = "Limit used up", protocol.ToneBad
		n.Body = fmt.Sprintf("%s: the %s is used up%s.", who, name, resets)
	}
	if runes := []rune(n.Body); len(runes) > protocol.MaxNotifyBody {
		n.Body = string(runes[:protocol.MaxNotifyBody])
	}
	return n
}

func resetsText(resetsAt int64, reading time.Time) string {
	if resetsAt <= 0 {
		return ""
	}
	at := time.Unix(resetsAt, 0).UTC()
	if y, m, d := at.Date(); y == reading.UTC().Year() && m == reading.UTC().Month() && d == reading.UTC().Day() {
		return ", resets " + at.Format("15:04") + " UTC"
	}
	return ", resets " + at.Format("2 Jan 15:04") + " UTC"
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "quota-alerts: "+format+"\n", args...)
}
