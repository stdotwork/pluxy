package core

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"math"
	"slices"
	"time"

	"github.com/stdotwork/pluxy/internal/link"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/llm"
)

type spendHold struct {
	ID      string    `json:"id"`
	Device  string    `json:"device,omitempty"`
	Account string    `json:"account,omitempty"`
	Key     string    `json:"key,omitempty"`
	USD     float64   `json:"usd"`
	Start   time.Time `json:"start"`
}

func (s *spending) held(r spendRule, now time.Time) float64 {
	start, _ := spendPeriod(now, r.Period)
	var sum float64
	for _, h := range s.saved.Holds {
		if !h.Start.Before(start) && (r.By == "account" && r.ID == h.Account || r.By == "key" && r.ID == h.Key) {
			sum += h.USD
		}
	}
	return math.Round(sum*1e9) / 1e9
}

func (s *spending) drop(device, id string) bool {
	if id == "" {
		return false
	}
	n := len(s.saved.Holds)
	s.saved.Holds = slices.DeleteFunc(s.saved.Holds, func(h spendHold) bool { return h.ID == id && h.Device == device })
	return n != len(s.saved.Holds)
}

func (c *Core) holdSpend(device string, q link.SpendRequest) bool {
	return c.holdSpendForKeys(device, q, []string{q.Key})
}

func (c *Core) holdSpendForKeys(device string, q link.SpendRequest, keys []string) bool {
	s := &c.spending
	s.mu.Lock()
	defer s.mu.Unlock()
	if q.Cancel {
		if s.drop(device, q.ID) {
			s.broken = s.write(s.saved) != nil
		}
		return true
	}
	if q.USD < 0 || math.IsNaN(q.USD) || math.IsInf(q.USD, 0) || q.USD > 1e6 || len(q.Account) > 512 || slices.ContainsFunc(keys, func(id string) bool { return len(id) > 256 }) {
		return false
	}
	now := time.Now()
	matched := false
	for _, r := range s.saved.Limits {
		if r.Action != "stop" || r.By == "key" && !slices.Contains(keys, r.ID) || r.By == "account" && r.ID != q.Account {
			continue
		}
		matched = true
		if !c.Config().Usage.On() || s.broken {
			return false
		}
		spent := r.Spent
		if !now.Before(r.Reset) {
			spent = 0
		}
		if spent >= r.USD || math.Round((spent+s.held(r, now)+q.USD)*1e9) > math.Round(r.USD*1e9) {
			return false
		}
	}
	if !matched {
		return true
	}
	if slices.ContainsFunc(s.saved.Holds, func(h spendHold) bool { return h.Device == device && h.ID == q.ID }) {
		return false
	}
	start, _ := spendPeriod(now, "month")
	s.saved.Holds = slices.DeleteFunc(s.saved.Holds, func(h spendHold) bool { return h.Start.Before(start) })
	hold := spendHold{ID: q.ID, Device: device, Account: q.Account, USD: q.USD, Start: now.UTC()}
	if len(keys) == 0 {
		keys = []string{""}
	}
	for _, key := range keys {
		hold.Key = key
		s.saved.Holds = append(s.saved.Holds, hold)
		hold.Account = ""
	}
	if s.write(s.saved) != nil {
		s.drop(device, q.ID)
		return false
	}
	return true
}

func (c *Core) reserveSpend(ctx context.Context, a *route.Account, keys []string, req llm.Request) (string, func(), string) {
	s := &c.spending
	s.mu.RLock()
	if len(s.saved.Limits) == 0 && len(s.home) == 0 {
		s.mu.RUnlock()
		return "", nil, ""
	}
	origin, ok := server.RequestLink(ctx)
	if !ok {
		origin = c.LinkGeneration()
	}
	local, remote := false, false
	var ownKeys []string
	homeKey := ""
	homeAccount := ""
	if a.Lent {
		homeAccount = cmp.Or(a.HomeID, a.ID)
	}
	for _, r := range s.saved.Limits {
		if r.Action != "stop" {
			continue
		}
		if r.By == "account" && r.ID == a.ID {
			local = true
		}
		if r.By == "key" && slices.Contains(keys, r.ID) && !slices.Contains(ownKeys, r.ID) {
			ownKeys = append(ownKeys, r.ID)
			local = true
		}
	}
	for _, r := range s.home {
		if r.By == "account" && r.ID == homeAccount {
			remote = true
		}
		if r.By == "key" && slices.Contains(keys, r.ID) {
			homeKey = r.ID
			remote = true
		}
	}
	s.mu.RUnlock()
	if !local && !remote || !costsPerUse(*a) && !c.state.PaidExtra(a, req.Model, time.Now()) {
		return "", nil, ""
	}
	if !c.Config().Usage.On() {
		return "", nil, "A spend limit needs usage recording. Turn it on in History & logs."
	}
	usd, ok := c.estimateSpend(a, req)
	if !ok {
		return "", nil, "A spend limit requires a known price for this model and service tier. Check prices in Usage."
	}
	id := rand.Text()
	cancel := func() {
		q := link.SpendRequest{ID: id, Cancel: true}
		if local {
			c.holdSpend("", q)
		}
		if remote {
			c.node.ReserveSpend(c.bgCtx, origin, q)
		}
	}
	if local && !c.holdSpendForKeys("", link.SpendRequest{ID: id, Account: a.ID, USD: usd}, ownKeys) {
		return "", nil, "The estimated cost exceeds the spend limit after pending requests. Check Usage."
	}
	if remote && !c.node.ReserveSpend(ctx, origin, link.SpendRequest{ID: id, Account: homeAccount, Key: homeKey, USD: usd}) {
		cancel()
		return "", nil, "The home could not reserve this request under its spend limit. Check Usage and the link."
	}
	return id, cancel, ""
}

func (c *Core) estimateSpend(a *route.Account, req llm.Request) (float64, bool) {
	s, release := c.acquire()
	defer release()
	p, ok := usage.EnteredPrice(s.Config.Models.Prices, req.Model)
	if !ok {
		p, ok = s.Price(a.Extension, a.Settings, req.Model)
	}
	if !ok {
		return 0, false
	}
	factor, ok := p.Factor(req.Options.ServiceTier)
	if !ok {
		return 0, false
	}
	input := 0
	if req.Native != nil {
		input = len(req.Native.Body)
	}
	if input == 0 {
		b, err := json.Marshal(req)
		if err != nil {
			return 0, false
		}
		input = len(b)
	}
	output := 4096
	if v := req.Options.MaxOutputTokens; v != nil && *v > 0 {
		output = *v
	}
	n := max(1, req.Options.CandidateCount)
	if output > math.MaxInt/n {
		return 0, false
	}
	in, out := int64(input), int64(output*n)
	base, applied, _ := p.Cost(usage.Tokens{Input: &in, Output: &out})
	for _, x := range []*float64{applied.CacheWrite, applied.CacheWrite1h, applied.CacheRead} {
		if x != nil && *x > applied.Input {
			base += float64(in) * (*x - applied.Input) / 1e6
			applied.Input = *x
		}
	}
	if applied.Reasoning != nil && *applied.Reasoning > applied.Output {
		base += float64(out) * (*applied.Reasoning - applied.Output) / 1e6
	}
	tools := 0.0
	for _, tool := range req.Tools {
		if tool.Type == llm.ToolWebSearch {
			calls := 1
			if tool.WebSearch != nil && tool.WebSearch.MaxUses != nil {
				calls = max(1, *tool.WebSearch.MaxUses)
			}
			switch p.Provider {
			case "openai", "anthropic":
				tools += .01 * float64(calls)
			case "xai":
				tools += .005 * float64(calls)
			default:
				return 0, false
			}
		}
		if tool.Type == llm.ToolCodeExecution {
			if p.Provider != "xai" {
				return 0, false
			}
			tools += .005
		}
	}
	if p.Provider == "openai" && p.Model == "gpt-audio" {
		base = max(base, (float64(in)*32+float64(out)*64)/1e6)
	}
	if p.Provider == "openai" && p.Model == "gpt-image-1" {
		base = max(base, (float64(in)*10+float64(out)*40)/1e6)
	}
	return math.Ceil((base*factor+tools)*1e9) / 1e9, true
}
