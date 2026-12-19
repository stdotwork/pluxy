package main

import (
	"fmt"
	"math"
	"slices"
)

type MetricSummary struct {
	Median float64 `json:"median"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
}

func Summarize(vals []float64) MetricSummary {
	if len(vals) == 0 {
		return MetricSummary{}
	}
	s := slices.Clone(vals)
	slices.Sort(s)
	n := len(s)
	var med float64
	if n%2 == 1 {
		med = s[n/2]
	} else {
		med = (s[n/2-1] + s[n/2]) / 2
	}
	return MetricSummary{
		Median: med,
		Min:    s[0],
		Max:    s[n-1],
	}
}

func Percentile(vals []float64, q float64) float64 {
	if len(vals) == 0 {
		return 0
	}
	s := slices.Clone(vals)
	slices.Sort(s)
	return PercentileSorted(s, q)
}

func PercentileSorted(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if q <= 0 {
		return sorted[0]
	}
	if q >= 1 {
		return sorted[len(sorted)-1]
	}
	idx := int(math.Ceil(q*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func FormatSummary(m MetricSummary, decimals int) string {
	format := fmt.Sprintf("%%.%df (%%.%df..%%.%df)", decimals, decimals, decimals)
	return fmt.Sprintf(format, m.Median, m.Min, m.Max)
}

func summaryPtr(m MetricSummary) *MetricSummary {
	return &m
}
