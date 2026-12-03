package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"
)

var hostOS = runtime.GOOS

const (
	BudgetStreamPassTTFTRatio = 1.04

	BudgetStreamTranslateTTFTRatio = 1.06

	BudgetStreamGuardTTFTRatio = 1.04

	BudgetStreamHookGateTTFTRatio = 1.04

	BudgetStreamHookTransformTTFTRatio = 1.05

	BudgetStreamHookTapTTFTRatio = 1.04

	BudgetAgentsHookGateTotalP99Ratio = 1.04

	BudgetStreamPassChunkDelayFraction = 0.12

	BudgetStreamTranslateChunkDelayFraction = 0.09

	BudgetChunkDelayP99OverDirect = 6.0

	BudgetNonstreamPassTotalRatio = 1.06

	BudgetAgentsTotalP99Ratio = 1.04

	BudgetIdleRSSMB = 100.0

	BudgetAgentsRSSPerStreamKB = 2200.0

	BudgetProviderIdleExtensions = 0

	BudgetProviderHealthzRatio = 1.5

	BudgetProviderHealthzSlackMS = 10.0

	BudgetProviderIdleRSSOverBaselineMB = 10.0
)

type GateResult struct {
	Name   string  `json:"name"`
	Value  string  `json:"value"`
	Budget string  `json:"budget"`
	Passed bool    `json:"passed"`
	Detail string  `json:"detail,omitempty"`
	RawVal float64 `json:"raw_value"`
	RawMax float64 `json:"raw_budget"`
}

func EvaluateCheckGates(rep *BenchReport) []GateResult {
	byName := make(map[string]*ScenarioSummary, len(rep.Scenarios))
	for i := range rep.Scenarios {
		byName[rep.Scenarios[i].Name] = &rep.Scenarios[i]
	}

	var gates []GateResult

	var totalErrors, totalFidelity int
	for _, sc := range rep.Scenarios {
		for _, r := range sc.Runs {
			totalErrors += r.Direct.Errors + r.Proxy.Errors
			totalFidelity += r.Direct.FidelityFails + r.Proxy.FidelityFails
		}
	}
	gates = append(gates, GateResult{
		Name:   "fidelity failures (hard)",
		Value:  fmt.Sprintf("%d", totalFidelity),
		Budget: "0",
		Passed: totalFidelity == 0,
		RawVal: float64(totalFidelity),
		RawMax: 0,
	})
	gates = append(gates, GateResult{
		Name:   "request errors (hard)",
		Value:  fmt.Sprintf("%d", totalErrors),
		Budget: "0",
		Passed: totalErrors == 0,
		RawVal: float64(totalErrors),
		RawMax: 0,
	})

	ratioGate := func(name, scName string, budget float64, pick func(RunPair) (num, den float64)) {
		sc := byName[scName]
		if sc == nil || len(sc.Runs) == 0 {
			gates = append(gates, GateResult{
				Name:   name,
				Value:  "missing",
				Budget: fmt.Sprintf("<= %.3f", budget),
				Passed: false,
				RawMax: budget,
			})
			return
		}
		ratios := make([]float64, 0, len(sc.Runs))
		for _, r := range sc.Runs {
			num, den := pick(r)
			if den <= 0 {
				ratios = append(ratios, math.Inf(1))
			} else {
				ratios = append(ratios, num/den)
			}
		}
		sum := Summarize(ratios)
		gates = append(gates, GateResult{
			Name:   name,
			Value:  fmt.Sprintf("%.3fx (%.3f..%.3f)", sum.Median, sum.Min, sum.Max),
			Budget: fmt.Sprintf("<= %.3fx", budget),
			Passed: sum.Median <= budget,
			RawVal: sum.Median,
			RawMax: budget,
		})
	}

	ratioGate("stream-pass TTFT p50 ratio (proxy/direct)", "stream-pass", BudgetStreamPassTTFTRatio, func(r RunPair) (float64, float64) {
		return r.Proxy.TTFTP50MS, r.Direct.TTFTP50MS
	})
	ratioGate("stream-guard TTFT p50 ratio (proxy/direct)", "stream-guard", BudgetStreamGuardTTFTRatio, func(r RunPair) (float64, float64) {
		return r.Proxy.TTFTP50MS, r.Direct.TTFTP50MS
	})
	for _, g := range []struct {
		scenario string
		budget   float64
	}{
		{"stream-hook-gate", BudgetStreamHookGateTTFTRatio},
		{"stream-hook-transform", BudgetStreamHookTransformTTFTRatio},
		{"stream-hook-tap", BudgetStreamHookTapTTFTRatio},
	} {
		ratioGate(g.scenario+" TTFT p50 ratio (proxy/direct)", g.scenario, g.budget, func(r RunPair) (float64, float64) {
			return r.Proxy.TTFTP50MS, r.Direct.TTFTP50MS
		})
	}
	ratioGate("stream-translate TTFT p50 ratio (proxy/direct)", "stream-translate", BudgetStreamTranslateTTFTRatio, func(r RunPair) (float64, float64) {
		return r.Proxy.TTFTP50MS, r.Direct.TTFTP50MS
	})

	chunkGate := func(name, scName string, budget float64) {
		sc := byName[scName]
		if sc == nil || len(sc.Runs) == 0 || sc.IntervalMS <= 0 {
			gates = append(gates, GateResult{
				Name:   name,
				Value:  "missing",
				Budget: fmt.Sprintf("<= %.3f", budget),
				Passed: false,
				RawMax: budget,
			})
			return
		}
		for _, r := range sc.Runs {
			if r.Proxy.ChunkSamples == 0 {
				gates = append(gates, GateResult{
					Name:   name,
					Value:  "not measured (no chunk delays recorded)",
					Budget: fmt.Sprintf("<= %.3f", budget),
					Passed: false,
					RawMax: budget,
				})
				return
			}
		}
		fracs := make([]float64, 0, len(sc.Runs))
		overDirect := make([]float64, 0, len(sc.Runs))
		for _, r := range sc.Runs {
			fracs = append(fracs, r.Proxy.ChunkDelayP99MS/sc.IntervalMS)
			if r.Direct.ChunkDelayP99MS > 0 {
				overDirect = append(overDirect, r.Proxy.ChunkDelayP99MS/r.Direct.ChunkDelayP99MS)
			} else {
				overDirect = append(overDirect, math.Inf(1))
			}
		}
		sum := Summarize(fracs)
		times := Summarize(overDirect)
		gates = append(gates, GateResult{
			Name: name,
			Value: fmt.Sprintf("%.3f (%.3f..%.3f) [p99=%.2fms / %.0fms], %.2fx direct (%.2f..%.2f)",
				sum.Median, sum.Min, sum.Max, sc.Proxy.ChunkDelayP99MS.Median, sc.IntervalMS, times.Median, times.Min, times.Max),
			Budget: fmt.Sprintf("<= %.3f, or <= %.1fx direct", budget, BudgetChunkDelayP99OverDirect),
			Passed: sum.Median <= budget || times.Median <= BudgetChunkDelayP99OverDirect,
			RawVal: sum.Median,
			RawMax: budget,
		})
	}
	chunkGate("stream-pass chunk delay p99 fraction", "stream-pass", BudgetStreamPassChunkDelayFraction)
	chunkGate("stream-translate chunk delay p99 fraction", "stream-translate", BudgetStreamTranslateChunkDelayFraction)
	chunkGate("stream-hook-tap chunk delay p99 fraction", "stream-hook-tap", BudgetStreamPassChunkDelayFraction)

	ratioGate("nonstream-pass total p50 ratio (proxy/direct)", "nonstream-pass", BudgetNonstreamPassTotalRatio, func(r RunPair) (float64, float64) {
		return r.Proxy.TotalP50MS, r.Direct.TotalP50MS
	})

	ratioGate("agents total p99 ratio (proxy/direct)", "agents", BudgetAgentsTotalP99Ratio, func(r RunPair) (float64, float64) {
		return r.Proxy.TotalP99MS, r.Direct.TotalP99MS
	})
	ratioGate("agents-hook-gate total p99 ratio (proxy/direct)", "agents-hook-gate", BudgetAgentsHookGateTotalP99Ratio, func(r RunPair) (float64, float64) {
		return r.Proxy.TotalP99MS, r.Direct.TotalP99MS
	})

	if rep.Footprint.IdleBefore.Measured {
		idleMB := TotalRSSMB(rep.Footprint.IdleBefore.Processes)
		gates = append(gates, GateResult{
			Name:   "idle RSS (core + extensions)",
			Value:  fmt.Sprintf("%.2f MB", idleMB),
			Budget: fmt.Sprintf("<= %.2f MB", BudgetIdleRSSMB),
			Passed: idleMB <= BudgetIdleRSSMB,
			RawVal: idleMB,
			RawMax: BudgetIdleRSSMB,
		})
		if sc := byName["agents"]; sc != nil && sc.PeakTotalRSSMB.Median > 0 {
			perStreamKB := ((sc.PeakTotalRSSMB.Median - idleMB) * 1024.0) / float64(sc.Concurrency)
			if perStreamKB < 0 {
				perStreamKB = 0
			}
			gates = append(gates, GateResult{
				Name:   "agents RSS per open stream",
				Value:  fmt.Sprintf("%.2f KB/stream (peak=%.2f MB, idle=%.2f MB)", perStreamKB, sc.PeakTotalRSSMB.Median, idleMB),
				Budget: fmt.Sprintf("<= %.2f KB/stream", BudgetAgentsRSSPerStreamKB),
				Passed: perStreamKB <= BudgetAgentsRSSPerStreamKB,
				RawVal: perStreamKB,
				RawMax: BudgetAgentsRSSPerStreamKB,
			})
		} else {
			gates = append(gates, GateResult{
				Name:   "agents RSS per open stream",
				Value:  "not measured",
				Budget: fmt.Sprintf("<= %.2f KB/stream", BudgetAgentsRSSPerStreamKB),
				Passed: false,
				RawMax: BudgetAgentsRSSPerStreamKB,
			})
		}
	} else {
		unmeasured := "not measured (non-Linux)"
		passed := true
		if hostOS == "linux" {
			unmeasured = "not measured (no footprint sample; -proxy-pid missing or process unreadable)"
			passed = false
		}
		gates = append(gates, GateResult{
			Name:   "idle RSS (core + extensions)",
			Value:  unmeasured,
			Budget: fmt.Sprintf("<= %.2f MB", BudgetIdleRSSMB),
			Passed: passed,
			RawMax: BudgetIdleRSSMB,
		})
		gates = append(gates, GateResult{
			Name:   "agents RSS per open stream",
			Value:  unmeasured,
			Budget: fmt.Sprintf("<= %.2f KB/stream", BudgetAgentsRSSPerStreamKB),
			Passed: passed,
			RawMax: BudgetAgentsRSSPerStreamKB,
		})
	}

	if rep.ProviderIdle != nil {
		gates = append(gates, providerIdleGates(rep.ProviderIdle)...)
	}

	return gates
}

func providerIdleGates(p *ProviderIdleSummary) []GateResult {
	const (
		extName     = "extension processes, every provider installed, no request (hard)"
		healthzName = "healthz after exec, every provider installed"
		rssName     = "idle RSS, every provider installed"
	)
	if !p.Measured {
		unmeasured := "not measured (non-Linux)"
		passed := true
		if hostOS == "linux" {
			unmeasured = "not measured"
			passed = false
		}
		return []GateResult{
			{Name: extName, Value: unmeasured, Budget: fmt.Sprintf("== %d", BudgetProviderIdleExtensions), Passed: passed, RawMax: BudgetProviderIdleExtensions},
			{Name: healthzName, Value: unmeasured, Budget: fmt.Sprintf("<= %.1fx baseline + %.0f ms", BudgetProviderHealthzRatio, BudgetProviderHealthzSlackMS), Passed: passed},
			{Name: rssName, Value: unmeasured, Budget: fmt.Sprintf("<= baseline + %.0f MB", BudgetProviderIdleRSSOverBaselineMB), Passed: passed},
		}
	}

	maxExt := p.Installed.Extensions.Max
	healthzMax := BudgetProviderHealthzRatio*p.Baseline.HealthzMS.Min + BudgetProviderHealthzSlackMS
	rssMax := p.Baseline.RSSMB.Median + BudgetProviderIdleRSSOverBaselineMB
	return []GateResult{
		{
			Name:   extName,
			Value:  fmt.Sprintf("%.0f (over %d starts, %d providers)", maxExt, p.Starts, len(p.Providers)),
			Budget: fmt.Sprintf("== %d", BudgetProviderIdleExtensions),
			Passed: maxExt == BudgetProviderIdleExtensions,
			RawVal: maxExt,
			RawMax: BudgetProviderIdleExtensions,
		},
		{
			Name:   healthzName,
			Value:  fmt.Sprintf("%.2f ms fastest of %d starts (median %.2f, slowest %.2f), baseline fastest %.2f ms", p.Installed.HealthzMS.Min, p.Starts, p.Installed.HealthzMS.Median, p.Installed.HealthzMS.Max, p.Baseline.HealthzMS.Min),
			Budget: fmt.Sprintf("<= %.2f ms (%.1fx baseline + %.0f ms)", healthzMax, BudgetProviderHealthzRatio, BudgetProviderHealthzSlackMS),
			Passed: p.Installed.HealthzMS.Min <= healthzMax,
			RawVal: p.Installed.HealthzMS.Min,
			RawMax: healthzMax,
		},
		{
			Name:   rssName,
			Value:  fmt.Sprintf("%.2f MB (%.2f..%.2f), baseline %.2f MB", p.Installed.RSSMB.Median, p.Installed.RSSMB.Min, p.Installed.RSSMB.Max, p.Baseline.RSSMB.Median),
			Budget: fmt.Sprintf("<= %.2f MB (baseline + %.0f MB)", rssMax, BudgetProviderIdleRSSOverBaselineMB),
			Passed: p.Installed.RSSMB.Median <= rssMax,
			RawVal: p.Installed.RSSMB.Median,
			RawMax: rssMax,
		},
	}
}

func FormatGateSummary(gates []GateResult) (string, []string) {
	var b strings.Builder
	var failed []string
	b.WriteString("## Check Gates\n\n")
	b.WriteString("| Gate | Measured | Budget | Status |\n")
	b.WriteString("| --- | --- | --- | --- |\n")
	for _, g := range gates {
		status := "PASS"
		if !g.Passed {
			status = "FAIL"
			failed = append(failed, fmt.Sprintf("%s (%s > %s)", g.Name, g.Value, g.Budget))
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", g.Name, g.Value, g.Budget, status)
	}
	b.WriteByte('\n')
	if len(failed) > 0 {
		fmt.Fprintf(&b, "Check FAILED (%d gate(s) over budget):\n", len(failed))
		for _, f := range failed {
			fmt.Fprintf(&b, "- %s\n", f)
		}
	} else {
		b.WriteString("Check PASSED: all gates within budget.\n")
	}
	return b.String(), failed
}
