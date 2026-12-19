package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	maxReplyMB          = 1024
	burstSize           = 80
	externalReadyWindow = 30 * time.Second
)

func (s proxyStart) String() string {
	switch s {
	case startFresh:
		return "fresh proxy"
	case startAfterIdle:
		return "after idle"
	}
	return ""
}

func optInScenarios(replyMB, bodyKB int) []ScenarioSpec {
	burst := func(name string, start proxyStart) ScenarioSpec {
		return ScenarioSpec{
			Name:        name,
			Stream:      true,
			Concurrency: burstSize,
			Requests:    burstSize,
			BodyKB:      bodyKB,
			TTFT:        300 * time.Millisecond,
			Chunks:      100,
			Interval:    30 * time.Millisecond,
			Start:       start,
		}
	}
	return []ScenarioSpec{
		{Name: "large-reply", Concurrency: 1, Requests: 1, BodyKB: bodyKB, ReplyBytes: replyMB << 20, Start: startFresh},
		{Name: "large-reply-translate", Translate: true, Concurrency: 1, Requests: 1, BodyKB: bodyKB, ReplyBytes: replyMB << 20, Start: startFresh},
		burst("first-burst", startFresh),
		burst("idle-burst", startAfterIdle),
	}
}

func isOptInScenario(name string) bool {
	return slices.Contains([]string{"large-reply", "large-reply-translate", "first-burst", "idle-burst"}, name)
}

func applyTimingOverrides(specs []ScenarioSpec, setFlags map[string]bool, ttft time.Duration, chunks int, interval, latency time.Duration) {
	for i := range specs {
		if specs[i].Stream {
			if setFlags["ttft"] {
				specs[i].TTFT = ttft
			}
			if setFlags["chunks"] {
				specs[i].Chunks = chunks
			}
			if setFlags["interval"] {
				specs[i].Interval = interval
			}
		} else if setFlags["latency"] {
			specs[i].Latency = latency
		}
	}
}

func checkBurstFlags(replyMB int, settle, idleWait time.Duration, proxyURL, proxyCmd string, proxyPID int) error {
	if replyMB < 1 || replyMB > maxReplyMB {
		return fmt.Errorf("-reply-mb must be between 1 and %d, got %d", maxReplyMB, replyMB)
	}
	if settle < 0 {
		return fmt.Errorf("-settle must not be negative, got %s", settle)
	}
	if idleWait < 2*time.Millisecond {
		return fmt.Errorf("-idle-wait must be at least 2ms (the extension stops after half of it), got %s", idleWait)
	}
	if proxyCmd != "" {
		if proxyURL == "" {
			return errors.New("-proxy-cmd needs -proxy-url, the address the proxy it starts listens on")
		}
		if proxyPID > 0 {
			return errors.New("-proxy-cmd cannot be combined with -proxy-pid: the bench measures the process it starts")
		}
	}
	return nil
}

func validateOptInScenarios(specs []ScenarioSpec, setFlags map[string]bool, benchStartsPluxy bool, proxyCmd, goos string) error {
	for _, s := range specs {
		if !isOptInScenario(s.Name) {
			continue
		}
		if setFlags["requests"] {
			return fmt.Errorf("-requests cannot be combined with %s: its request count is fixed", s.Name)
		}
		switch s.Start {
		case startFresh:
			if !benchStartsPluxy && proxyCmd == "" {
				return fmt.Errorf("%s starts a fresh proxy for every run: leave out -proxy-url so the bench starts pluxy, or give -proxy-cmd", s.Name)
			}
		case startAfterIdle:
			if benchStartsPluxy && goos != "linux" {
				return fmt.Errorf("%s checks that the extension stopped through /proc, which needs Linux", s.Name)
			}
		}
	}
	return nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type runningProxy struct {
	URL     string
	Key     string
	PID     int
	proc    *coreProcess
	cleanup func()
}

func (p *runningProxy) stop() {
	if p == nil {
		return
	}
	if p.proc != nil {
		_ = p.proc.Stop()
	}
	if p.cleanup != nil {
		p.cleanup()
	}
}

type proxyKit struct {
	coreBin      string
	cfgPath      string
	manifestPath string
	mockBaseURL  string
	scratchDir   string
	externalCmd  string
	externalURL  string
	externalKey  string
	claude       string
	claudeModel  string
}

func (k *proxyKit) startMatching(ctx context.Context) (*runningProxy, error) {
	if k.externalCmd != "" {
		proc, err := startExternalProxy(ctx, k.externalCmd, k.externalURL, k.externalKey)
		if err != nil {
			return nil, err
		}
		return &runningProxy{URL: k.externalURL, Key: k.externalKey, PID: proc.PID, proc: proc}, nil
	}
	if k.coreBin == "" {
		return nil, errors.New("the bench has no proxy to start: no pluxy build and no -proxy-cmd")
	}
	dir, err := k.cloneCoreDir()
	if err != nil {
		return nil, err
	}
	proc, err := startCoreProcess(k.coreBin, filepath.Join(dir, "config.json"), nil)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	return &runningProxy{URL: proc.BaseURL, Key: benchClientKey, PID: proc.PID, proc: proc, cleanup: func() { _ = os.RemoveAll(dir) }}, nil
}

func (k *proxyKit) cloneCoreDir() (string, error) {
	dir, err := os.MkdirTemp(k.scratchDir, "fresh-")
	if err != nil {
		return "", err
	}
	cfg, err := os.ReadFile(k.cfgPath)
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), cfg, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	if err := copyTree(filepath.Join(filepath.Dir(k.cfgPath), "state"), filepath.Join(dir, "state")); err != nil {
		_ = os.RemoveAll(dir)
		return "", fmt.Errorf("copying the main core's state folder: %w", err)
	}
	return dir, nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
}

func (k *proxyKit) startIdleCore(idleStop time.Duration) (*runningProxy, error) {
	dir := filepath.Join(k.scratchDir, "idle-core")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	cfgPath := filepath.Join(dir, "config.json")
	if _, err := writeCoreConfigWithIdleStop(cfgPath, k.manifestPath, k.mockBaseURL, idleStop.Milliseconds()); err != nil {
		return nil, err
	}
	proc, err := startCoreProcess(k.coreBin, cfgPath, nil)
	if err != nil {
		return nil, err
	}
	return &runningProxy{URL: proc.BaseURL, Key: benchClientKey, PID: proc.PID, proc: proc}, nil
}

type outputTail struct {
	mu  sync.Mutex
	buf []byte
}

const outputTailBytes = 4096

func (t *outputTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > outputTailBytes {
		t.buf = t.buf[len(t.buf)-outputTailBytes:]
	}
	return len(p), nil
}

func (t *outputTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.TrimSpace(t.buf))
}

func startExternalProxy(ctx context.Context, command, baseURL, key string) (*coreProcess, error) {
	cmd := exec.Command("sh", "-c", command)
	tail := &outputTail{}
	cmd.Stdout = tail
	cmd.Stderr = tail
	execAt := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting -proxy-cmd: %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	proc := &coreProcess{
		BaseURL: baseURL,
		PID:     cmd.Process.Pid,
		ExecAt:  execAt,
		cmd:     cmd,
		exited:  exited,
	}

	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.NewTimer(externalReadyWindow)
	defer deadline.Stop()
	for {
		if proxyAnswersModels(ctx, client, baseURL, key) {
			proc.ListenAt = time.Now()
			return proc, nil
		}
		select {
		case <-exited:
			return nil, fmt.Errorf("-proxy-cmd exited before %s/v1/models answered 200:\n%s", baseURL, tail.String())
		case <-ctx.Done():
			_ = proc.Stop()
			return nil, ctx.Err()
		case <-deadline.C:
			_ = proc.Stop()
			return nil, fmt.Errorf("%s/v1/models did not answer 200 within %s of starting -proxy-cmd:\n%s", baseURL, externalReadyWindow, tail.String())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func proxyAnswersModels(ctx context.Context, client *http.Client, baseURL, key string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/models", nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

type benchRunner struct {
	kit         *proxyKit
	mock        *MockServer
	shared      *runningProxy
	idleCore    *runningProxy
	claudeCore  *runningProxy
	settle      time.Duration
	idleWait    time.Duration
	idleSettle  time.Duration
	footprint   *FootprintSummary
	startsOwn   bool
	hostIsLinux bool
}

func (r *benchRunner) sharedPID() int {
	if r.shared == nil {
		return 0
	}
	return r.shared.PID
}

func (r *benchRunner) sharedProxy(ctx context.Context) (*runningProxy, error) {
	if r.shared != nil {
		return r.shared, nil
	}
	p, err := r.kit.startMatching(ctx)
	if err != nil {
		return nil, err
	}
	r.shared = p
	if r.footprint != nil && !r.footprint.IdleBefore.Measured {
		if err := sleepCtx(ctx, r.idleSettle); err != nil {
			return nil, err
		}
		r.footprint.IdleBefore = MeasureIdleRSS(p.PID)
	}
	return p, nil
}

func (r *benchRunner) releaseSharedCmd() {
	if r.kit.externalCmd != "" && r.shared != nil {
		r.shared.stop()
		r.shared = nil
	}
}

func (r *benchRunner) finishScenario(spec ScenarioSpec) {
	if spec.Start == startAfterIdle && r.idleCore != nil {
		r.idleCore.stop()
		r.idleCore = nil
	}
}

func (r *benchRunner) close() {
	r.idleCore.stop()
	r.idleCore = nil
	r.claudeCore.stop()
	r.claudeCore = nil
	if r.kit.externalCmd != "" {
		r.shared.stop()
		r.shared = nil
	}
}

func (r *benchRunner) proxySide(ctx context.Context, spec ScenarioSpec, model string) (SideRunResult, error) {
	switch spec.Start {
	case startFresh:
		return r.freshSide(ctx, spec, model)
	case startAfterIdle:
		return r.afterIdleSide(ctx, spec, model)
	}
	if spec.Claude && r.startsOwn {
		p, err := r.claudeProxy(ctx, spec, model)
		if err != nil {
			return SideRunResult{}, err
		}
		return r.measure(ctx, spec, model, p)
	}
	p, err := r.sharedProxy(ctx)
	if err != nil {
		return SideRunResult{}, err
	}
	return r.measure(ctx, spec, model, p)
}

func (r *benchRunner) freshSide(ctx context.Context, spec ScenarioSpec, model string) (SideRunResult, error) {
	r.releaseSharedCmd()
	p, err := r.kit.startMatching(ctx)
	if err != nil {
		return SideRunResult{}, err
	}
	defer p.stop()
	if err := sleepCtx(ctx, r.settle); err != nil {
		return SideRunResult{}, err
	}
	if r.startsOwn {
		if left := discoverProcessTree(p.PID); len(left) > 1 {
			return SideRunResult{}, fmt.Errorf("%s: the extension (%s, pid %d) was already running before the burst, so the burst does not start it", spec.Name, left[1].name, left[1].pid)
		}
	}
	return r.measure(ctx, spec, model, p)
}

func (r *benchRunner) afterIdleSide(ctx context.Context, spec ScenarioSpec, model string) (SideRunResult, error) {
	p, err := r.idleTarget(ctx)
	if err != nil {
		return SideRunResult{}, err
	}
	warm, err := RunSide(ctx, spec, true, p.URL, p.Key, model, r.mock)
	if err != nil {
		return SideRunResult{}, fmt.Errorf("warm-up burst: %w", err)
	}
	if warm.Errors > 0 || warm.FidelityFails > 0 {
		return SideRunResult{}, fmt.Errorf("warm-up burst: %d errors and %d fidelity failures in %d requests", warm.Errors, warm.FidelityFails, spec.Requests)
	}
	if err := sleepCtx(ctx, r.idleWait); err != nil {
		return SideRunResult{}, err
	}
	if p == r.idleCore {
		if left := discoverProcessTree(p.PID); len(left) > 1 {
			var names []string
			for _, c := range left[1:] {
				names = append(names, fmt.Sprintf("%s (pid %d)", c.name, c.pid))
			}
			return SideRunResult{}, fmt.Errorf("idle-burst: the extension still runs %s after the idle wait of %s (idle_stop_ms %d): %s",
				p.URL, r.idleWait, (r.idleWait / 2).Milliseconds(), strings.Join(names, ", "))
		}
	}
	return r.measure(ctx, spec, model, p)
}

func (r *benchRunner) claudeProxy(ctx context.Context, spec ScenarioSpec, model string) (*runningProxy, error) {
	if r.claudeCore != nil {
		return r.claudeCore, nil
	}
	p, err := r.kit.startClaudeCore()
	if err != nil {
		return nil, err
	}
	r.claudeCore = p
	if err := sleepCtx(ctx, r.idleSettle); err != nil {
		return nil, err
	}
	warm := spec
	warm.Concurrency, warm.Requests, warm.Duration = 1, 3, 0
	res, err := RunSide(ctx, warm, true, p.URL, p.Key, model, r.mock)
	if err != nil {
		return nil, fmt.Errorf("warming the Claude core: %w", err)
	}
	if res.Errors > 0 || res.FidelityFails > 0 {
		return nil, fmt.Errorf("warming the Claude core: %d errors and %d fidelity failures in %d requests", res.Errors, res.FidelityFails, warm.Requests)
	}
	return p, nil
}

func (r *benchRunner) idleTarget(ctx context.Context) (*runningProxy, error) {
	if !r.startsOwn {
		return r.sharedProxy(ctx)
	}
	if r.idleCore == nil {
		p, err := r.kit.startIdleCore(r.idleWait / 2)
		if err != nil {
			return nil, err
		}
		r.idleCore = p
	}
	return r.idleCore, nil
}

func (r *benchRunner) measure(ctx context.Context, spec ScenarioSpec, model string, p *runningProxy) (SideRunResult, error) {
	var tracker *FootprintTracker
	if p.PID > 0 {
		tracker = StartFootprintTracker(p.PID)
	}
	var peak *replyPeakProbe
	if spec.ReplyBytes > 0 && p.PID > 0 && r.hostIsLinux {
		peak = startReplyPeak(p.PID)
	}
	res, err := RunSide(ctx, spec, true, p.URL, p.Key, model, r.mock)
	if peak != nil {
		res.ReplyPeak = peak.finish(spec.ReplyBytes)
	}
	if tracker != nil {
		res.Footprint = tracker.Stop(res.Completed)
	}
	return res, err
}

func newBenchRunner(kit *proxyKit, mock *MockServer, shared *runningProxy, startsOwn bool, settle, idleWait, idleSettle time.Duration, footprint *FootprintSummary) *benchRunner {
	return &benchRunner{
		kit:         kit,
		mock:        mock,
		shared:      shared,
		settle:      settle,
		idleWait:    idleWait,
		idleSettle:  idleSettle,
		footprint:   footprint,
		startsOwn:   startsOwn,
		hostIsLinux: runtime.GOOS == "linux",
	}
}

func renderReplyPeaks(b *strings.Builder, sc ScenarioSummary) {
	var have bool
	for _, r := range sc.Runs {
		if r.Proxy.ReplyPeak != nil {
			have = true
		}
	}
	if !have {
		return
	}
	fmt.Fprintf(b, "Peak memory of the proxy while relaying one %.1f MiB reply:\n\n", float64(sc.ReplyBytes)/(1<<20))
	b.WriteString("| Run | Process | PID | Peak (MiB) | Peak / reply | RSS after (MiB) | Note |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, r := range sc.Runs {
		rp := r.Proxy.ReplyPeak
		if rp == nil {
			continue
		}
		for _, p := range rp.Processes {
			var notes []string
			if p.PeakNotReset {
				notes = append(notes, "peak not reset: clear_refs could not be written, so the peak spans the process's life")
			}
			if p.StartedDuringRequest {
				notes = append(notes, "started during the request")
			}
			if p.NotRead {
				notes = append(notes, "not read: the process was gone or its status unreadable")
				fmt.Fprintf(b, "| %d | %s | %d | - | - | - | %s |\n", r.RunIndex, p.Name, p.PID, strings.Join(notes, "; "))
				continue
			}
			fmt.Fprintf(b, "| %d | %s | %d | %.1f | %.2fx | %.1f | %s |\n", r.RunIndex, p.Name, p.PID, p.PeakMiB, p.PeakPerReply, p.RSSMiB, strings.Join(notes, "; "))
		}
	}
	b.WriteByte('\n')
}
