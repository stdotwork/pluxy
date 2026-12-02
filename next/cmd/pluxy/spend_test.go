package main

import (
	"testing"

	"github.com/stdotwork/pluxy/next/internal/usage"
)

func TestCostShownSaysSubscriptionAndMissingPrice(t *testing.T) {
	small, big := 0.0000123, 1.5
	for _, c := range []struct {
		e    usage.Event
		want string
	}{
		{usage.Event{CostUSD: &small}, "$0.000012"},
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
	got := costLine(usage.Totals{CostUSD: 0.42, SubscriptionCostUSD: 3.1, Unpriced: 2, AverageTTFTMS: 840})
	want := "cost $0.42 on API keys, $3.10 of subscription use at API prices (not charged); 2 requests have no known price, so no cost; first token after 840 ms on average"
	if got != want {
		t.Errorf("costLine = %q, want %q", got, want)
	}
	if got := costLine(usage.Totals{Unpriced: 1}); got != "cost $0 on API keys, $0 of subscription use at API prices (not charged); 1 request has no known price, so no cost" {
		t.Errorf("costLine = %q", got)
	}
}
