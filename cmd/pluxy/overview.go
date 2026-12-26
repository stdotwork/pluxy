package main

import (
	"cmp"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/accountview"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type overview struct {
	status   management.Status
	accounts []management.Account
	running  []management.RunningRequest
	keys     map[string]string
	usage    *management.UsageReply
	recent   *management.UsageEventsReply
	outages  []management.Outage
	link     *management.LinkStatus
	devices  []management.Device
	handles  []named
	at       time.Time
}

const recentShown = 8

func (x *invocation) loadOverview(now time.Time) (*overview, error) {
	o := &overview{at: now, keys: map[string]string{}}
	var accounts management.AccountsReply
	var running management.RequestsReply
	var keys management.ClientKeysReply
	var outages management.OutagesReply
	var devices management.DevicesReply
	var used management.UsageReply
	var recent management.UsageEventsReply
	var linked management.LinkStatus
	day := url.Values{"since": {"24h"}, "bucket": {"1h"}, "buckets": {"24"}}
	last := url.Values{"before": {"0"}, "limit": {fmt.Sprint(recentShown)}}
	calls := []struct {
		path  string
		query url.Values
		out   any
	}{
		{"/status", nil, &o.status}, {"/accounts", nil, &accounts}, {"/requests", nil, &running}, {"/client-keys", nil, &keys},
		{"/outages", nil, &outages}, {"/devices", nil, &devices}, {"/usage", day, &used}, {"/usage/events", last, &recent}, {"/link", nil, &linked},
	}
	errs := make([]error, len(calls))
	var wait sync.WaitGroup
	for i, c := range calls {
		wait.Go(func() { _, errs[i] = x.client.Call(x.ctx, http.MethodGet, c.path, c.query, nil, c.out) })
	}
	wait.Wait()
	if err := cmp.Or(errs[0], errs[1]); err != nil {
		return nil, err
	}
	o.accounts, o.running, o.outages, o.devices = accounts.Accounts, running.Requests, outages.Outages, devices.Devices
	for _, k := range keys.Keys {
		o.keys[k.ID] = cmpOr(k.Label, k.Masked)
	}
	if errs[6] == nil && used.Enabled {
		o.usage = &used
	}
	if errs[7] == nil && recent.Enabled {
		o.recent = &recent
	}
	if errs[8] == nil && linked.State == management.LinkLinked {
		o.link = &linked
	}
	o.handles = namedAccounts(o.accounts)
	slices.SortStableFunc(o.accounts, func(a, b management.Account) int {
		return cmp.Or(cmp.Compare(providerTitle(a.Extension), providerTitle(b.Extension)), cmp.Compare(standing(a), standing(b)), cmp.Compare(shownName(a), shownName(b)))
	})
	return o, nil
}

func shownName(a management.Account) string { return cmp.Or(a.Name, a.Label, a.ID) }

func standing(a management.Account) int {
	if a.Kind == protocol.CredentialAPIKey {
		return 1
	}
	return 0
}

func shortSpan(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(max(d, 0).Seconds()))
	}
	m := int(d.Round(time.Minute) / time.Minute)
	switch {
	case m < 60:
		return fmt.Sprintf("%dm", m)
	case m < 24*60 && m%60 == 0:
		return fmt.Sprintf("%dh", m/60)
	case m < 24*60:
		return fmt.Sprintf("%dh %dm", m/60, m%60)
	case m/60%24 == 0:
		return fmt.Sprintf("%dd", m/60/24)
	}
	return fmt.Sprintf("%dd %dh", m/60/24, m/60%24)
}

func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	switch {
	case !t.Before(midnight) && t.Before(midnight.AddDate(0, 0, 1)):
		return t.Format("15:04")
	case !t.Before(midnight.AddDate(0, 0, -6)) && t.Before(midnight.AddDate(0, 0, 7)):
		return t.Format("Mon 15:04")
	case t.Year() == now.Year():
		return t.Format("2 Jan 15:04")
	}
	return t.Format("2 Jan 2006")
}

func accountState(a management.Account, now time.Time) (tone, string) {
	back := func(word string) string {
		if t := a.Health.Until; t != nil && t.After(now) {
			return "back " + clock(*t, now)
		}
		return word
	}
	switch {
	case a.Disabled && a.DisabledUntil != nil:
		return quiet, "off until " + clock(*a.DisabledUntil, now)
	case a.Disabled:
		return quiet, "off"
	case a.Moving != nil:
		return warn, "moving to your home"
	case a.QuotaOnly:
		return quiet, "only shows its limits"
	}
	switch a.Health.State {
	case management.HealthOK, "":
		if a.ActiveRequests > 0 {
			return good, fmt.Sprintf("%d running", a.ActiveRequests)
		}
		return good, "ready"
	case management.HealthExhausted:
		if a.Health.Action == management.ActionAllowPaid {
			return warn, "held: would cost money"
		}
		return warn, back("used up")
	case management.HealthCooling:
		return warn, back("resting")
	case management.HealthNeedsLogin:
		if a.Kind == protocol.CredentialAPIKey {
			return bad, "key refused"
		}
		return bad, "needs sign-in"
	case management.HealthBanned:
		return bad, "closed by provider"
	case management.HealthWaitingForHome:
		return warn, "waiting for home"
	case management.HealthNoProvider:
		return bad, "provider not running"
	}
	return bad, strings.ReplaceAll(a.Health.State, "_", " ")
}

type window struct {
	label    string
	left     int
	resets   time.Time
	seconds  int64
	narrowed bool
}

func accountWindows(a management.Account, now time.Time) (short, long *window) {
	if a.Quota == nil || a.Quota.Quota == nil {
		return nil, nil
	}
	const day = 24 * 60 * 60
	grouped := !slices.ContainsFunc(a.Quota.Quota.Limits, func(l protocol.QuotaLimit) bool {
		_, ok := accountview.LeftPercent(l)
		return ok && !l.Feature && !l.Paid && len(l.Models) == 0
	})
	for _, l := range a.Quota.Quota.Limits {
		left, ok := accountview.LeftPercent(l)
		if !ok || l.Feature || l.Paid || !grouped && len(l.Models) > 0 {
			continue
		}
		w := &window{label: quotaLabel(l), left: left, seconds: l.WindowSeconds, narrowed: grouped}
		if l.ResetsAt > 0 {
			w.resets = time.Unix(l.ResetsAt, 0)
			if !w.resets.After(now) {
				w.left, w.resets = 100, time.Time{}
			}
		}
		slot := &long
		if l.WindowSeconds > 0 && l.WindowSeconds <= day {
			slot = &short
		}
		if *slot == nil || w.left < (*slot).left {
			*slot = w
		}
	}
	return short, long
}

func leftTone(left int) tone {
	switch {
	case left <= 10:
		return bad
	case left <= 30:
		return warn
	}
	return good
}

func meter(left, width int) line {
	if width == 0 {
		return nil
	}
	full := (left*width + 50) / 100
	if left > 0 {
		full = max(full, 1)
	}
	if left < 100 {
		full = min(full, width-1)
	}
	return line{{text: strings.Repeat("━", full), tone: leftTone(left)}, {text: strings.Repeat("─", width-full), tone: quiet}}
}

func windowCell(w *window, bar int, now time.Time) line {
	if w == nil {
		return nil
	}
	l := meter(w.left, bar).with(span{text: fmt.Sprintf(" %3d%%", w.left)})
	if bar == 0 {
		l = toned(leftTone(w.left), fmt.Sprintf("%3d%%", w.left))
	}
	if !w.resets.IsZero() && w.left < 100 {
		l = l.say(quiet, " "+shortSpan(w.resets.Sub(now)))
	}
	return l
}

func windowHead(windows []*window, fallback string, narrow bool) string {
	seconds := int64(-1)
	for _, w := range windows {
		if w == nil {
			continue
		}
		if seconds >= 0 && seconds != w.seconds {
			return fallback
		}
		seconds = w.seconds
	}
	head := map[int64]string{5 * 60 * 60: "5-hour left", 7 * 24 * 60 * 60: "Weekly left", 24 * 60 * 60: "Daily left"}[seconds]
	if head == "" {
		return fallback
	}
	if narrow {
		return head
	}
	return head + " · resets"
}

const chosenMark = "›"

func (o *overview) accountLines(width int, chosen string) []line {
	now := o.at
	bar := 8
	switch {
	case width >= 110:
		bar = 14
	case width < 60:
		bar = 0
	case width < 80:
		bar = 4
	}
	var shorts, longs []*window
	for _, a := range o.accounts {
		s, l := accountWindows(a, now)
		shorts, longs = append(shorts, s), append(longs, l)
	}
	cols := []column{{head: "Accounts", min: 14}, {head: windowHead(shorts, "Short limit left", width < 80), drop: 1}, {head: windowHead(longs, "Long limit left", width < 80), drop: 2}, {head: "Now", min: 13}}
	var rows [][]line
	provider := "\x00"
	for i, a := range o.accounts {
		if a.Extension != provider {
			provider = a.Extension
			rows = append(rows, []line{{swatch(slotOf("provider", provider), "● "), {text: providerTitle(provider), tone: strong}}})
		}
		t, state := accountState(a, now)
		mark, name := "  ", span{text: shownName(a)}
		if a.ID == chosen {
			mark, name.tone = chosenMark+" ", picked
		}
		row := []line{{{text: mark, tone: accent}, name}, windowCell(shorts[i], bar, now), windowCell(longs[i], bar, now), toned(t, state)}
		if shorts[i] == nil && longs[i] == nil {
			why := "not read yet"
			switch {
			case a.Kind == protocol.CredentialAPIKey:
				why = "API key"
			case a.NoQuota != "":
				why = "shows no limits"
			case a.Disabled || t == bad:
				why = ""
			}
			row[1] = toned(quiet, why)
		}
		rows = append(rows, row)
	}
	return fitGrid(cols, rows, width)
}

var sparks = []rune("▁▂▃▄▅▆▇█")

func spark(values []int64) string {
	top := int64(0)
	for _, v := range values {
		top = max(top, v)
	}
	var b strings.Builder
	for _, v := range values {
		if v == 0 {
			b.WriteRune(' ')
			continue
		}
		b.WriteRune(sparks[(v*int64(len(sparks)-1)+top/2)/top])
	}
	return b.String()
}

func shortCount(n int64) string {
	switch {
	case n >= 9_950_000:
		return fmt.Sprintf("%dM", (n+500_000)/1_000_000)
	case n >= 999_500:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 9_950:
		return fmt.Sprintf("%dk", (n+500)/1000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1e3)
	}
	return fmt.Sprint(n)
}

func (o *overview) usageLine() line {
	u := o.usage
	if u == nil {
		return nil
	}
	l := toned(strong, "Last 24 hours  ")
	if u.Requests == 0 {
		return l.say(quiet, "no requests yet")
	}
	var each []int64
	for _, b := range u.Series {
		each = append(each, b.Requests)
	}
	if len(each) > 1 {
		l = l.with(span{text: spark(each) + "  ", tone: accent})
	}
	l = l.with(span{text: countOf(int(u.Requests), "request", "requests")})
	if u.Failure > 0 {
		l = l.say(quiet, " · ").say(bad, fmt.Sprintf("%d failed", u.Failure))
	}
	l = l.say(quiet, " · ").with(span{text: shortCount(u.Tokens.Input+u.Tokens.Output) + " tokens"})
	if u.CostUSD > 0 {
		l = l.say(quiet, " · ").with(span{text: usd(u.CostUSD) + " spent"})
	}
	return l
}

func (o *overview) runningLines(width int) []line {
	if len(o.running) == 0 {
		return []line{toned(strong, "Running now  ").say(quiet, "nothing")}
	}
	cols := []column{{head: fmt.Sprintf("Running now (%d)", len(o.running)), min: 14}, {head: "Account", min: 8}, {head: "For", min: 8, drop: 1}, {head: "Doing", min: 9}, {head: "Time", right: true}}
	var rows [][]line
	for _, q := range o.running {
		state := requestState(q, o.at)
		t := plainTone
		switch {
		case strings.Contains(state, "quiet"):
			t = warn
		case q.Replying:
			t = good
		}
		account := cmpOr(q.AccountName, q.Account)
		if account == "" {
			account = "choosing"
		}
		rows = append(rows, []line{{swatch(slotOf("provider", cmpOr(q.Provider, "?")), "● "), {text: cmpOr(q.Model, q.Endpoint)}},
			text(account), text(cmpOr(o.keys[q.KeyID], q.KeyID)), toned(t, state), text(shortSpan(o.at.Sub(q.StartedAt)))})
	}
	return fitGrid(cols, rows, width)
}

func (o *overview) headLine(url string) line {
	s := o.status
	l := line{{text: "● ", tone: good}, {text: "pluxy is running", tone: strong}}
	if s.SafeMode {
		l = line{{text: "● ", tone: warn}, {text: "pluxy is running in safe mode", tone: strong}}
	}
	facts := []string{cmpOr(url, s.Listen)}
	if !s.StartedAt.IsZero() {
		facts = append(facts, "up "+shortSpan(o.at.Sub(s.StartedAt)))
	}
	if h := o.link; h != nil && h.Home != nil {
		facts = append(facts, "linked to "+h.Home.Name)
	}
	if n := len(o.devices); n > 0 {
		online := 0
		for _, d := range o.devices {
			if d.Online {
				online++
			}
		}
		facts = append(facts, fmt.Sprintf("home of %s, %d online", countOf(n, "computer", "computers"), online))
	}
	return l.say(quiet, "  "+strings.Join(facts, " · "))
}
