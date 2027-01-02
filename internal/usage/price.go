package usage

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const (
	SourceModelsDev = "models.dev"
	SourceConfig    = "config"
	SourceUpstream  = "upstream"
	SourceEstimated = "estimated"

	MaxRate        = 1e6
	MaxReportedUSD = 1e6

	KindSubscription = "oauth"

	MissingPrice  = "no_price"
	MissingTokens = "no_tokens"
)

type Rates struct {
	Input        float64  `json:"input"`
	Output       float64  `json:"output"`
	CacheRead    *float64 `json:"cache_read,omitempty"`
	CacheWrite   *float64 `json:"cache_write,omitempty"`
	CacheWrite1h *float64 `json:"cache_write_1h,omitempty"`
	Reasoning    *float64 `json:"reasoning,omitempty"`
}

func (r Rates) Charges() bool {
	for _, v := range []*float64{&r.Input, &r.Output, r.CacheRead, r.CacheWrite, r.CacheWrite1h, r.Reasoning} {
		if v != nil && *v > 0 {
			return true
		}
	}
	return false
}

func (r Rates) Check() error {
	for _, f := range []struct {
		name string
		v    *float64
	}{{"input", &r.Input}, {"output", &r.Output}, {"cache_read", r.CacheRead}, {"cache_write", r.CacheWrite},
		{"cache_write_1h", r.CacheWrite1h}, {"reasoning", r.Reasoning}} {
		if f.v != nil && (math.IsNaN(*f.v) || *f.v < 0 || *f.v > MaxRate) {
			return fmt.Errorf("%s must be between 0 and %g US dollars per million tokens", f.name, MaxRate)
		}
	}
	return nil
}

const MaxPrices = 1000

func PriceKey(model string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "models/")
}

func EnteredPrice(prices map[string]Rates, model string) (Price, bool) {
	key := PriceKey(model)
	if key == "" {
		return Price{}, false
	}
	for name, r := range prices {
		if PriceKey(name) == key {
			return Price{Model: key, Source: SourceConfig, Rates: r}, true
		}
	}
	return Price{}, false
}

func CheckPriceFields(doc []byte) error {
	var top struct {
		Models struct {
			Prices json.RawMessage `json:"prices"`
		} `json:"models"`
	}
	if json.Unmarshal(doc, &top) != nil {
		return nil
	}
	return CheckPriceEntries(top.Models.Prices)
}

func CheckPriceEntries(raw json.RawMessage) error {
	var entries map[string]map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return nil
	}
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		for _, field := range []string{"input", "output"} {
			if v, ok := entries[name][field]; !ok || string(v) == "null" {
				return fmt.Errorf("models.prices[%q] needs %s", name, field)
			}
		}
	}
	return nil
}

func CheckPrices(prices map[string]Rates) error {
	if len(prices) > MaxPrices {
		return fmt.Errorf("models.prices holds at most %d models", MaxPrices)
	}
	seen := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(prices)) {
		key := PriceKey(name)
		if key == "" {
			return errors.New("models.prices has a model with no name")
		}
		if other, dup := seen[key]; dup {
			return fmt.Errorf("models.prices names %q twice (%q and %q)", key, other, name)
		}
		seen[key] = name
		if err := prices[name].Check(); err != nil {
			return fmt.Errorf("models.prices[%q]: %w", name, err)
		}
	}
	return nil
}

type Tier struct {
	Above int64 `json:"above_tokens"`
	Rates
}

type Price struct {
	Provider string
	Model    string
	Source   string
	Rates
	Tiers []Tier
}

type AppliedPrice struct {
	Model  string `json:"model"`
	Source string `json:"source"`
	Rates
	Above      int64   `json:"above_tokens,omitempty"`
	Multiplier float64 `json:"multiplier,omitempty"`
	ToolsUSD   float64 `json:"tools_usd,omitempty"`
	MediaUSD   float64 `json:"media_usd,omitempty"`
}

func (p Price) Cost(t Tokens) (float64, AppliedPrice, bool) {
	if t.Input == nil && t.Output == nil {
		return 0, AppliedPrice{}, false
	}
	in, cached, written := deref(t.Input), deref(t.Cached), deref(t.CacheWrite)
	hour := min(max(deref(t.CacheWrite1h), 0), written)
	out := deref(t.Output)
	reasoning := min(deref(t.Reasoning), out)
	applied := AppliedPrice{Model: p.Model, Source: p.Source, Rates: p.Rates}
	tiers := slices.SortedFunc(slices.Values(p.Tiers), func(a, b Tier) int { return cmp.Compare(a.Above, b.Above) })
	for _, tier := range tiers {
		if in > tier.Above || p.Provider == "xai" && in == tier.Above {
			applied.Rates, applied.Above = tier.Rates, tier.Above
		}
	}
	r := applied.Rates
	perMillion := float64(max(in-cached-written, 0))*r.Input +
		float64(cached)*rateOr(r.CacheRead, r.Input) +
		float64(written-hour)*rateOr(r.CacheWrite, r.Input) +
		float64(hour)*rateOr(r.CacheWrite1h, rateOr(r.CacheWrite, r.Input))
	if r.Reasoning != nil {
		perMillion += float64(out-reasoning)*r.Output + float64(reasoning)*(*r.Reasoning)
	} else {
		perMillion += float64(out) * r.Output
	}
	return roundUSD(perMillion / 1e6), applied, true
}

func rateOr(rate *float64, fallback float64) float64 {
	if rate == nil {
		return fallback
	}
	return *rate
}

func roundUSD(v float64) float64 {
	return math.Round(v*1e9) / 1e9
}

func ReportedCost(u *llm.Usage) *float64 {
	if u == nil || u.CostUSD == nil || math.IsNaN(*u.CostUSD) || *u.CostUSD < 0 || *u.CostUSD > MaxReportedUSD {
		return nil
	}
	usd := roundUSD(*u.CostUSD)
	return &usd
}

func (e *Event) PriceWith(find func(model string) (Price, bool), entered map[string]Rates) {
	e.CostReason = ""
	if e.Account == "" {
		e.Priced(Price{}, false)
		return
	}
	if e.Reported != nil {
		e.CostUSD, e.Price, e.CostMissing, e.CostSource = e.Reported, nil, "", SourceUpstream
		return
	}
	model := cmp.Or(e.UpstreamModel, e.Model)
	for _, name := range []string{model, e.ServedModel, e.Model} {
		if p, ok := EnteredPrice(entered, name); ok {
			e.Priced(p, true)
			return
		}
	}
	if find == nil {
		e.Priced(Price{}, false)
		return
	}
	p, ok := find(model)
	if !ok && e.ServedModel != "" && e.ServedModel != model {
		p, ok = find(e.ServedModel)
	}
	e.Priced(p, ok)
}

func (e *Event) Priced(p Price, found bool) {
	e.CostUSD, e.Price, e.CostMissing, e.CostSource = nil, nil, "", ""
	if e.Account == "" {
		return
	}
	if e.Tokens.Input == nil && e.Tokens.Output == nil {
		e.CostMissing = MissingTokens
		return
	}
	if !found {
		e.CostMissing = MissingPrice
		return
	}
	usd, applied, _ := p.Cost(e.Tokens)
	usd, why := e.vendorCost(p, usd, &applied)
	if why != "" {
		e.CostMissing, e.CostReason = MissingPrice, why
		return
	}
	e.CostUSD, e.Price = &usd, &applied
}

func (e *Event) Subscription() bool {
	return e.AccountKind == KindSubscription && !e.PaidExtra
}

func FirstOutput(eventType string) bool {
	switch eventType {
	case llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta, llm.EventMedia, llm.EventCandidate:
		return true
	}
	return false
}
