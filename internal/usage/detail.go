package usage

import (
	"cmp"
	"slices"
	"time"
)

func (d Dimension) Known() bool { return slices.Contains(dimensions[:], d) }

type flowKey struct{ device, key, provider string }

type detailState struct {
	by     int
	series map[string]map[int]*Bucket
	flows  map[flowKey]*Flow
	zone   *time.Location
	clock  *[7][24]Bucket
}

func newDetailState(d Detail) detailState {
	state := detailState{by: slices.Index(dimensions[:], d.Split)}
	if state.by >= 0 {
		state.series = map[string]map[int]*Bucket{}
	}
	if d.Clock {
		state.zone, state.clock = cmp.Or(d.Zone, time.UTC), &[7][24]Bucket{}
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
	if d.series[name] == nil {
		d.series[name] = map[int]*Bucket{}
	}
	if d.series[name][at] == nil {
		d.series[name][at] = &Bucket{}
	}
	d.series[name][at].add(part)
}

func (d *detailState) addFlow(names [5]string, part Bucket) {
	if d.flows == nil {
		return
	}
	k := flowKey{device: names[4], key: names[3], provider: names[1]}
	if d.flows[k] == nil {
		d.flows[k] = &Flow{Device: k.device, Key: k.key, Provider: k.provider}
	}
	d.flows[k].Requests += part.Requests
	d.flows[k].Failure += part.Failure
	d.flows[k].Tokens += part.Tokens
}

func (d *detailState) addClock(at time.Time, part Bucket) {
	if d.clock != nil {
		at = at.In(d.zone)
		d.clock[at.Weekday()][at.Hour()].add(part)
	}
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
					CostUSD: roundUSD(b.CostUSD), SubscriptionCostUSD: roundUSD(b.SubscriptionCostUSD)})
			}
		}
	}
	return out
}

func (d *detailState) split(groups [5][]Group, starts []Bucket) []SplitSeries {
	if d.series == nil {
		return nil
	}
	out := []SplitSeries{}
	for _, g := range groups[d.by] {
		if len(out) == maxSplit {
			break
		}
		s := SplitSeries{Name: g.Name, Label: g.Label, Provider: g.Provider, Series: []Bucket{}}
		for at := range starts {
			if b := d.series[g.Name][at]; b != nil {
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
}

func (r *summaryRow) bucket() Bucket {
	b := Bucket{Requests: r.Requests, Tokens: r.Total, CostUSD: r.CostUSD, SubscriptionCostUSD: r.SubscriptionCostUSD}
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
