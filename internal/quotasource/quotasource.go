// https://github.com/pingdotgg/t3code, docs/user/usage.md
package quotasource

import (
	"cmp"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
)

const Version = 1

const (
	maxText    = 200
	maxWindows = 32
	MaxBytes   = 1 << 20
)

const (
	KindSession = "session"
	KindWeekly  = "weekly"
	KindMonthly = "monthly"
	KindOther   = "other"
)

type Reply struct {
	Version  int       `json:"version"`
	Today    *Usage    `json:"today,omitempty"`
	Accounts []Account `json:"accounts"`
}

type Usage struct {
	Date     string `json:"date"`
	Enabled  bool   `json:"enabled"`
	Requests int64  `json:"requests"`
	Failed   int64  `json:"failed"`
	Tokens   int64  `json:"tokens"`
}

type Account struct {
	Provider  string    `json:"provider,omitempty"`
	FetchedAt time.Time `json:"fetchedAt,omitzero"`
	ID        string    `json:"id"`
	Label     string    `json:"label"`
	Windows   []Window  `json:"windows"`
}

type Window struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Label       string  `json:"label"`
	UsedPercent float64 `json:"usedPercent"`
	ResetsAt    string  `json:"resetsAt,omitempty"`
}

func Empty() Reply { return Reply{Version: Version, Accounts: []Account{}} }

func Build(views []management.Account, title func(extension string) string, now time.Time) Reply {
	return Snapshot(views, title, now, false)
}

func Snapshot(views []management.Account, title func(string) string, now time.Time, details bool) Reply {
	reply := Empty()
	for _, a := range views {
		if a.Disabled || a.Quota == nil || a.Quota.Quota == nil {
			continue
		}
		id := text(cmp.Or(a.PublicID, a.ID))
		if id == "" {
			continue
		}
		windows := accountWindows(a.Quota.Quota.Limits, now)
		if len(windows) == 0 {
			continue
		}
		account := Account{ID: id, Label: accountLabel(a, title), Windows: windows}
		if details {
			account.Provider = text(a.Extension)
			account.FetchedAt = a.Quota.FetchedAt.UTC()
		}
		reply.Accounts = append(reply.Accounts, account)
	}
	slices.SortStableFunc(reply.Accounts, func(x, y Account) int {
		return cmp.Or(strings.Compare(x.Label, y.Label), strings.Compare(x.ID, y.ID))
	})
	size := len(`{"version":1,"accounts":[]}`)
	if details {
		size += 256
	}
	for i, a := range reply.Accounts {
		b, _ := json.Marshal(a)
		if size += len(b) + 1; size > MaxBytes {
			reply.Accounts = reply.Accounts[:i]
			break
		}
	}
	return reply
}

func accountLabel(a management.Account, title func(string) string) string {
	provider := a.Extension
	if title != nil && a.Extension != "" {
		provider = cmp.Or(text(title(a.Extension)), a.Extension)
	}
	name := cmp.Or(text(a.Label), text(a.Name), text(cmp.Or(a.PublicID, a.ID)))
	label := name
	if provider = text(provider); provider != "" {
		label = provider + " · " + name
	}
	if plan := text(a.Quota.Quota.Plan); plan != "" {
		label += " (" + plan + ")"
	}
	return text(label)
}

func accountWindows(limits []llm.QuotaLimit, now time.Time) []Window {
	windows := []Window{}
	seen := map[string]bool{}
	for _, l := range limits {
		id := text(l.ID)
		if id == "" || seen[id] || l.Unlimited || len(windows) == maxWindows {
			continue
		}
		used, ok := usedPercent(l)
		if !ok {
			continue
		}
		seen[id] = true
		w := Window{ID: id, Kind: Kind(l.WindowSeconds), Label: cmp.Or(text(l.Label), id), UsedPercent: used}
		switch {
		case l.ResetsAt > now.Unix():
			w.ResetsAt = time.Unix(l.ResetsAt, 0).UTC().Format(time.RFC3339)
		case l.ResetsAt > 0:
			w.UsedPercent = 0
		}
		windows = append(windows, w)
	}
	return windows
}

func usedPercent(l llm.QuotaLimit) (float64, bool) {
	var pct float64
	switch {
	case l.UsedPercent != nil && finite(*l.UsedPercent):
		pct = *l.UsedPercent
	case l.Used != nil && l.Limit != nil && finite(*l.Used) && finite(*l.Limit) && *l.Limit > 0:
		pct = *l.Used / *l.Limit * 100
	case l.Remaining != nil && l.Limit != nil && finite(*l.Remaining) && finite(*l.Limit) && *l.Limit > 0:
		pct = (*l.Limit - *l.Remaining) / *l.Limit * 100
	default:
		return 0, false
	}
	return math.Round(math.Min(100, math.Max(0, pct))*10) / 10, true
}

func Kind(windowSeconds int64) string {
	const day = 24 * 60 * 60
	switch {
	case windowSeconds <= 0:
		return KindOther
	case windowSeconds <= day:
		return KindSession
	case windowSeconds >= 6*day && windowSeconds <= 8*day:
		return KindWeekly
	case windowSeconds >= 28*day && windowSeconds <= 31*day:
		return KindMonthly
	}
	return KindOther
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

func text(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, ""))
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxText {
		s = strings.TrimSpace(string([]rune(s)[:maxText-1])) + "…"
	}
	return s
}
