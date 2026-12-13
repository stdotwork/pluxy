package main

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const hOverageUtilization = "Anthropic-Ratelimit-Unified-Overage-Utilization"

func headerQuota(h http.Header) *llm.Quota {
	usage := map[string]json.RawMessage{}
	for _, w := range []struct{ key, status, utilization, reset string }{
		{"five_hour", h5hStatus, h5hUtilization, h5hReset},
		{"seven_day", h7dStatus, h7dUtilization, h7dReset},
		{"seven_day_overage_included", h7dOIStatus, h7dOIUtilization, h7dOIReset},
	} {
		percent := 100.0
		fraction, err := strconv.ParseFloat(strings.TrimSpace(h.Get(w.utilization)), 64)
		switch {
		case err == nil && fraction >= 0 && !math.IsInf(fraction, 0):
			percent = math.Round(fraction*1e8) / 1e6
		case limitStatus(h, w.status) != "rejected":
			continue
		}
		reset, ok := parseReset(h.Get(w.reset))
		if !ok {
			continue
		}
		usage[w.key] = window(percent, reset)
	}
	planOut := limitStatus(h, hUnifiedStatus) == "rejected"
	if claim := limitStatus(h, hRepresentative); planOut && (claim == "five_hour" || claim == "seven_day") && usage[claim] == nil {
		if reset, ok := parseReset(h.Get(hUnifiedReset)); ok {
			usage[claim] = window(100, reset)
		}
	}
	limits := usageLimits(usage)
	for _, l := range limits {
		planOut = planOut || !l.Feature && l.UsedPercent != nil && *l.UsedPercent >= 100
	}
	if l, ok := overageLimit(h); ok && planOut {
		limits = append(limits, l)
	}
	if len(limits) == 0 {
		return nil
	}
	return &llm.Quota{Limits: limits}
}

func window(percent float64, reset time.Time) json.RawMessage {
	raw, _ := json.Marshal(map[string]any{"utilization": percent, "resets_at": reset.UTC().Format(time.RFC3339)})
	return raw
}

func overageLimit(h http.Header) (protocol.QuotaLimit, bool) {
	status := limitStatus(h, hOverageStatus)
	if status == "" {
		return protocol.QuotaLimit{}, false
	}
	l := protocol.QuotaLimit{ID: "extra_usage", Label: "Extra usage", Paid: true}
	if !windowAllowed(status) {
		l.Note = "Not available now."
		if reason := sdk.UpstreamText(strings.TrimSpace(h.Get(hOverageReason))); reason != "" {
			l.Note = "Not available: " + reason + "."
		}
		return l, true
	}
	if reset, ok := parseReset(h.Get(hOverageReset)); ok {
		l.ResetsAt = reset.Unix()
	}
	fraction, err := strconv.ParseFloat(strings.TrimSpace(h.Get(hOverageUtilization)), 64)
	if err != nil || fraction < 0 || math.IsNaN(fraction) || math.IsInf(fraction, 0) {
		l.Unlimited = true
		return l, true
	}
	p := sdk.ClampPercent(math.Round(fraction*1e8) / 1e6)
	l.UsedPercent = &p
	return l, true
}
