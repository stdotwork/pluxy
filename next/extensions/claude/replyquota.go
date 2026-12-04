package main

import (
	"encoding/json"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
)

func headerQuota(h http.Header) *llm.Quota {
	usage := map[string]json.RawMessage{}
	for _, w := range []struct{ key, status, utilization, reset string }{
		{"five_hour", h5hStatus, h5hUtilization, h5hReset},
		{"seven_day", h7dStatus, h7dUtilization, h7dReset},
	} {
		percent := 100.0
		fraction, err := strconv.ParseFloat(strings.TrimSpace(h.Get(w.utilization)), 64)
		switch {
		case err == nil && fraction >= 0 && !math.IsInf(fraction, 0):
			percent = math.Round(fraction*1e8) / 1e6
		case limitStatus(h, w.status) != "rejected":
			continue
		}
		window := map[string]any{"utilization": percent}
		if reset, ok := parseReset(h.Get(w.reset)); ok {
			window["resets_at"] = reset.UTC().Format(time.RFC3339)
		}
		usage[w.key], _ = json.Marshal(window)
	}
	if len(usage) == 0 {
		return nil
	}
	return &llm.Quota{Limits: usageLimits(usage)}
}
