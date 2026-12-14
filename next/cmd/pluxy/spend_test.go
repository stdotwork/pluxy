package main

import (
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/usage"
)

func TestCostShownSaysSubscriptionAndMissingPrice(t *testing.T) {
	small, big := 0.0000123, 1.5
	for _, c := range []struct {
		e    usage.Event
		want string
	}{
		{usage.Event{CostUSD: &small}, "<$0.0001"},
		{usage.Event{CostUSD: &big, AccountKind: "oauth"}, "$1.50 sub"},
		{usage.Event{CostMissing: usage.MissingPrice}, "no price"},
		{usage.Event{CostMissing: usage.MissingTokens}, "-"},
		{usage.Event{}, "-"},
	} {
		if got := costShown(c.e); got != c.want {
			t.Errorf("costShown(%+v) = %q, want %q", c.e, got, c.want)
		}
	}
}

func TestCostLineNamesBothSumsUnpricedAndFirstToken(t *testing.T) {
	got := costLine(usage.Totals{CostUSD: 0.42, SubscriptionCostUSD: 3.1, Unpriced: 2, AverageTTFTMS: 840, TTFTRequests: 5})
	want := "cost $0.42 on API keys, $3.10 at API prices, covered by your subscriptions; 2 requests have no known price, so no cost; first token after 840 ms on average"
	if got != want {
		t.Errorf("costLine = %q, want %q", got, want)
	}
	if got := costLine(usage.Totals{Unpriced: 1}); got != "cost $0.00 on API keys, $0.00 at API prices, covered by your subscriptions; 1 request has no known price, so no cost" {
		t.Errorf("costLine = %q", got)
	}
}

func TestSpendCellsSayNoPriceInsteadOfZero(t *testing.T) {
	if got := spendCells(usage.Totals{Unpriced: 3})[0]; got != "no price" {
		t.Errorf("all unpriced: %q", got)
	}
	if got := spendCells(usage.Totals{CostUSD: 0.5, Unpriced: 2})[0]; got != "$0.50, 2 no price" {
		t.Errorf("partly unpriced: %q", got)
	}
	if got := spendCells(usage.Totals{CostUSD: 0.5, AverageTTFTMS: 12, TTFTRequests: 1}); got[0] != "$0.50" || got[2] != "12ms" {
		t.Errorf("priced: %q", got)
	}
	if got := spendCells(usage.Totals{TTFTRequests: 2}); got[2] != "0ms" {
		t.Errorf("a measured average under a millisecond: %q", got)
	}
	if got := spendCells(usage.Totals{CostUSD: 1, Unpriced: 1, UnpricedSubscription: 1}); got[0] != "$1.00" || got[1] != "no price" {
		t.Errorf("an unpriced subscription request: %q", got)
	}
	if got := costLine(usage.Totals{Unpriced: 3, UnpricedSubscription: 1}); !strings.Contains(got, "3 requests have no known price, so no cost (1 on subscriptions)") {
		t.Errorf("costLine = %q", got)
	}
}

func TestUSDShowsCentsAndMoreOnlyBelowACent(t *testing.T) {
	for v, want := range map[float64]string{
		0: "$0.00", 25: "$25.00", 0.5: "$0.50", 0.015022: "$0.02", 0.01: "$0.01", 1234.5: "$1,234.50",
		0.0042: "$0.0042", 0.005: "$0.0050", 0.0000123: "<$0.0001", -3: "-$3.00",
	} {
		if got := usd(v); got != want {
			t.Errorf("usd(%v) = %q, want %q", v, got, want)
		}
	}
}
