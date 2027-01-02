package usage

import (
	"cmp"
	"slices"
	"time"
)

func (d Dimension) Known() bool { return slices.Contains(dimensions[:], d) }

type flowKey struct{ device, key, provider string }

type detailState struct {
	sharedSpend map[string]float64
	by          int
	series      map[string]map[int]*Bucket
	flows       map[flowKey]*Flow
	zone        *time.Location
	clock       *[7][24]Bucket
}

func newDetailState(d Detail) detailState {
	state := detailState{by: slices.Index(dimensions[:], d.Split)}
	if state.by >= 0 {
		state.series = map[string]map[int]*Bucket{}
	}
	if d.Clock {
		state.zone, state.clock = cmp.Or(d.Zone, time.UTC), &[7][24]Bucket{}
	}
	if d.spending {
		state.sharedSpend = map[string]float64{}
	}
	if d.Flows {
		state.flows = map[flowKey]*Flow{}
	}
	return state
}

func (d *detailState) addSplit(names [5]string, at int, part Bucket) {
	if d.series == nil || names[d.by] == "" {
		return
	}
	name := names[d.by]
	series := d.series[name]
	if series == nil {
		series = map[int]*Bucket{}
		d.series[name] = series
	}
	b := series[at]
	if b == nil {
		b = &Bucket{}
		series[at] = b
	}
	b.add(part)
}

func (d *detailState) addFlow(names [5]string, part Bucket) {
	if d.flows == nil {
		return
	}
	k := flowKey{device: names[4], key: names[3], provider: names[1]}
	flow := d.flows[k]
	if flow == nil {
		flow = &Flow{Device: k.device, Key: k.key, Provider: k.provider}
		d.flows[k] = flow
	}
	flow.Requests += part.Requests
	flow.Failure += part.Failure
	flow.Tokens += part.Tokens
}

func (d *detailState) clockAt(at time.Time) *Bucket {
	if d.clock == nil {
		return nil
	}
	at = at.Truncate(time.Hour).In(d.zone)
	return &d.clock[at.Weekday()][at.Hour()]
}

func (d *detailState) clockList() []ClockHour {
	if d.clock == nil {
		return nil
	}
	out := []ClockHour{}
	for day := range d.clock {
		for hour, b := range d.clock[day] {
			if b.Requests > 0 {
				out = append(out, ClockHour{Weekday: day, Hour: hour, Requests: b.Requests, Failure: b.Failure, Tokens: b.Tokens,
					CostUSD: roundUSD(b.CostUSD), SubscriptionCostUSD: roundUSD(b.SubscriptionCostUSD),
					Unpriced: b.Unpriced, UnpricedSubscription: b.UnpricedSubscription})
			}
		}
	}
	return out
}

func (d *detailState) split(groups [5][]Group, starts []Bucket) []SplitSeries {
	if d.series == nil {
		return nil
	}
	out := make([]SplitSeries, 0, min(len(groups[d.by]), maxSplit))
	for _, g := range groups[d.by] {
		if len(out) == maxSplit {
			break
		}
		series := d.series[g.Name]
		s := SplitSeries{Name: g.Name, Label: g.Label, Provider: g.Provider, Series: make([]Bucket, 0, len(series))}
		for at := range starts {
			if b := series[at]; b != nil {
				b.Start = starts[at].Start
				b.CostUSD, b.SubscriptionCostUSD = roundUSD(b.CostUSD), roundUSD(b.SubscriptionCostUSD)
				s.Series = append(s.Series, *b)
			}
		}
		out = append(out, s)
	}
	return out
}

func (d *detailState) flowList() []Flow {
	if d.flows == nil {
		return nil
	}
	out := make([]Flow, 0, len(d.flows))
	for _, f := range d.flows {
		out = append(out, *f)
	}
	slices.SortFunc(out, func(a, b Flow) int {
		return cmp.Or(cmp.Compare(b.Requests, a.Requests), cmp.Compare(a.Device, b.Device), cmp.Compare(a.Key, b.Key), cmp.Compare(a.Provider, b.Provider))
	})
	return out
}

func (b *Bucket) add(part Bucket) {
	b.Requests += part.Requests
	b.Failure += part.Failure
	b.Tokens += part.Tokens
	b.CostUSD += part.CostUSD
	b.SubscriptionCostUSD += part.SubscriptionCostUSD
	b.Unpriced += part.Unpriced
	b.UnpricedSubscription += part.UnpricedSubscription
}

func (r *summaryRow) bucket() Bucket {
	b := Bucket{Requests: r.Requests, Tokens: r.Total, CostUSD: r.CostUSD, SubscriptionCostUSD: r.SubscriptionCostUSD,
		Unpriced: r.Unpriced, UnpricedSubscription: r.UnpricedSubscription}
	if r.Failed {
		b.Failure = r.Requests
	}
	return b
}

func (e *Event) bucket() Bucket {
	b := Bucket{Requests: 1, Tokens: deref(e.Tokens.Total)}
	if e.Failed {
		b.Failure = 1
	}
	if e.CostMissing == MissingPrice {
		b.Unpriced = 1
		if e.Subscription() {
			b.UnpricedSubscription = 1
		}
	}
	if e.CostUSD == nil {
		return b
	}
	if e.Subscription() {
		b.SubscriptionCostUSD = *e.CostUSD
	} else {
		b.CostUSD = *e.CostUSD
	}
	return b
}
