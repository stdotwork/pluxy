package usage

import (
	"cmp"
	"math"
	"slices"

	"github.com/stdotwork/pluxy/next/llm"
)

const (
	SourceModelsDev = "models.dev"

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

type Tier struct {
	Above int64 `json:"above_tokens"`
	Rates
}

type Price struct {
	Model  string
	Source string
	Rates
	Tiers []Tier
}

type AppliedPrice struct {
	Model  string `json:"model"`
	Source string `json:"source"`
	Rates
	Above int64 `json:"above_tokens,omitempty"`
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
		if in > tier.Above {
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

func (e *Event) PriceWith(find func(model string) (Price, bool)) {
	if find == nil || e.Account == "" {
		e.Priced(Price{}, false)
		return
	}
	model := cmp.Or(e.UpstreamModel, e.Model)
	p, ok := find(model)
	if !ok && e.ServedModel != "" && e.ServedModel != model {
		p, ok = find(e.ServedModel)
	}
	e.Priced(p, ok)
}

func (e *Event) Priced(p Price, found bool) {
	e.CostUSD, e.Price, e.CostMissing = nil, nil, ""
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
	e.CostUSD, e.Price = &usd, &applied
}

func (e *Event) Subscription() bool {
	return e.AccountKind == KindSubscription
}

func FirstOutput(eventType string) bool {
	switch eventType {
	case llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta, llm.EventMedia, llm.EventCandidate:
		return true
	}
	return false
}
