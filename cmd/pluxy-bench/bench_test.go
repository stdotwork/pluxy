package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/stdotwork/pluxy/internal/server"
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

func TestExtractReplySize(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{"absent", `{"content":"bm-req:00000001;"}`, 0},
		{"present", `{"content":"bm-req:00000001; bm-size:104857600;"}`, 104857600},
		{"not a number", `bm-size:abc;`, 0},
		{"unterminated", `bm-size:123`, 0},
		{"zero", `bm-size:0;`, 0},
		{"over the cap", `bm-size:2147483648;`, 0},
	} {
		if got := extractReplySize([]byte(tc.body)); got != tc.want {
			t.Errorf("%s: extractReplySize = %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestReplySizeTokenInTemplates(t *testing.T) {
	for name, build := range map[string]func(string, bool, int, int) (*RequestTemplate, error){
		"messages": BuildMessagesTemplate,
		"chat":     BuildChatTemplate,
	} {
		sized, err := build("m", false, 2, 5000)
		if err != nil {
			t.Fatal(err)
		}
		if got := extractReplySize(sized.Materialize("0000000a")); got != 5000 {
			t.Errorf("%s: sized request carries size %d, want 5000", name, got)
		}
		plain, err := build("m", false, 2, 0)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(plain.raw, bmSizePrefix) {
			t.Errorf("%s: a request without a reply size carries a bm-size token", name)
		}
		if got := extractReqID(sized.Materialize("0000000a")); got != "0000000a" {
			t.Errorf("%s: request id = %q after the size token was added", name, got)
		}
	}
}

func TestMockSizedReplyIsExactAndFaithful(t *testing.T) {
	mock, err := StartMock("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer mock.Close()
	const size = 300_000
	for _, tc := range []struct {
		path  string
		build func(string, bool, int, int) (*RequestTemplate, error)
	}{
		{"/v1/messages", BuildMessagesTemplate},
		{"/v1/chat/completions", BuildChatTemplate},
	} {
		tmpl, err := tc.build("m", false, 2, size)
		if err != nil {
			t.Fatal(err)
		}
		reqID := nextReqID()
		resp, err := http.Post(mock.RootURL()+tc.path, "application/json", bytes.NewReader(tmpl.Materialize(reqID)))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if !json.Valid(raw) {
			t.Fatalf("%s: the reply is not valid JSON", tc.path)
		}
		text := extractNonStreamText(raw)
		if len(text) != size {
			t.Errorf("%s: reply text is %d bytes, want %d", tc.path, len(text), size)
		}
		markers := ScanMarkers([]byte(text))
		if len(markers) != 1 || markers[0].ReqID != reqID || markers[0].Seq != 0 {
			t.Errorf("%s: markers = %+v, want one for %s", tc.path, markers, reqID)
		}
		_, expected, ok := mock.TakeRecord(reqID)
		if !ok || expected != text {
			t.Errorf("%s: recorded expected text differs from the reply (recorded %v, %d bytes)", tc.path, ok, len(expected))
		}
	}
}

func TestReplyFillerIsCachedPerSize(t *testing.T) {
	a, b := replyFiller(1000), replyFiller(1000)
	if len(a) != 1000 || unsafe.StringData(a) != unsafe.StringData(b) {
		t.Fatalf("filler of 1000 bytes not cached: len %d", len(a))
	}
	if strings.Contains(a, "bm:") || strings.ContainsAny(a, `"\\`) {
		t.Fatal("filler would be read as a marker or needs JSON escaping")
	}
}

func TestOptInScenariosAreNotDefault(t *testing.T) {
	for _, s := range buildScenarios(false, 100, map[string]bool{}, 0, 0, 0, 0, 0) {
		if isOptInScenario(s.Name) {
			t.Errorf("%s is in the default list", s.Name)
		}
	}
	for _, s := range buildScenarios(true, 100, map[string]bool{}, 0, 0, 0, 0, 0) {
		if isOptInScenario(s.Name) {
			t.Errorf("%s is in the check list", s.Name)
		}
	}
	if _, err := filterScenarios(buildScenarios(false, 100, map[string]bool{}, 0, 0, 0, 0, 0), "first-burst"); err == nil {
		t.Error("first-burst selectable without opt-in specs")
	}
	got := optInScenarios(7, 100)
	byName := map[string]ScenarioSpec{}
	for _, s := range got {
		byName[s.Name] = s
	}
	if s := byName["large-reply"]; s.Stream || s.Translate || s.Concurrency != 1 || s.Requests != 1 || s.ReplyBytes != 7<<20 {
		t.Errorf("large-reply = %+v", s)
	}
	if s := byName["large-reply-translate"]; s.Stream || !s.Translate || s.ReplyBytes != 7<<20 {
		t.Errorf("large-reply-translate = %+v", s)
	}
	for name, start := range map[string]proxyStart{"first-burst": startFresh, "idle-burst": startAfterIdle} {
		s := byName[name]
		if !s.Stream || s.Concurrency != 80 || s.Requests != 80 || s.TTFT != 300*time.Millisecond || s.Chunks != 100 || s.Interval != 30*time.Millisecond || s.Start != start {
			t.Errorf("%s = %+v", name, s)
		}
		if !s.reportsTTFTMax() {
			t.Errorf("%s does not report the max TTFT", name)
		}
	}
}

func TestCheckBurstFlags(t *testing.T) {
	ok := func(replyMB int, settle, idleWait time.Duration, url, cmd string, pid int) error {
		return checkBurstFlags(replyMB, settle, idleWait, url, cmd, pid)
	}
	if err := ok(100, 2*time.Second, 8*time.Second, "", "", 0); err != nil {
		t.Errorf("defaults: %v", err)
	}
	if err := ok(100, 2*time.Second, 8*time.Second, "http://127.0.0.1:1", "exec x", 0); err != nil {
		t.Errorf("-proxy-cmd with -proxy-url: %v", err)
	}
	for name, err := range map[string]error{
		"reply 0":          ok(0, 0, 8*time.Second, "", "", 0),
		"reply too big":    ok(maxReplyMB+1, 0, 8*time.Second, "", "", 0),
		"negative settle":  ok(1, -time.Second, 8*time.Second, "", "", 0),
		"no idle wait":     ok(1, 0, 0, "", "", 0),
		"cmd without url":  ok(1, 0, 8*time.Second, "", "exec x", 0),
		"cmd with the pid": ok(1, 0, 8*time.Second, "http://127.0.0.1:1", "exec x", 7),
	} {
		if err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
}

func TestValidateOptInScenarios(t *testing.T) {
	burst := optInScenarios(1, 100)
	first, idle := burst[2], burst[3]
	for _, tc := range []struct {
		name      string
		specs     []ScenarioSpec
		set       map[string]bool
		ownPluxy  bool
		cmd, goos string
		wantErr   bool
	}{
		{"first-burst on bench pluxy", []ScenarioSpec{first}, nil, true, "", "linux", false},
		{"first-burst on an external proxy alone", []ScenarioSpec{first}, nil, false, "", "linux", true},
		{"first-burst with -proxy-cmd", []ScenarioSpec{first}, nil, false, "exec x", "linux", false},
		{"idle-burst on an external proxy", []ScenarioSpec{idle}, nil, false, "", "darwin", false},
		{"idle-burst on bench pluxy off Linux", []ScenarioSpec{idle}, nil, true, "", "darwin", true},
		{"-requests with a burst", []ScenarioSpec{first}, map[string]bool{"requests": true}, true, "", "linux", true},
		{"-requests with a default scenario", []ScenarioSpec{{Name: "stream-pass"}}, map[string]bool{"requests": true}, true, "", "linux", false},
	} {
		err := validateOptInScenarios(tc.specs, tc.set, tc.ownPluxy, tc.cmd, tc.goos)
		if (err != nil) != tc.wantErr {
			t.Errorf("%s: err = %v, want error %v", tc.name, err, tc.wantErr)
		}
	}
}

func TestBenchCoreConfigsTurnCatalogueRefreshOff(t *testing.T) {
	idle, err := newIdleSite(t.TempDir(), "installed")
	if err != nil {
		t.Fatal(err)
	}
	writers := map[string]func(path string) error{
		"default": func(path string) error {
			_, err := writeCoreConfig(path, "manifest.json", "http://mock/v1")
			return err
		},
		"idle stop": func(path string) error {
			_, err := writeCoreConfigWithIdleStop(path, "manifest.json", "http://mock/v1", 4000)
			return err
		},
		"claude": func(path string) error {
			_, err := writeCoreConfigFor(path, map[string]any{"manifest": "claude.json"})
			return err
		},
	}
	paths := map[string]string{"provider idle": idle.configPath}
	for name, write := range writers {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := write(path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		paths[name] = path
	}
	for name, path := range paths {
		cfg, err := server.LoadConfig(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if cfg.Models.CatalogueRefreshOn() {
			t.Errorf("%s: the core this config starts would fetch the models.dev catalogue", name)
		}
	}
}

func TestCoreConfigIdleStop(t *testing.T) {
	read := func(idleStopMS int64) map[string]any {
		path := filepath.Join(t.TempDir(), "config.json")
		if _, err := writeCoreConfigWithIdleStop(path, "manifest.json", "http://mock/v1", idleStopMS); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg struct {
			Extension map[string]any `json:"extension"`
		}
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg.Extension
	}
	if got := read(4000)["idle_stop_ms"]; got != float64(4000) {
		t.Errorf("idle_stop_ms = %v, want 4000", got)
	}
	if _, has := read(0)["idle_stop_ms"]; has {
		t.Error("the default config sets idle_stop_ms")
	}
}

func TestReplyPeakOfOwnProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	probe := startReplyPeak(os.Getpid())
	got := probe.finish(1 << 20)
	if len(got.Processes) != 1 || got.Processes[0].PID != os.Getpid() {
		t.Fatalf("processes = %+v, want this process alone", got.Processes)
	}
	p := got.Processes[0]
	if p.NotRead || p.PeakMiB <= 0 || p.PeakMiB < p.RSSMiB-1 {
		t.Errorf("row = %+v, want a read peak not below the RSS", p)
	}
	if want := p.PeakMiB / 1; p.PeakPerReply < want-0.01 || p.PeakPerReply > want+0.01 {
		t.Errorf("peak per reply = %v, want %v for a 1 MiB reply", p.PeakPerReply, want)
	}
}

func TestRenderReplyPeaksSaysWhenPeakWasNotReset(t *testing.T) {
	sc := ScenarioSummary{Name: "large-reply", ReplyBytes: 100 << 20, Runs: []RunPair{{RunIndex: 1, Proxy: SideRunResult{ReplyPeak: &ReplyPeak{
		ReplyBytes: 100 << 20,
		Processes: []ReplyPeakProcess{
			{Name: "pluxy", PID: 10, PeakMiB: 250, RSSMiB: 120, PeakPerReply: 2.5, PeakNotReset: true},
			{Name: "openai-compatible", PID: 11, PeakMiB: 90, RSSMiB: 40, PeakPerReply: 0.9, StartedDuringRequest: true},
			{Name: "gone", PID: 12, NotRead: true},
		},
	}}}}}
	var b strings.Builder
	renderReplyPeaks(&b, sc)
	for _, want := range []string{"100.0 MiB reply", "| 1 | pluxy | 10 | 250.0 | 2.50x | 120.0 |", "peak not reset", "started during the request", "not read"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("table lacks %q:\n%s", want, b.String())
		}
	}
}
