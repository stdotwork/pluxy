package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPercentileAndSummarize(t *testing.T) {
	odd := []float64{50, 10, 40, 20, 30}
	s := Summarize(odd)
	if s.Median != 30 || s.Min != 10 || s.Max != 50 {
		t.Fatalf("Summarize(odd) = %+v, want median=30 min=10 max=50", s)
	}

	even := []float64{40, 10, 30, 20}
	s = Summarize(even)
	if s.Median != 25 || s.Min != 10 || s.Max != 40 {
		t.Fatalf("Summarize(even) = %+v, want median=25 min=10 max=40", s)
	}

	vals := make([]float64, 100)
	for i := range vals {
		vals[i] = float64(100 - i)
	}
	if p50 := Percentile(vals, 0.50); p50 != 50 {
		t.Fatalf("p50(1..100) = %v, want 50", p50)
	}
	if p99 := Percentile(vals, 0.99); p99 != 99 {
		t.Fatalf("p99(1..100) = %v, want 99", p99)
	}
	if p0 := Percentile(vals, 0); p0 != 1 {
		t.Fatalf("p0(1..100) = %v, want 1", p0)
	}
	if p100 := Percentile(vals, 1); p100 != 100 {
		t.Fatalf("p100(1..100) = %v, want 100", p100)
	}
	if empty := Summarize(nil); empty != (MetricSummary{}) {
		t.Fatalf("Summarize(nil) = %+v, want zero", empty)
	}
}

func TestScanMarkers(t *testing.T) {
	payload := `{"text":"bm:broken:notnum:123; prefix bm:0000000a:0:1700000000000000001; mid bm:0000000a:1:1700000000000000002;"}`
	got := ScanMarkers([]byte(payload))
	want := []Marker{
		{ReqID: "0000000a", Seq: 0, SendNanos: 1700000000000000001},
		{ReqID: "0000000a", Seq: 1, SendNanos: 1700000000000000002},
	}
	if len(got) != len(want) {
		t.Fatalf("ScanMarkers got %d markers (%+v), want %d (%+v)", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("marker[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

type chunkedReader struct {
	data  string
	chunk int
	pos   int
}

func (r *chunkedReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	n := min(r.chunk, len(p), len(r.data)-r.pos)
	copy(p, r.data[r.pos:r.pos+n])
	r.pos += n
	return n, nil
}

func TestReadSSESplitReadsAndMultipleMarkers(t *testing.T) {
	stream := strings.Join([]string{
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"bm:00000001:0:1111111111111111111;"}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"bm:00000001:1:2222222222222222222; bm:00000001:2:3333333333333333333;"}}`,
		``,
	}, "\n") + "\n"

	r := &chunkedReader{data: stream, chunk: 5}
	var allMarkers []Marker
	var joined strings.Builder
	var events int

	err := ReadSSE(r, func(data []byte, arrivalNanos int64) {
		events++
		if arrivalNanos <= 0 {
			t.Errorf("arrivalNanos = %d, want > 0", arrivalNanos)
		}
		joined.WriteString(extractSSEText(data))
		allMarkers = append(allMarkers, ScanMarkers(data)...)
	})
	if err != nil {
		t.Fatalf("ReadSSE error: %v", err)
	}
	if events != 2 {
		t.Fatalf("ReadSSE saw %d events, want 2", events)
	}
	want := []Marker{
		{ReqID: "00000001", Seq: 0, SendNanos: 1111111111111111111},
		{ReqID: "00000001", Seq: 1, SendNanos: 2222222222222222222},
		{ReqID: "00000001", Seq: 2, SendNanos: 3333333333333333333},
	}
	if len(allMarkers) != len(want) {
		t.Fatalf("got %d markers (%+v), want %d (%+v)", len(allMarkers), allMarkers, len(want), want)
	}
	for i := range want {
		if allMarkers[i] != want[i] {
			t.Fatalf("marker[%d] = %+v, want %+v", i, allMarkers[i], want[i])
		}
	}
	wantText := "bm:00000001:0:1111111111111111111;bm:00000001:1:2222222222222222222; bm:00000001:2:3333333333333333333;"
	if joined.String() != wantText {
		t.Fatalf("joined text = %q, want %q", joined.String(), wantText)
	}
}

func TestPaddedDeltaMarkersAndFidelity(t *testing.T) {
	if len(deltaFiller) != 32 {
		t.Fatalf("len(deltaFiller) = %d, want 32", len(deltaFiller))
	}
	for i := 0; i < len(deltaFiller); i++ {
		c := deltaFiller[i]
		if c != ' ' && (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') {
			t.Fatalf("deltaFiller[%d] = %q, want ASCII letter or space", i, c)
		}
	}

	d0 := formatMarker("000000ab", 0, 1700000000000000100) + deltaFiller
	d1 := formatMarker("000000ab", 1, 1700000000000000200) + deltaFiller
	stream := strings.Join([]string{
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + d0 + `"}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + d1 + `"}}`,
		``,
	}, "\n") + "\n"

	var got []Marker
	var joined strings.Builder
	if err := ReadSSE(strings.NewReader(stream), func(data []byte, _ int64) {
		joined.WriteString(extractSSEText(data))
		got = append(got, ScanMarkers(data)...)
	}); err != nil {
		t.Fatalf("ReadSSE error: %v", err)
	}
	want := []Marker{
		{ReqID: "000000ab", Seq: 0, SendNanos: 1700000000000000100},
		{ReqID: "000000ab", Seq: 1, SendNanos: 1700000000000000200},
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("markers = %+v, want %+v", got, want)
	}
	if joined.String() != d0+d1 {
		t.Fatalf("joined = %q, want %q", joined.String(), d0+d1)
	}
}

func TestSelectProfileScenarios(t *testing.T) {
	specs := []ScenarioSpec{
		{Name: "agents"},
		{Name: "throughput"},
		{Name: "nonstream-pass", Latency: 250 * time.Millisecond},
	}

	got, err := selectProfileScenarios(specs, "")
	if err != nil {
		t.Fatalf("selectProfileScenarios default: %v", err)
	}
	if len(got) != 2 || got[0].Name != "agents" || got[1].Name != "throughput" {
		t.Fatalf("selectProfileScenarios default = %+v, want agents and throughput", got)
	}

	got, err = selectProfileScenarios(specs, "nonstream-pass")
	if err != nil {
		t.Fatalf("selectProfileScenarios nonstream-pass: %v", err)
	}
	if len(got) != 1 || got[0].Name != "nonstream-pass" || got[0].Latency != 250*time.Millisecond {
		t.Fatalf("selectProfileScenarios nonstream-pass = %+v, want the built scenario", got)
	}

	if _, err := selectProfileScenarios(specs, "missing"); err == nil {
		t.Fatal("selectProfileScenarios missing: want an unknown-scenario error")
	}
}

func TestBuildScenariosRequestsOverride(t *testing.T) {
	set := map[string]bool{"requests": true}
	specs := buildScenarios(false, 100, set, 0, 0, 0, 0, 200)
	for _, s := range specs {
		switch s.Name {
		case "agents", "throughput":
			if s.Requests != 0 {
				t.Errorf("%s Requests = %d, want it left at 0", s.Name, s.Requests)
			}
		default:
			if s.Requests != 200 {
				t.Errorf("%s Requests = %d, want 200", s.Name, s.Requests)
			}
		}
	}

	for _, s := range buildScenarios(false, 100, map[string]bool{}, 0, 0, 0, 0, 200) {
		if s.Requests != 0 && s.Requests == 200 {
			t.Errorf("%s Requests = 200 without -requests", s.Name)
		}
	}
}

func TestCheckRequestsFlag(t *testing.T) {
	if err := checkRequestsFlag(true, false, 0); err != nil {
		t.Fatalf("-check alone: %v", err)
	}
	if err := checkRequestsFlag(false, true, 100); err != nil {
		t.Fatalf("-requests alone: %v", err)
	}
	if err := checkRequestsFlag(true, true, 100); err == nil {
		t.Fatal("-requests with -check: want an error")
	}
	if err := checkRequestsFlag(false, true, 0); err == nil {
		t.Fatal("-requests 0: want an error")
	}
}

func gateReport() *BenchReport {
	pair := RunPair{
		Direct: SideRunResult{TTFTP50MS: 100, TotalP50MS: 100, TotalP99MS: 100},
		Proxy:  SideRunResult{TTFTP50MS: 100, TotalP50MS: 100, TotalP99MS: 100, ChunkSamples: 50, ChunkDelayP99MS: 0.1},
	}
	var rep BenchReport
	for _, name := range []string{"stream-pass", "stream-guard", "stream-translate", "nonstream-pass", "agents", "stream-hook-gate", "stream-hook-transform", "stream-hook-tap", "agents-hook-gate"} {
		sc := ScenarioSummary{Name: name, IntervalMS: 10, Concurrency: 80, Runs: []RunPair{pair, pair, pair}}
		if name == "agents" {
			sc.PeakTotalRSSMB = MetricSummary{Median: 60}
		}
		rep.Scenarios = append(rep.Scenarios, sc)
	}
	rep.Footprint.IdleBefore = IdleSnapshot{Measured: true, Processes: []ProcessRSS{{Name: "total", RSSMB: 40}}}
	rep.ProviderIdle = providerIdleReport(12, 0, 36)
	return &rep
}

func providerIdleReport(installedHealthzMS float64, extensions int, installedRSSMB float64) *ProviderIdleSummary {
	series := func(healthzMS float64, extensions int, rssMB float64) IdleSeries {
		var samples []IdleSample
		for i := 0; i < 3; i++ {
			samples = append(samples, IdleSample{HealthzMS: healthzMS, TreeProcs: 1 + extensions, Extensions: extensions, RSSMB: rssMB})
		}
		return summarizeIdle(samples)
	}
	return &ProviderIdleSummary{
		Measured:  true,
		Providers: []string{"pluxy/a", "pluxy/b"},
		Starts:    3,
		Baseline:  series(10, 0, 30),
		Installed: series(installedHealthzMS, extensions, installedRSSMB),
	}
}

func gateByName(t *testing.T, gates []GateResult, name string) GateResult {
	t.Helper()
	for _, g := range gates {
		if g.Name == name {
			return g
		}
	}
	t.Fatalf("no gate %q in %+v", name, gates)
	return GateResult{}
}

func TestCheckGatesPassOnFullMeasurement(t *testing.T) {
	for _, g := range EvaluateCheckGates(gateReport()) {
		if !g.Passed {
			t.Errorf("gate %q failed on a fully measured report: %+v", g.Name, g)
		}
	}
}

func TestCheckGatesUnsampledFootprint(t *testing.T) {
	names := []string{"idle RSS (core + extensions)", "agents RSS per open stream"}
	for _, tc := range []struct {
		os   string
		pass bool
	}{{"linux", false}, {"darwin", true}, {"windows", true}} {
		old := hostOS
		hostOS = tc.os
		rep := gateReport()
		rep.Footprint.IdleBefore = IdleSnapshot{}
		gates := EvaluateCheckGates(rep)
		hostOS = old
		for _, name := range names {
			g := gateByName(t, gates, name)
			if g.Passed != tc.pass {
				t.Errorf("%s: gate %q Passed = %v, want %v (%q)", tc.os, name, g.Passed, tc.pass, g.Value)
			}
			if !strings.HasPrefix(g.Value, "not measured") {
				t.Errorf("%s: gate %q value %q does not say it was not measured", tc.os, name, g.Value)
			}
		}
	}
}

func TestChunkGatesHoldTheProxyToItsRunner(t *testing.T) {
	for _, tc := range []struct {
		name          string
		direct, proxy float64
		pass          bool
	}{
		{"a usual runner", 0.10, 0.33, true},
		{"a slow runner, as one queue run measured", 0.814, 3.338, true},
		{"a slower proxy on a usual runner", 0.10, 1.25, false},
		{"a slower proxy on a slow runner", 0.814, 5.5, false},
		{"no direct chunks", 0, 1.25, false},
	} {
		rep := gateReport()
		for i := range rep.Scenarios {
			for j := range rep.Scenarios[i].Runs {
				rep.Scenarios[i].Runs[j].Direct.ChunkDelayP99MS = tc.direct
				rep.Scenarios[i].Runs[j].Proxy.ChunkDelayP99MS = tc.proxy
			}
		}
		gates := EvaluateCheckGates(rep)
		for _, name := range []string{"stream-pass chunk delay p99 fraction", "stream-translate chunk delay p99 fraction"} {
			if g := gateByName(t, gates, name); g.Passed != tc.pass {
				t.Errorf("%s: %q Passed = %v, want %v (%s against %s)", tc.name, name, g.Passed, tc.pass, g.Value, g.Budget)
			}
		}
	}
}

func TestCheckGatesNoChunksRecorded(t *testing.T) {
	rep := gateReport()
	for i := range rep.Scenarios {
		if rep.Scenarios[i].Name == "stream-pass" {
			rep.Scenarios[i].Runs[1].Proxy.ChunkSamples = 0
			rep.Scenarios[i].Runs[1].Proxy.ChunkDelayP99MS = 0
		}
	}
	gates := EvaluateCheckGates(rep)
	if g := gateByName(t, gates, "stream-pass chunk delay p99 fraction"); g.Passed {
		t.Errorf("stream-pass chunk gate passed with a run that recorded no chunks: %+v", g)
	}
	if g := gateByName(t, gates, "stream-translate chunk delay p99 fraction"); !g.Passed {
		t.Errorf("stream-translate chunk gate failed though every run recorded chunks: %+v", g)
	}
}

func TestProviderIdleGates(t *testing.T) {
	const (
		extName     = "extension processes, every provider installed, no request (hard)"
		healthzName = "healthz after exec, every provider installed"
		rssName     = "idle RSS, every provider installed"
	)
	for _, tc := range []struct {
		name                  string
		healthzMS             float64
		extensions            int
		rssMB                 float64
		ext, healthz, rssPass bool
	}{
		{"at the baseline", 10, 0, 30, true, true, true},
		{"at the limits", 25, 0, 40, true, true, true},
		{"a provider running", 10, 1, 30, false, true, true},
		{"a slow start", 25.5, 0, 30, true, false, true},
		{"a heavy core", 10, 0, 40.5, true, true, false},
	} {
		gates := providerIdleGates(providerIdleReport(tc.healthzMS, tc.extensions, tc.rssMB))
		for name, want := range map[string]bool{extName: tc.ext, healthzName: tc.healthz, rssName: tc.rssPass} {
			if g := gateByName(t, gates, name); g.Passed != want {
				t.Errorf("%s: %q Passed = %v, want %v (%s against %s)", tc.name, name, g.Passed, want, g.Value, g.Budget)
			}
		}
	}
}

func TestProviderHealthzGateTakesEachCasesFastestStart(t *testing.T) {
	const healthzName = "healthz after exec, every provider installed"
	starts := func(healthzMS ...float64) IdleSeries {
		var samples []IdleSample
		for _, ms := range healthzMS {
			samples = append(samples, IdleSample{HealthzMS: ms, TreeProcs: 1, RSSMB: 30})
		}
		return summarizeIdle(samples)
	}
	for _, tc := range []struct {
		name                string
		baseline, installed IdleSeries
		pass                bool
	}{
		{"slow moments on the runner", starts(10, 900, 11, 4000, 10), starts(12, 5000, 6000, 7000, 12), true},
		{"every start slow", starts(10, 10, 10, 10, 10), starts(26, 30, 5000, 27, 26), false},
	} {
		rep := &ProviderIdleSummary{Measured: true, Providers: []string{"pluxy/a"}, Starts: 5, Baseline: tc.baseline, Installed: tc.installed}
		if g := gateByName(t, providerIdleGates(rep), healthzName); g.Passed != tc.pass {
			t.Errorf("%s: Passed = %v, want %v (%s against %s)", tc.name, g.Passed, tc.pass, g.Value, g.Budget)
		}
	}
}

func TestProviderIdleGatesUnmeasured(t *testing.T) {
	for _, tc := range []struct {
		os   string
		pass bool
	}{{"linux", false}, {"darwin", true}, {"windows", true}} {
		old := hostOS
		hostOS = tc.os
		gates := providerIdleGates(&ProviderIdleSummary{})
		hostOS = old
		if len(gates) != 3 {
			t.Fatalf("%s: %d gates, want 3", tc.os, len(gates))
		}
		for _, g := range gates {
			if g.Passed != tc.pass || !strings.HasPrefix(g.Value, "not measured") {
				t.Errorf("%s: gate %q = %+v, want Passed %v and a value that says not measured", tc.os, g.Name, g, tc.pass)
			}
		}
	}
}

func TestNoProviderIdleNoProviderGates(t *testing.T) {
	rep := gateReport()
	rep.ProviderIdle = nil
	for _, g := range EvaluateCheckGates(rep) {
		if strings.Contains(g.Name, "every provider installed") {
			t.Errorf("gate %q without a provider idle measurement", g.Name)
		}
	}
}

func TestReadProviderIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "index.json")
	index := `{"registry_version":0,"packages":{
		"pluxy/zeta":{"kind":"provider","kinds":["provider"]},
		"pluxy/alpha":{"kind":"provider","kinds":["provider"]},
		"pluxy/both":{"kind":"client","kinds":["client","provider"]},
		"pluxy/setup":{"kind":"client","kinds":["client"]},
		"pluxy/themes":{"kinds":["theme"]}}}`
	if err := os.WriteFile(path, []byte(index), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := readProviderIDs(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"pluxy/alpha", "pluxy/both", "pluxy/zeta"}
	if !slices.Equal(got, want) {
		t.Errorf("readProviderIDs = %v, want %v", got, want)
	}
	if err := os.WriteFile(path, []byte(`{"packages":{"pluxy/setup":{"kind":"client"}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readProviderIDs(path); err == nil {
		t.Error("an index with no provider: want an error")
	}
}

func TestRenderProviderIdle(t *testing.T) {
	var b strings.Builder
	renderProviderIdle(&b, providerIdleReport(12, 0, 36))
	for _, want := range []string{"## Idle with every provider installed", "pluxy/a, pluxy/b", "Extension processes", "Exec to first 200 from /healthz"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("report lacks %q:\n%s", want, b.String())
		}
	}
}

func TestSampleFromSnapshotCountsExtensionProcesses(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = child.Process.Kill()
		_ = child.Wait()
	}()
	snap := MeasureIdleRSS(os.Getpid())
	if !snap.Measured {
		t.Fatal("own process tree not measured")
	}
	got := sampleFromSnapshot(snap, os.Getpid())
	if got.Extensions != 1 || got.TreeProcs != 2 || !slices.Contains(got.Children, "sleep") {
		t.Errorf("sample = %+v, want the sleep child counted as one extension process in a tree of 2", got)
	}
	if got.RSSMB <= 0 {
		t.Errorf("sample RSS = %v, want > 0", got.RSSMB)
	}
}
