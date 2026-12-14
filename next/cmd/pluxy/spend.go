package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/usage"
)

func usd(v float64) string {
	switch {
	case v < 0:
		return "-" + usd(-v)
	case v == 0:
		return "$0.00"
	case v < 0.0001:
		return "<$0.0001"
	case v < 0.01:
		decimals := 1 - int(math.Floor(math.Log10(v)))
		return "$" + strconv.FormatFloat(v, 'f', decimals, 64)
	}
	whole, frac, _ := strings.Cut(strconv.FormatFloat(v, 'f', 2, 64), ".")
	return "$" + groupThousands(whole) + "." + frac
}

func millis(ms *int64) string {
	if ms == nil {
		return "-"
	}
	return fmt.Sprintf("%dms", *ms)
}

func costShown(e usage.Event) string {
	switch {
	case e.CostUSD != nil && e.Subscription():
		return usd(*e.CostUSD) + " sub"
	case e.CostUSD != nil:
		return usd(*e.CostUSD)
	case e.CostMissing == usage.MissingPrice:
		return "no price"
	}
	return "-"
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
	parts := []string{fmt.Sprintf("cost %s on API keys, %s at API prices, covered by your subscriptions", usd(t.CostUSD), usd(t.SubscriptionCostUSD))}
	if t.Unpriced > 0 {
		verb := "requests have"
		if t.Unpriced == 1 {
			verb = "request has"
		}
		part := fmt.Sprintf("%d %s no known price, so no cost", t.Unpriced, verb)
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
