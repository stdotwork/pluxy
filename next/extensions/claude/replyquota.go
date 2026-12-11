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
	for _, w := range []struct {
		key, status, utilization, reset string
		rejectedMeansFull               bool
	}{
		{"five_hour", h5hStatus, h5hUtilization, h5hReset, true},
		{"seven_day", h7dStatus, h7dUtilization, h7dReset, true},
		{"seven_day_overage_included", h7dOIStatus, h7dOIUtilization, h7dOIReset, true},
		{"overage", hOverageStatus, hOverageUtilization, hOverageReset, false},
	} {
		percent := 100.0
		fraction, err := strconv.ParseFloat(strings.TrimSpace(h.Get(w.utilization)), 64)
		switch {
		case err == nil && fraction >= 0 && !math.IsInf(fraction, 0):
			percent = math.Round(fraction*1e8) / 1e6
		case !w.rejectedMeansFull || limitStatus(h, w.status) != "rejected":
			continue
		}
		reset, ok := parseReset(h.Get(w.reset))
		if !ok {
			continue
		}
		usage[w.key], _ = json.Marshal(map[string]any{"utilization": percent, "resets_at": reset.UTC().Format(time.RFC3339)})
	}
	if len(usage) == 0 {
		return nil
	}
	return &llm.Quota{Limits: usageLimits(usage)}
}
