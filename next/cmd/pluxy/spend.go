package main

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/usage"
)

func usd(v float64) string {
	if v >= 1 {
		return fmt.Sprintf("$%.2f", v)
	}
	return "$" + strconv.FormatFloat(math.Round(v*1e6)/1e6, 'f', -1, 64)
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
	if t.AverageTTFTMS > 0 {
		ttft = fmt.Sprintf("%dms", t.AverageTTFTMS)
	}
	cost := usd(t.CostUSD)
	switch {
	case t.Unpriced > 0 && t.CostUSD == 0 && t.SubscriptionCostUSD == 0:
		cost = "no price"
	case t.Unpriced > 0:
		cost = fmt.Sprintf("%s, %d no price", cost, t.Unpriced)
	}
	return []string{cost, usd(t.SubscriptionCostUSD), ttft}
}

func costLine(t usage.Totals) string {
	parts := []string{fmt.Sprintf("cost %s on API keys, %s of subscription use at API prices (not charged)", usd(t.CostUSD), usd(t.SubscriptionCostUSD))}
	if t.Unpriced > 0 {
		verb := "requests have"
		if t.Unpriced == 1 {
			verb = "request has"
		}
		parts = append(parts, fmt.Sprintf("%d %s no known price, so no cost", t.Unpriced, verb))
	}
	if t.AverageTTFTMS > 0 {
		parts = append(parts, fmt.Sprintf("first token after %d ms on average", t.AverageTTFTMS))
	}
	return strings.Join(parts, "; ")
}
