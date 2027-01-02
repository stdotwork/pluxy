package core

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"net/http"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/manage/respond"
	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type spendLimit struct {
	By     string  `json:"by"`
	ID     string  `json:"id"`
	Period string  `json:"period"`
	USD    float64 `json:"usd"`
	Action string  `json:"action"`
}

func (l spendLimit) key() [3]string { return [3]string{l.By, l.ID, l.Period} }

type spendStop struct {
	By    string    `json:"by"`
	ID    string    `json:"id"`
	Reset time.Time `json:"reset"`
}

type spendRule struct {
	Reserved float64 `json:"reserved,omitempty"`
	through  uint64
	spendLimit
	Spent float64   `json:"spent"`
	Reset time.Time `json:"reset"`
}

type spendSettings struct {
	Holds    []spendHold `json:"holds,omitempty"`
	Revision uint64      `json:"revision"`
	Limits   []spendRule `json:"limits"`
}

type spending struct {
	mu     sync.RWMutex
	path   string
	saved  spendSettings
	home   []spendStop
	broken bool
}

func spendPeriod(now time.Time, period string) (time.Time, time.Time) {
	day := now.UTC().Truncate(24 * time.Hour)
	if period == "month" {
		first := day.AddDate(0, 0, 1-day.Day())
		return first, first.AddDate(0, 1, 0)
	}
	return day, day.AddDate(0, 0, 1)
}

func (s *spending) open(dir string) error {
	s.path = filepath.Join(dir, "spending.json")
	b, err := private.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		s.saved.Limits = []spendRule{}
		return nil
	}
	if err != nil || json.Unmarshal(b, &s.saved) != nil {
		return errors.New("could not read spend limits from spending.json")
	}
	return nil
}

func (s *spending) write(next spendSettings) error {
	b, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return private.WritePath(s.path, b, private.WriteOptions{Mode: private.FileMode})
}

func (r spendRule) reached(now time.Time) bool { return now.Before(r.Reset) && r.Spent >= r.USD }

func (c *Core) noteSpending(e usage.Event) {
	if e.SpendID == "" && (e.Subscription() || e.CostUSD == nil || *e.CostUSD <= 0) {
		return
	}
	s := &c.spending
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if e.SpendID != "" && !e.Failed && !e.Subscription() && e.CostUSD == nil {
		return
	}
	changed, crossed := s.drop(e.Device, e.SpendID), false
	if e.Subscription() || e.CostUSD == nil || *e.CostUSD <= 0 {
		if changed {
			s.broken = s.write(s.saved) != nil
		}
		return
	}
	for i := range s.saved.Limits {
		r := &s.saved.Limits[i]
		if e.Seq <= r.through || r.By == "account" && r.ID != e.Account {
			continue
		}
		if r.By == "key" && r.ID != e.KeyID && (e.HomeKey == nil || e.HomeKey.ID != r.ID) {
			continue
		}
		start, reset := spendPeriod(now, r.Period)
		if e.Timestamp.Before(start) || !e.Timestamp.Before(reset) {
			continue
		}
		if !r.Reset.Equal(reset) {
			r.Reset, r.Spent = reset, 0
		}
		already := r.reached(now)
		r.Spent = math.Round((r.Spent+*e.CostUSD)*1e9) / 1e9
		changed = true
		if !already && r.reached(now) {
			crossed = true
		}
	}
	if changed {
		s.broken = s.write(s.saved) != nil
		if crossed || s.broken {
			c.lender.poke()
		}
	}
}

func (c *Core) spendBlocked(a *route.Account, keys []string, now time.Time) bool {
	s := &c.spending
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.saved.Limits)+len(s.home) == 0 || !costsPerUse(*a) {
		return false
	}
	for _, r := range s.saved.Limits {
		if r.Action != "stop" || (r.By == "account" && r.ID != a.ID) || (r.By == "key" && !slices.Contains(keys, r.ID)) {
			continue
		}
		if r.reached(now) || !c.Config().Usage.On() || s.broken {
			return true
		}
	}
	for _, r := range s.home {
		if !now.Before(r.Reset) {
			continue
		}
		if r.By == "key" && slices.Contains(keys, r.ID) || r.By == "account" && a.Lent && cmp.Or(a.HomeID, a.ID) == r.ID {
			return true
		}
	}
	return false
}

func (s *spending) shared() []spendStop {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []spendStop
	for _, r := range s.saved.Limits {
		if r.Action == "stop" {
			guard := spendStop{By: r.By, ID: r.ID}
			if r.reached(time.Now()) || s.broken {
				guard.Reset = r.Reset
			}
			out = append(out, guard)
		}
	}
	return out
}

func (s *spending) conditions(out map[string]string, now time.Time) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, r := range s.saved.Limits {
		if !r.reached(now) {
			continue
		}
		action := "Requests can continue."
		if r.Action == "stop" {
			action = "Paid requests are stopped."
		}
		id := fmt.Sprintf("limit/%s/%s/%s/%d", r.By, r.ID, r.Period, r.Reset.Unix())
		period := "daily"
		if r.Period == "month" {
			period = "monthly"
		}
		target := "An API account"
		if r.By == "key" {
			target = "A client key"
		}
		out[id] = fmt.Sprintf("%s reached its %s spend limit of $%.2f. %s See Usage.", target, period, r.USD, action)
	}
	if s.broken {
		out["spend-storage"] = "Could not save spending totals. Paid requests with stop limits are paused."
	}
}

func (s *spending) limitIndex(revision uint64) map[[3]string]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if revision != s.saved.Revision {
		return nil
	}
	index := make(map[[3]string]int, len(s.saved.Limits))
	for i, rule := range s.saved.Limits {
		index[rule.key()] = i
	}
	return index
}

func (c *Core) handleSpending(m *server.Management) {
	s := &c.spending
	reply := func() spendSettings {
		out := spendSettings{Revision: s.saved.Revision, Limits: slices.Clone(s.saved.Limits)}
		now := time.Now()
		for i, rule := range out.Limits {
			out.Limits[i].Reserved = s.held(rule, now)
			if !now.Before(rule.Reset) {
				_, out.Limits[i].Reset = spendPeriod(now, rule.Period)
				out.Limits[i].Spent = 0
			}
		}
		return out
	}
	m.Handle("GET /spending", func(w http.ResponseWriter, r *http.Request) {
		s.mu.RLock()
		out := reply()
		s.mu.RUnlock()
		respond.JSON(w, 200, out)
	})
	m.Handle("PUT /spending", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Revision uint64       `json:"revision"`
			Limits   []spendLimit `json:"limits"`
		}
		if !respond.ReadStrict(w, r, &req) {
			return
		}
		if len(req.Limits) > 100 {
			respond.Error(w, 400, "invalid_request", "Keep at most 100 spend limits.")
			return
		}
		seen := map[[3]string]bool{}
		for _, l := range req.Limits {
			id := l.key()
			if seen[id] || l.ID == "" || l.By != "account" && l.By != "key" || l.Period != "day" && l.Period != "month" || l.Action != "warn" && l.Action != "stop" || l.USD < 0.01 || l.USD > 1e6 {
				respond.Error(w, 400, "invalid_request", "Choose one daily and one monthly limit per key or account, from $0.01 to $1,000,000.")
				return
			}
			seen[id] = true
		}
		conflict := func() {
			respond.Error(w, 409, "conflict", "Spend limits changed. Refresh Usage and try again.")
		}
		existing := s.limitIndex(req.Revision)
		if existing == nil {
			conflict()
			return
		}
		for _, l := range req.Limits {
			if _, ok := existing[l.key()]; ok {
				continue
			}
			valid := false
			if l.By == "account" {
				a, ok := m.View(l.ID)
				valid = ok && (a.Kind == protocol.CredentialAPIKey || a.Kind == "service_account" || a.SpendPaidUsage)
			} else {
				_, _, valid = c.Config().CallerWithKey(l.ID)
			}
			if !valid || !c.Config().Usage.On() {
				respond.Error(w, 400, "invalid_request", "Choose an API account or client key and turn on usage recording.")
				return
			}
		}

		s.mu.Lock()
		if req.Revision != s.saved.Revision {
			s.mu.Unlock()
			conflict()
			return
		}
		next := spendSettings{Holds: s.saved.Holds, Revision: req.Revision + 1, Limits: []spendRule{}}
		now := time.Now()
		summaries := map[string]usage.Snapshot{}
		for _, l := range req.Limits {
			start, reset := spendPeriod(now, l.Period)
			rule := spendRule{spendLimit: l, Reset: reset}
			if i, ok := existing[l.key()]; ok {
				old := s.saved.Limits[i]
				if old.Reset.Equal(reset) {
					rule.Spent = old.Spent
					rule.through = old.through
				}
			} else {
				sum, ok := summaries[l.Period]
				if !ok {
					sum = c.usage.Snapshot(usage.Filter{Since: start, Until: reset}, time.Hour, 0, usage.Detail{})
					summaries[l.Period] = sum
				}
				rule.through = sum.Through
				groups := sum.Accounts
				if l.By == "key" {
					groups = sum.Keys
				}
				for _, g := range groups {
					if g.Name == l.ID {
						rule.Spent = g.CostUSD
						break
					}
				}
			}
			next.Limits = append(next.Limits, rule)
		}
		if s.write(next) != nil {
			s.mu.Unlock()
			respond.Error(w, 500, "internal", "Could not save spend limits.")
			return
		}
		s.saved = next
		s.broken = false
		out := reply()
		s.mu.Unlock()
		c.lender.poke()
		respond.JSON(w, 200, out)
	})
}
