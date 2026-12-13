package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"net/url"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	version           = "0.1.0"
	defaultLowPercent = 20
	levelLow          = "low"
	levelOut          = "out"
	runningLowPiece   = "running-low"
)

type alerts struct {
	lowPercent atomic.Int64
	quietBack  atomic.Bool
	mu         sync.Mutex
	latest     map[string]protocol.QuotaReading
}

type armed struct {
	Level    string `json:"level"`
	ResetsAt int64  `json:"resets_at"`
}

func main() {
	a := newAlerts()
	err := sdk.Serve(sdk.Extension{
		ID:        os.Getenv(protocol.EnvExtensionID),
		Version:   version,
		Configure: a.configure,
		Events:    a.event,
		Attached:  a.attached,
		Pieces:    map[string]sdk.PieceHandler{runningLowPiece: a.runningLow},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "quota-alerts:", err)
		os.Exit(1)
	}
}

func newAlerts() *alerts {
	a := &alerts{latest: map[string]protocol.QuotaReading{}}
	a.lowPercent.Store(defaultLowPercent)
	return a
}

func (a *alerts) configure(_ context.Context, settings json.RawMessage) error {
	var s struct {
		LowPercent *int  `json:"low_percent"`
		NotifyBack *bool `json:"notify_back"`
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
	a.quietBack.Store(s.NotifyBack != nil && !*s.NotifyBack)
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
	a.latest[r.Account] = r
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
	if found && json.Unmarshal(raw, &prev) != nil {
		prev = armed{}
	}
	wasOut, newWindow := prev.Level == levelOut, prev.ResetsAt != l.ResetsAt
	if newWindow {
		prev.Level = ""
	}
	level := levelFor(left, int(a.lowPercent.Load()))
	if wasOut && level != levelOut && (newWindow || level == "") {
		if !a.quietBack.Load() {
			if _, err := h.Notify(ctx, backMessage(r, l, left)); err != nil {
				logf("%s: notifying: %v", key, err)
				return
			}
		}
		prev.Level = ""
	}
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
	a.remember(ctx, h, key, armed{Level: level, ResetsAt: l.ResetsAt})
}

func (a *alerts) remember(ctx context.Context, h *sdk.Host, key string, v armed) {
	if err := h.StatePut(ctx, key, v); err != nil {
		logf("%s: remembering the alert: %v", key, err)
	}
}

func (a *alerts) runningLow(ctx context.Context, _ *sdk.PieceCall) (protocol.PieceData, error) {
	low := int(a.lowPercent.Load())
	if readings, err := sdk.HostFrom(ctx).Quota(ctx, ""); err == nil {
		return lowList(readings, low), nil
	}
	a.mu.Lock()
	readings := slices.Collect(maps.Values(a.latest))
	a.mu.Unlock()
	return lowList(readings, low), nil
}

type lowLimit struct {
	item protocol.ListItem
	left float64
}

func lowList(readings []protocol.QuotaReading, low int) protocol.List {
	var found []lowLimit
	for _, r := range readings {
		if r.Quota == nil {
			continue
		}
		for _, l := range r.Quota.Limits {
			left, ok := percentLeft(l)
			if !ok || levelFor(left, low) == "" {
				continue
			}
			found = append(found, lowLimit{item: lowItem(r, l, left), left: left})
		}
	}
	slices.SortStableFunc(found, func(x, y lowLimit) int {
		return cmp.Or(cmp.Compare(x.left, y.left), cmp.Compare(x.item.Title, y.item.Title))
	})
	list := protocol.List{Items: []protocol.ListItem{}}
	for _, f := range found[:min(len(found), protocol.MaxPieceItems)] {
		list.Items = append(list.Items, f.item)
	}
	if len(list.Items) == 0 {
		list.Items = append(list.Items, protocol.ListItem{Title: "Nothing is running low",
			Detail: fmt.Sprintf("You get an alert when a limit has %d%% or less left.", low), Tone: protocol.ToneGood})
	}
	return list
}

func lowItem(r protocol.QuotaReading, l protocol.QuotaLimit, left float64) protocol.ListItem {
	it := protocol.ListItem{Title: clip(who(r), protocol.MaxPieceLabel), Href: "#/accounts/" + url.PathEscape(r.Account)}
	if len(it.Href) > protocol.MaxPieceHref {
		it.Href = ""
	}
	detail := fmt.Sprintf("%d%% of the %s left", int(left), limitName(l))
	it.Badge, it.Tone = fmt.Sprintf("%d%% left", int(left)), protocol.ToneWarn
	if left <= 0 {
		detail = "The " + limitName(l) + " is used up"
		it.Badge, it.Tone = "Used up", protocol.ToneBad
	}
	it.Detail = clip(detail+resetsText(l.ResetsAt, r.FetchedAt), protocol.MaxPieceDetail)
	return it
}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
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
	case l.Remaining != nil && l.Limit != nil && *l.Limit > 0:
		used = (*l.Limit - *l.Remaining) / *l.Limit * 100
	default:
		return 0, false
	}
	left := 100 - math.Min(100, math.Max(0, used))
	if left <= 0 {
		return 0, true
	}
	return math.Max(1, math.Round(left)), true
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

func who(r protocol.QuotaReading) string {
	return cmp.Or(r.Label, r.Account)
}

func limitName(l protocol.QuotaLimit) string {
	return cmp.Or(l.Label, l.ID)
}

func message(r protocol.QuotaReading, l protocol.QuotaLimit, level string, left float64) protocol.Notify {
	resets := resetsText(l.ResetsAt, r.FetchedAt)
	n := protocol.Notify{Title: "Running low", Tone: protocol.ToneWarn, Account: r.Account}
	n.Body = fmt.Sprintf("%s: %d%% of the %s left%s.", who(r), int(left), limitName(l), resets)
	if level == levelOut {
		n.Title, n.Tone = "Limit used up", protocol.ToneBad
		n.Body = fmt.Sprintf("%s: the %s is used up%s.", who(r), limitName(l), resets)
	}
	n.Body = clip(n.Body, protocol.MaxNotifyBody)
	return n
}

func backMessage(r protocol.QuotaReading, l protocol.QuotaLimit, left float64) protocol.Notify {
	body := fmt.Sprintf("%s: the %s is back, with %d%% left.", who(r), limitName(l), int(left))
	return protocol.Notify{Title: "Limit back", Tone: protocol.ToneGood, Account: r.Account, Body: clip(body, protocol.MaxNotifyBody)}
}

func resetsText(resetsAt int64, reading time.Time) string {
	if resetsAt <= 0 {
		return ""
	}
	at := time.Unix(resetsAt, 0).Local()
	if y, m, d := at.Date(); y == reading.Local().Year() && m == reading.Local().Month() && d == reading.Local().Day() {
		return ", resets " + at.Format("15:04 MST")
	}
	return ", resets " + at.Format("2 Jan 15:04 MST")
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "quota-alerts: "+format+"\n", args...)
}
