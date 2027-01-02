package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/internal/usage"
)

func usd(v float64) string {
	if v < 0 {
		return "-" + usd(-v)
	}
	whole, frac, _ := strings.Cut(strconv.FormatFloat(v, 'f', 9, 64), ".")
	if len(frac) < 2 {
		return "-"
	}
	return "$" + groupThousands(whole) + "." + frac[:2] + strings.TrimRight(frac[2:], "0")
}

func millis(ms *int64) string {
	if ms == nil {
		return "-"
	}
	return fmt.Sprintf("%dms", *ms)
}

func costShown(e usage.Event) string {
	switch {
	case e.CostUSD == nil:
		if e.CostMissing == usage.MissingPrice {
			return "no price"
		}
		return "-"
	case e.Subscription():
		return "subscription (" + usd(*e.CostUSD) + " at API prices)"
	case e.CostSource == usage.SourceUpstream:
		return "provider reported " + usd(*e.CostUSD)
	case e.Price != nil || e.CostSource == usage.SourceEstimated:
		return "estimated cost " + usd(*e.CostUSD)
	}
	return usd(*e.CostUSD)
}

func spendCells(t usage.Totals) []string {
	ttft := "-"
	if t.TTFTRequests > 0 {
		ttft = fmt.Sprintf("%dms", t.AverageTTFTMS)
	}
	return []string{priceCell(t.CostUSD, t.Unpriced-t.UnpricedSubscription), priceCell(t.SubscriptionCostUSD, t.UnpricedSubscription), ttft}
}

func priceCell(usdSum float64, unpriced int64) string {
	switch {
	case unpriced > 0 && usdSum == 0:
		return "no price"
	case unpriced > 0:
		return fmt.Sprintf("%s, %d no price", usd(usdSum), unpriced)
	}
	return usd(usdSum)
}

func costLine(t usage.Totals) string {
	parts := []string{fmt.Sprintf("estimated cost %s paid per use, %s at API prices, covered by your subscriptions", usd(t.CostUSD), usd(t.SubscriptionCostUSD))}
	if t.Unpriced > 0 {
		verb := "requests have"
		if t.Unpriced == 1 {
			verb = "request has"
		}
		part := fmt.Sprintf("%d %s no known price", t.Unpriced, verb)
		if t.UnpricedSubscription > 0 {
			part += fmt.Sprintf(" (%d on subscriptions)", t.UnpricedSubscription)
		}
		parts = append(parts, part)
	}
	if t.TTFTRequests > 0 {
		parts = append(parts, fmt.Sprintf("first token after %d ms on average", t.AverageTTFTMS))
	}
	return strings.Join(parts, "; ")
}
