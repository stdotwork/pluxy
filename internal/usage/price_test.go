package usage

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func f64(v float64) *float64 { return &v }

func near(a, b float64) bool { return math.Abs(a-b) < 1e-12 }

func TestCostSplitsInputIntoPlainCachedAndCacheWrite(t *testing.T) {
	p := Price{Model: "m", Source: SourceModelsDev, Rates: Rates{Input: 3, Output: 15, CacheRead: f64(0.3), CacheWrite: f64(3.75)}}
	cost, applied, ok := p.Cost(Tokens{Input: i64(1_000_000), Cached: i64(200_000), CacheWrite: i64(100_000), Output: i64(100_000)})
	if !ok || !near(cost, 4.035) {
		t.Fatalf("cost = %v (%v), want 4.035", cost, ok)
	}
	if applied.Model != "m" || applied.Source != SourceModelsDev || applied.Input != 3 || applied.Output != 15 || applied.Above != 0 {
		t.Fatalf("applied = %+v", applied)
	}
}

func TestCostPricesCacheTokensAtTheInputRateWhenThePriceListsNone(t *testing.T) {
	p := Price{Rates: Rates{Input: 2, Output: 10}}
	cost, _, _ := p.Cost(Tokens{Input: i64(1_000_000), Cached: i64(400_000), CacheWrite: i64(100_000), Output: i64(0)})
	if !near(cost, 2) {
		t.Fatalf("cost = %v, want 2", cost)
	}
}

func TestCostFloorsPlainInputAtZero(t *testing.T) {
	p := Price{Rates: Rates{Input: 10, Output: 0, CacheRead: f64(1), CacheWrite: f64(2)}}
	cost, _, _ := p.Cost(Tokens{Input: i64(100_000), Cached: i64(80_000), CacheWrite: i64(80_000), Output: i64(0)})
	want := 0.08*1 + 0.08*2
	if !near(cost, want) {
		t.Fatalf("cost = %v, want %v", cost, want)
	}
}

func TestCostPricesReasoningAtItsOwnRateAndCapsItAtOutput(t *testing.T) {
	p := Price{Rates: Rates{Input: 1, Output: 10, Reasoning: f64(40)}}
	cost, _, _ := p.Cost(Tokens{Input: i64(0), Output: i64(1_000_000), Reasoning: i64(250_000)})
	if want := 0.75*10 + 0.25*40; !near(cost, want) {
		t.Fatalf("cost = %v, want %v", cost, want)
	}
	cost, _, _ = p.Cost(Tokens{Input: i64(0), Output: i64(1_000_000), Reasoning: i64(5_000_000)})
	if !near(cost, 40) {
		t.Fatalf("reasoning above output: cost = %v, want 40", cost)
	}
}

func TestCostPricesReasoningAsOutputWhenThePriceHasNoReasoningRate(t *testing.T) {
	p := Price{Rates: Rates{Input: 1, Output: 10}}
	cost, _, _ := p.Cost(Tokens{Input: i64(0), Output: i64(1_000_000), Reasoning: i64(250_000)})
	if !near(cost, 10) {
		t.Fatalf("cost = %v, want 10", cost)
	}
}

func TestCostAppliesTheHighestContextTierBelowTheInputTokensToTheWholeRequest(t *testing.T) {
	p := Price{
		Model: "m", Source: SourceModelsDev,
		Rates: Rates{Input: 2, Output: 10},
		Tiers: []Tier{
			{Above: 500_000, Rates: Rates{Input: 8, Output: 30}},
			{Above: 200_000, Rates: Rates{Input: 4, Output: 15}},
		},
	}
	cases := []struct {
		name  string
		input int64
		rates Rates
		above int64
		cost  float64
	}{
		{"at the first boundary", 200_000, Rates{Input: 2, Output: 10}, 0, 0.4 + 10},
		{"just over the first boundary", 200_001, Rates{Input: 4, Output: 15}, 200_000, 200_001*4/1e6 + 15},
		{"over the second boundary", 600_000, Rates{Input: 8, Output: 30}, 500_000, 600_000*8/1e6 + 30},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cost, applied, ok := p.Cost(Tokens{Input: i64(c.input), Output: i64(1_000_000)})
			if !ok || !near(cost, c.cost) {
				t.Fatalf("cost = %v, want %v", cost, c.cost)
			}
			if applied.Input != c.rates.Input || applied.Output != c.rates.Output || applied.Above != c.above {
				t.Fatalf("applied = %+v, want rates %+v above %d", applied, c.rates, c.above)
			}
		})
	}
}

func TestCostCountsCachedTokensTowardTheTier(t *testing.T) {
	p := Price{Rates: Rates{Input: 1, Output: 1}, Tiers: []Tier{{Above: 100, Rates: Rates{Input: 5, Output: 5}}}}
	_, applied, _ := p.Cost(Tokens{Input: i64(150), Cached: i64(140), Output: i64(0)})
	if applied.Above != 100 || applied.Input != 5 {
		t.Fatalf("applied = %+v, want the tier", applied)
	}
}

func TestCostDoesNotChangeThePricesTiersOrOrder(t *testing.T) {
	p := Price{Rates: Rates{Input: 1}, Tiers: []Tier{{Above: 20}, {Above: 10}}}
	p.Cost(Tokens{Input: i64(1), Output: i64(1)})
	if p.Tiers[0].Above != 20 || p.Tiers[1].Above != 10 {
		t.Fatalf("tiers reordered: %+v", p.Tiers)
	}
}

func TestCostRoundsToANanoDollar(t *testing.T) {
	cases := []struct {
		rate   float64
		tokens int64
		want   float64
	}{
		{1.23456789, 1, 0.000001235},
		{1000, 1_234_567, 1234.567},
		{0.0004, 5, 0.000000002},
		{0.00008, 5, 0},
	}
	for _, c := range cases {
		cost, _, _ := Price{Rates: Rates{Input: c.rate}}.Cost(Tokens{Input: i64(c.tokens), Output: i64(0)})
		if cost != c.want {
			t.Errorf("rate %v x %d tokens: cost = %v, want %v", c.rate, c.tokens, cost, c.want)
		}
	}
}

func TestCostIsNotAvailableWithoutInputOrOutputTokens(t *testing.T) {
	p := Price{Rates: Rates{Input: 1, Output: 1}}
	if cost, applied, ok := p.Cost(Tokens{Cached: i64(5), Total: i64(5)}); ok || cost != 0 || applied != (AppliedPrice{}) {
		t.Fatalf("got %v %+v %v", cost, applied, ok)
	}
	if _, _, ok := p.Cost(Tokens{Output: i64(1)}); !ok {
		t.Fatal("output tokens alone must be priced")
	}
	if _, _, ok := p.Cost(Tokens{Input: i64(1)}); !ok {
		t.Fatal("input tokens alone must be priced")
	}
}

func TestPricedLeavesARecordWithoutAnAccountUnpricedAndUnexplained(t *testing.T) {
	e := Event{Tokens: Tokens{Input: i64(10), Output: i64(10)}, CostUSD: f64(9), CostMissing: "x", Price: &AppliedPrice{}}
	e.Priced(Price{Rates: Rates{Input: 1, Output: 1}}, true)
	if e.CostUSD != nil || e.CostMissing != "" || e.Price != nil {
		t.Fatalf("event %+v", e)
	}
}

func TestPricedExplainsAMissingCost(t *testing.T) {
	e := Event{Account: "a", Tokens: Tokens{Cached: i64(3)}}
	e.Priced(Price{Rates: Rates{Input: 1, Output: 1}}, true)
	if e.CostUSD != nil || e.Price != nil || e.CostMissing != MissingTokens || MissingTokens != "no_tokens" {
		t.Fatalf("event %+v", e)
	}
	e = Event{Account: "a", Tokens: Tokens{Input: i64(3)}}
	e.Priced(Price{}, false)
	if e.CostUSD != nil || e.Price != nil || e.CostMissing != MissingPrice || MissingPrice != "no_price" {
		t.Fatalf("event %+v", e)
	}
	e = Event{Account: "a"}
	e.Priced(Price{}, false)
	if e.CostMissing != MissingTokens {
		t.Fatalf("no tokens and no price: %+v", e)
	}
}

func TestPricedSetsTheCostAndTheAppliedPriceAndClearsAnOldReason(t *testing.T) {
	e := Event{Account: "a", CostMissing: MissingPrice, Tokens: Tokens{Input: i64(1_000_000), Output: i64(1_000_000)}}
	e.Priced(Price{Model: "m", Source: SourceModelsDev, Rates: Rates{Input: 1, Output: 2}}, true)
	if e.CostMissing != "" || e.CostUSD == nil || !near(*e.CostUSD, 3) {
		t.Fatalf("event %+v", e)
	}
	if e.Price == nil || e.Price.Model != "m" || e.Price.Source != SourceModelsDev || e.Price.Input != 1 || e.Price.Output != 2 {
		t.Fatalf("price %+v", e.Price)
	}
}

func TestPricedRecordSerialisesTheCostAndAppliedPrice(t *testing.T) {
	e := Event{Account: "a", Tokens: Tokens{Input: i64(2_000_000), Output: i64(0)}}
	e.Priced(Price{Model: "m", Source: SourceModelsDev, Rates: Rates{Input: 1, Output: 2, CacheRead: f64(0.5)},
		Tiers: []Tier{{Above: 1_000_000, Rates: Rates{Input: 3, Output: 4}}}}, true)
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"cost_usd":6`, `"price":{"model":"m","source":"models.dev","input":3,"output":4,"above_tokens":1000000}`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("%s lacks %s", b, want)
		}
	}
	if strings.Contains(string(b), "cost_missing") {
		t.Errorf("%s has cost_missing", b)
	}
}

func TestPriceWithTriesTheUpstreamModelThenTheServedOne(t *testing.T) {
	prices := map[string]Price{
		"up":     {Model: "up", Rates: Rates{Input: 1, Output: 1}},
		"served": {Model: "served", Rates: Rates{Input: 2, Output: 2}},
		"asked":  {Model: "asked", Rates: Rates{Input: 3, Output: 3}},
	}
	var asked []string
	find := func(m string) (Price, bool) {
		asked = append(asked, m)
		p, ok := prices[m]
		return p, ok
	}
	tokens := Tokens{Input: i64(1), Output: i64(1)}

	e := Event{Account: "a", Model: "asked", UpstreamModel: "up", ServedModel: "served", Tokens: tokens}
	e.PriceWith(find, nil)
	if e.Price == nil || e.Price.Model != "up" || strings.Join(asked, ",") != "up" {
		t.Fatalf("event %+v, asked %v", e, asked)
	}

	asked = nil
	e = Event{Account: "a", Model: "asked", Tokens: tokens}
	e.PriceWith(find, nil)
	if e.Price == nil || e.Price.Model != "asked" || strings.Join(asked, ",") != "asked" {
		t.Fatalf("no upstream model: event %+v, asked %v", e, asked)
	}

	asked = nil
	e = Event{Account: "a", Model: "asked", UpstreamModel: "unknown", ServedModel: "served", Tokens: tokens}
	e.PriceWith(find, nil)
	if e.Price == nil || e.Price.Model != "served" || strings.Join(asked, ",") != "unknown,served" {
		t.Fatalf("served fallback: event %+v, asked %v", e, asked)
	}

	asked = nil
	e = Event{Account: "a", Model: "unknown", ServedModel: "unknown", Tokens: tokens}
	e.PriceWith(find, nil)
	if e.CostMissing != MissingPrice || strings.Join(asked, ",") != "unknown" {
		t.Fatalf("same served model: event %+v, asked %v", e, asked)
	}

	asked = nil
	e = Event{Account: "a", Model: "unknown", ServedModel: "also-unknown", Tokens: tokens}
	e.PriceWith(find, nil)
	if e.CostMissing != MissingPrice || e.CostUSD != nil {
		t.Fatalf("nothing found: event %+v", e)
	}
}

func TestPriceWithoutAFinderOrAccountClearsTheCost(t *testing.T) {
	e := Event{Account: "a", Model: "m", Tokens: Tokens{Input: i64(1), Output: i64(1)}}
	e.PriceWith(nil, nil)
	if e.CostMissing != MissingPrice || e.CostUSD != nil {
		t.Fatalf("event %+v", e)
	}
	e = Event{Model: "m", Tokens: Tokens{Input: i64(1), Output: i64(1)}}
	e.PriceWith(func(string) (Price, bool) { return Price{Rates: Rates{Input: 1}}, true }, nil)
	if e.CostMissing != "" || e.CostUSD != nil {
		t.Fatalf("no account: event %+v", e)
	}
}

func TestSubscriptionIsAnOAuthAccount(t *testing.T) {
	if !(&Event{AccountKind: "oauth"}).Subscription() || (&Event{AccountKind: "api_key"}).Subscription() || (&Event{}).Subscription() {
		t.Fatal("only oauth accounts are subscriptions")
	}
}

func TestFirstOutputIsTheEventsThatCarryTheModelsOutput(t *testing.T) {
	for _, typ := range []string{llm.EventTextDelta, llm.EventReasoningDelta, llm.EventToolInputDelta, llm.EventMedia, llm.EventCandidate} {
		if !FirstOutput(typ) {
			t.Errorf("%s is output", typ)
		}
	}
	for _, typ := range []string{llm.EventResponseStart, "", "native", "response.done"} {
		if FirstOutput(typ) {
			t.Errorf("%q is not output", typ)
		}
	}
}

func TestEnteredPriceFindsAModelInAnyLetterCase(t *testing.T) {
	t.Parallel()
	prices := map[string]Rates{"My-Model": {Input: 2, Output: 8}}
	for _, model := range []string{"my-model", " MY-MODEL ", "models/my-model"} {
		p, ok := EnteredPrice(prices, model)
		if !ok || p.Model != "my-model" || p.Source != SourceConfig || p.Input != 2 || p.Output != 8 {
			t.Errorf("%q: price %+v, found %v", model, p, ok)
		}
	}
	for _, model := range []string{"", "my-model-2", "other"} {
		if p, ok := EnteredPrice(prices, model); ok {
			t.Errorf("%q: priced %+v", model, p)
		}
	}
}

func TestCheckPricesRefusesWhatCannotBeAPrice(t *testing.T) {
	t.Parallel()
	neg, huge := -1.0, MaxRate+1
	cases := map[string]map[string]Rates{
		"a negative input":          {"m": {Input: neg, Output: 1}},
		"an output too high":        {"m": {Input: 1, Output: huge}},
		"a negative cache":          {"m": {Input: 1, Output: 1, CacheRead: &neg}},
		"negative one-hour write":   {"m": {Input: 1, Output: 1, CacheWrite1h: &neg}},
		"one-hour write too high":   {"m": {Input: 1, Output: 1, CacheWrite1h: &huge}},
		"non-finite one-hour write": {"m": {Input: 1, Output: 1, CacheWrite1h: f64(math.NaN())}},
		"no name":                   {" ": {Input: 1, Output: 1}},
		"a name twice":              {"m": {Input: 1, Output: 1}, "M": {Input: 1, Output: 1}},
	}
	for name, prices := range cases {
		if err := CheckPrices(prices); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	tooMany := map[string]Rates{}
	for i := 0; i <= MaxPrices; i++ {
		tooMany[fmt.Sprint("m", i)] = Rates{Input: 1, Output: 1}
	}
	if err := CheckPrices(tooMany); err == nil {
		t.Error("more than MaxPrices accepted")
	}
	free := 0.0
	if err := CheckPrices(map[string]Rates{"m": {Input: 0, Output: MaxRate, CacheRead: &free, CacheWrite1h: &free}}); err != nil {
		t.Errorf("the limits themselves: %v", err)
	}
}

func TestPriceWithUsesAPriceEnteredForAnyNameTheRequestCarried(t *testing.T) {
	t.Parallel()
	catalogue := func(string) (Price, bool) {
		return Price{Model: "catalogue", Source: SourceModelsDev, Rates: Rates{Input: 9, Output: 9}}, true
	}
	for _, name := range []string{"fast", "glm-5", "glm-5-2026"} {
		e := Event{Account: "a", Model: "fast", UpstreamModel: "glm-5", ServedModel: "glm-5-2026", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}}
		e.PriceWith(catalogue, map[string]Rates{name: {Input: 2, Output: 8}})
		if e.Price == nil || e.Price.Source != SourceConfig || e.Price.Input != 2 || e.CostUSD == nil || !near(*e.CostUSD, 0.01) {
			t.Errorf("a price entered for %q: cost %v, price %+v", name, e.CostUSD, e.Price)
		}
	}
	e := Event{Account: "a", Model: "fast", UpstreamModel: "glm-5", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}}
	e.PriceWith(catalogue, map[string]Rates{"other": {Input: 2, Output: 8}})
	if e.Price == nil || e.Price.Source != SourceModelsDev {
		t.Errorf("a price entered for another model changed the price: %+v", e.Price)
	}
	e = Event{Account: "a", Model: "fast", UpstreamModel: "glm-5", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}}
	e.PriceWith(catalogue, map[string]Rates{"fast": {Input: 1, Output: 1}, "glm-5": {Input: 2, Output: 8}})
	if e.Price == nil || e.Price.Model != "glm-5" {
		t.Errorf("with prices for both names, the more specific upstream name should win: %+v", e.Price)
	}
	e = Event{Account: "a", Model: "fast", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}}
	e.PriceWith(nil, map[string]Rates{"fast": {Input: 2, Output: 8}})
	if e.CostUSD == nil {
		t.Error("an entered price needs no catalogue lookup")
	}
}

func TestCheckPriceEntriesNeedsInputAndOutput(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{"m":{}}`, `{"m":null}`, `{"m":{"input":1}}`, `{"m":{"output":1,"input":null}}`} {
		if err := CheckPriceEntries(json.RawMessage(raw)); err == nil {
			t.Errorf("%s accepted", raw)
		}
	}
	for _, raw := range []string{`{"m":{"input":0,"output":0}}`, `{}`, `null`, ``} {
		if err := CheckPriceEntries(json.RawMessage(raw)); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}
	if err := CheckPriceFields([]byte(`{"models":{"prices":{"m":{"output":1}}}}`)); err == nil {
		t.Error("a config entry without input accepted")
	}
	if err := CheckPriceFields([]byte(`{"listen":"x"}`)); err != nil {
		t.Errorf("a config with no prices: %v", err)
	}
}

func TestCostPricesAOneHourCacheWriteAtItsOwnRate(t *testing.T) {
	t.Parallel()
	tokens := Tokens{Input: i64(1_000_100), Cached: i64(0), CacheWrite: i64(1_000_000), CacheWrite1h: i64(600_000), Output: i64(10)}
	p := Price{Model: "m", Rates: Rates{Input: 5, Output: 25, CacheWrite: f64(6.25), CacheWrite1h: f64(10)}}
	cost, applied, ok := p.Cost(tokens)
	if !ok || !near(cost, 8.50075) || applied.CacheWrite1h == nil || *applied.CacheWrite1h != 10 {
		t.Fatalf("cost = %v (%v), applied %+v; want 8.50075 with the one-hour rate", cost, ok, applied)
	}
	p.CacheWrite1h = nil
	if cost, _, _ := p.Cost(tokens); !near(cost, 6.25075) {
		t.Errorf("without a one-hour rate every write is priced at cache_write: cost = %v, want 6.25075", cost)
	}
	p.CacheWrite = nil
	if cost, _, _ := p.Cost(tokens); !near(cost, 5.00075) {
		t.Errorf("without any write rate, writes are priced at input: cost = %v, want 5.00075", cost)
	}
	over := Tokens{Input: i64(1000), CacheWrite: i64(100), CacheWrite1h: i64(500), Output: i64(0)}
	p = Price{Rates: Rates{Input: 1, Output: 1, CacheWrite: f64(1.25), CacheWrite1h: f64(2)}}
	if cost, _, _ := p.Cost(over); !near(cost, (900*1+100*2)/1e6) {
		t.Errorf("a one-hour count above the writes is held to them: cost = %v", cost)
	}
}

func TestCostPricesAOneHourCacheWriteAtATierRate(t *testing.T) {
	t.Parallel()
	p := Price{Model: "m", Rates: Rates{Input: 0.1, Output: 0.5, CacheWrite: f64(0.125), CacheWrite1h: f64(0.2)},
		Tiers: []Tier{{Above: 100_000, Rates: Rates{Input: 0.5, Output: 2.5, CacheWrite: f64(0.625), CacheWrite1h: f64(1)}}}}
	tokens := Tokens{Input: i64(200_000), CacheWrite: i64(100_000), CacheWrite1h: i64(100_000), Output: i64(0)}
	cost, applied, _ := p.Cost(tokens)
	if applied.Above != 100_000 || applied.CacheWrite1h == nil || *applied.CacheWrite1h != 1 || !near(cost, (100_000*0.5+100_000*1)/1e6) {
		t.Errorf("cost = %v, applied %+v; want the tier's one-hour rate of 1", cost, applied)
	}
	negative := Tokens{Input: i64(1000), CacheWrite: i64(100), CacheWrite1h: i64(-50), Output: i64(0)}
	if cost, _, _ := (Price{Rates: Rates{Input: 1, Output: 1, CacheWrite: f64(1.25), CacheWrite1h: f64(2)}}).Cost(negative); !near(cost, (900+100*1.25)/1e6) {
		t.Errorf("a negative one-hour count priced as %v", cost)
	}
}

func TestReportedCostIsKeptOnlyWhenItCanBeUSD(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		usage *llm.Usage
		want  *float64
	}{
		"no usage":       {nil, nil},
		"not reported":   {&llm.Usage{}, nil},
		"a cost":         {&llm.Usage{CostUSD: f64(0.0012)}, f64(0.0012)},
		"free":           {&llm.Usage{CostUSD: f64(0)}, f64(0)},
		"rounded":        {&llm.Usage{CostUSD: f64(0.1234567891234)}, f64(0.123456789)},
		"negative":       {&llm.Usage{CostUSD: f64(-1)}, nil},
		"not a number":   {&llm.Usage{CostUSD: f64(math.NaN())}, nil},
		"infinite":       {&llm.Usage{CostUSD: f64(math.Inf(1))}, nil},
		"over the limit": {&llm.Usage{CostUSD: f64(MaxReportedUSD + 1)}, nil},
		"at the limit":   {&llm.Usage{CostUSD: f64(MaxReportedUSD)}, f64(MaxReportedUSD)},
	} {
		got := ReportedCost(tc.usage)
		if (got == nil) != (tc.want == nil) || got != nil && !near(*got, *tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestPriceWithPrefersAReportedCostToEveryPrice(t *testing.T) {
	t.Parallel()
	catalogue := func(string) (Price, bool) {
		return Price{Model: "catalogue", Source: SourceModelsDev, Rates: Rates{Input: 9, Output: 9}}, true
	}
	entered := map[string]Rates{"m": {Input: 2, Output: 8}}
	e := Event{Account: "a", Model: "m", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}, Reported: f64(0.0042), CostMissing: MissingPrice}
	e.PriceWith(catalogue, entered)
	if e.CostUSD == nil || *e.CostUSD != 0.0042 || e.CostSource != SourceUpstream || e.Price != nil || e.CostMissing != "" {
		t.Errorf("cost %v, source %q, price %+v, missing %q", e.CostUSD, e.CostSource, e.Price, e.CostMissing)
	}

	e = Event{Account: "a", Model: "m", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}, Reported: f64(0.0042)}
	e.PriceWith(nil, nil)
	if e.CostUSD == nil || e.CostSource != SourceUpstream {
		t.Errorf("a reported cost needs no price: cost %v, source %q", e.CostUSD, e.CostSource)
	}

	e = Event{Account: "a", Model: "m", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}}
	e.PriceWith(catalogue, entered)
	if e.CostSource != "" || e.Price == nil || e.Price.Source != SourceConfig {
		t.Errorf("without a reported cost the price table still applies: source %q, price %+v", e.CostSource, e.Price)
	}

	e = Event{Model: "m", Reported: f64(1)}
	e.PriceWith(catalogue, entered)
	if e.CostUSD != nil || e.CostSource != "" {
		t.Errorf("a record without an account was costed: %v %q", e.CostUSD, e.CostSource)
	}
}

func TestPricedClearsTheSourceOfAnEarlierReportedCost(t *testing.T) {
	t.Parallel()
	e := Event{Account: "a", Tokens: Tokens{Input: i64(1000), Output: i64(1000)}, CostUSD: f64(1), CostSource: SourceUpstream}
	e.Priced(Price{Model: "m", Source: SourceModelsDev, Rates: Rates{Input: 1, Output: 1}}, true)
	if e.CostSource != "" || e.Price == nil {
		t.Errorf("source %q, price %+v", e.CostSource, e.Price)
	}
}

func TestReportedCostSerialisesItsSource(t *testing.T) {
	t.Parallel()
	e := Event{Account: "a", Tokens: Tokens{Input: i64(1), Output: i64(1)}, Reported: f64(0.5)}
	e.PriceWith(nil, nil)
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["cost_usd"] != 0.5 || m["cost_source"] != "upstream" {
		t.Errorf("cost_usd %v, cost_source %v", m["cost_usd"], m["cost_source"])
	}
	if _, ok := m["price"]; ok {
		t.Error("a reported cost carries no applied price")
	}
	if _, ok := m["Reported"]; ok {
		t.Error("the staging field leaked into the record")
	}
}
