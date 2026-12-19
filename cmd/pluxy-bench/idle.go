package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/sdk/bounded"
)

const (
	idleStarts       = 5
	idleKindProvider = "provider"
)

type IdleSample struct {
	HealthzMS  float64  `json:"healthz_ms"`
	TreeProcs  int      `json:"tree_processes"`
	Extensions int      `json:"extension_processes"`
	RSSMB      float64  `json:"rss_mb"`
	Children   []string `json:"children,omitempty"`
}

type IdleSeries struct {
	Samples    []IdleSample  `json:"samples"`
	HealthzMS  MetricSummary `json:"healthz_ms"`
	TreeProcs  MetricSummary `json:"tree_processes"`
	Extensions MetricSummary `json:"extension_processes"`
	RSSMB      MetricSummary `json:"rss_mb"`
}

type ProviderIdleSummary struct {
	Measured  bool       `json:"measured"`
	Providers []string   `json:"providers,omitempty"`
	Starts    int        `json:"starts,omitempty"`
	Baseline  IdleSeries `json:"baseline"`
	Installed IdleSeries `json:"installed"`
}

func summarizeIdle(samples []IdleSample) IdleSeries {
	var healthz, tree, ext, rss []float64
	for _, s := range samples {
		healthz = append(healthz, s.HealthzMS)
		tree = append(tree, float64(s.TreeProcs))
		ext = append(ext, float64(s.Extensions))
		rss = append(rss, s.RSSMB)
	}
	return IdleSeries{
		Samples:    samples,
		HealthzMS:  Summarize(healthz),
		TreeProcs:  Summarize(tree),
		Extensions: Summarize(ext),
		RSSMB:      Summarize(rss),
	}
}

type idleSite struct {
	root       string
	configPath string
	home       string
	mgmtKey    string
}

func newIdleSite(parent, name string) (*idleSite, error) {
	root := filepath.Join(parent, name)
	home := filepath.Join(root, "home")
	cfgDir := filepath.Join(root, "core")
	for _, d := range []string{home, filepath.Join(home, "pluxy-home"), cfgDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	key := make([]byte, 16)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	s := &idleSite{
		root:       root,
		configPath: filepath.Join(cfgDir, "config.json"),
		home:       home,
		mgmtKey:    hex.EncodeToString(key),
	}
	cfg, err := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{benchClientKey},
		"management_key": s.mgmtKey,
	})
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(s.configPath, cfg, 0o600); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *idleSite) env() []string {
	xdg := filepath.Join(s.home, ".xdg")
	return []string{
		"HOME=" + s.home,
		"USERPROFILE=" + s.home,
		"XDG_CONFIG_HOME=" + filepath.Join(xdg, "config"),
		"XDG_DATA_HOME=" + filepath.Join(xdg, "data"),
		"XDG_STATE_HOME=" + filepath.Join(xdg, "state"),
		"XDG_CACHE_HOME=" + filepath.Join(xdg, "cache"),
		"PLUXY_HOME=" + filepath.Join(s.home, "pluxy-home"),
		"CODEX_HOME=" + filepath.Join(s.home, ".codex"),
	}
}

func (s *idleSite) start(coreBin string) (*coreProcess, error) {
	return startCoreProcess(coreBin, s.configPath, s.env())
}

func packProviders(moduleRoot, binDir, coreBin string) (string, []string, error) {
	dir := filepath.Join(binDir, "idle")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", nil, err
	}
	packBin := filepath.Join(binDir, binaryName("pluxy-pack"))
	build := exec.Command("go", "build", "-buildvcs=false", "-o", packBin, "./cmd/pluxy-pack")
	build.Dir = moduleRoot
	if out, err := build.CombinedOutput(); err != nil {
		return "", nil, fmt.Errorf("building ./cmd/pluxy-pack: %w\n%s", err, out)
	}
	pack := exec.Command(packBin, "-out", dir)
	pack.Dir = moduleRoot
	if out, err := pack.CombinedOutput(); err != nil {
		return "", nil, fmt.Errorf("pluxy-pack: %w\n%s", err, out)
	}
	ids, err := readProviderIDs(filepath.Join(dir, "bundled", "index.json"))
	if err != nil {
		return "", nil, err
	}
	idleCore := filepath.Join(dir, binaryName("pluxy"))
	if err := copyExecutable(coreBin, idleCore); err != nil {
		return "", nil, err
	}
	return idleCore, ids, nil
}

func readProviderIDs(indexPath string) ([]string, error) {
	b, err := os.ReadFile(indexPath)
	if err != nil {
		return nil, err
	}
	var ix struct {
		Packages map[string]struct {
			Kind  string   `json:"kind"`
			Kinds []string `json:"kinds"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(b, &ix); err != nil {
		return nil, fmt.Errorf("%s: %w", indexPath, err)
	}
	var ids []string
	for id, p := range ix.Packages {
		if p.Kind == idleKindProvider || slices.Contains(p.Kinds, idleKindProvider) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%s lists no provider", indexPath)
	}
	slices.Sort(ids)
	return ids, nil
}

func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func installProviders(ctx context.Context, site *idleSite, coreBin string, ids []string) error {
	proc, err := site.start(coreBin)
	if err != nil {
		return err
	}
	defer proc.Stop()
	client := &http.Client{Timeout: 2 * time.Minute}
	defer client.CloseIdleConnections()
	for _, id := range ids {
		body, err := json.Marshal(map[string]any{"id": id, "enable": true, "allow_unverified": true})
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, proc.BaseURL+"/v0/management/packages", bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+site.mgmtKey)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("installing %s: %w", id, err)
		}
		reply, _ := bounded.ReadAll(resp.Body, 1<<16)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return fmt.Errorf("installing %s: status %d: %s", id, resp.StatusCode, strings.TrimSpace(string(reply)))
		}
	}
	return nil
}

func timeToHealthz(ctx context.Context, proc *coreProcess) (time.Duration, error) {
	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{DisableKeepAlives: true},
	}
	defer client.CloseIdleConnections()
	deadline := time.Now().Add(15 * time.Second)
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, proc.BaseURL+"/healthz", nil)
		if err != nil {
			return 0, err
		}
		resp, err := client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return time.Since(proc.ExecAt), nil
			}
			err = fmt.Errorf("status %d", resp.StatusCode)
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("no 200 from /healthz within 15 s: %w", err)
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}

func measureIdleStart(ctx context.Context, site *idleSite, coreBin string, settle time.Duration) (IdleSample, error) {
	proc, err := site.start(coreBin)
	if err != nil {
		return IdleSample{}, err
	}
	defer proc.Stop()
	took, err := timeToHealthz(ctx, proc)
	if err != nil {
		return IdleSample{}, err
	}
	select {
	case <-time.After(settle):
	case <-ctx.Done():
		return IdleSample{}, ctx.Err()
	}
	snap := MeasureIdleRSS(proc.PID)
	if !snap.Measured {
		return IdleSample{}, errors.New("the core's process tree could not be read")
	}
	sample := sampleFromSnapshot(snap, proc.PID)
	sample.HealthzMS = float64(took) / float64(time.Millisecond)
	return sample, nil
}

func sampleFromSnapshot(snap IdleSnapshot, corePID int) IdleSample {
	sample := IdleSample{RSSMB: TotalRSSMB(snap.Processes)}
	for _, p := range snap.Processes {
		if p.PID <= 0 {
			continue
		}
		sample.TreeProcs++
		if p.PID != corePID {
			sample.Extensions++
			sample.Children = append(sample.Children, p.Name)
		}
	}
	return sample
}

func warmUp(ctx context.Context, site *idleSite, coreBin string, settle time.Duration) error {
	proc, err := site.start(coreBin)
	if err != nil {
		return err
	}
	defer proc.Stop()
	if _, err := timeToHealthz(ctx, proc); err != nil {
		return err
	}
	select {
	case <-time.After(settle):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func MeasureProviderIdle(ctx context.Context, moduleRoot, binDir, coreBin string, starts int, settle time.Duration) (*ProviderIdleSummary, error) {
	if runtime.GOOS != "linux" {
		return &ProviderIdleSummary{}, nil
	}
	idleCore, ids, err := packProviders(moduleRoot, binDir, coreBin)
	if err != nil {
		return nil, err
	}
	sitesDir, err := os.MkdirTemp("", "pluxy-bench-idle-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(sitesDir)
	installed, err := newIdleSite(sitesDir, "installed")
	if err != nil {
		return nil, err
	}
	baseline, err := newIdleSite(sitesDir, "baseline")
	if err != nil {
		return nil, err
	}
	if err := installProviders(ctx, installed, idleCore, ids); err != nil {
		return nil, err
	}
	if err := warmUp(ctx, baseline, idleCore, settle); err != nil {
		return nil, fmt.Errorf("first start of the core with no packages: %w", err)
	}

	var baselineSamples, installedSamples []IdleSample
	for i := 0; i < starts; i++ {
		order := []*idleSite{baseline, installed}
		if i%2 == 1 {
			order = []*idleSite{installed, baseline}
		}
		for _, site := range order {
			sample, err := measureIdleStart(ctx, site, idleCore, settle)
			if err != nil {
				return nil, fmt.Errorf("idle start %d: %w", i+1, err)
			}
			if site == installed {
				installedSamples = append(installedSamples, sample)
			} else {
				baselineSamples = append(baselineSamples, sample)
			}
		}
	}
	return &ProviderIdleSummary{
		Measured:  true,
		Providers: ids,
		Starts:    starts,
		Baseline:  summarizeIdle(baselineSamples),
		Installed: summarizeIdle(installedSamples),
	}, nil
}

func renderProviderIdle(b *strings.Builder, p *ProviderIdleSummary) {
	b.WriteString("## Idle with every provider installed\n\n")
	if !p.Measured {
		b.WriteString("- not measured\n\n")
		return
	}
	fmt.Fprintf(b, "- **Providers installed (%d):** %s\n", len(p.Providers), strings.Join(p.Providers, ", "))
	fmt.Fprintf(b, "- **Starts of each case:** %d, each measured after the idle settle, with no request sent\n\n", p.Starts)
	b.WriteString("| Metric | No packages | Every provider installed |\n")
	b.WriteString("| --- | --- | --- |\n")
	fmt.Fprintf(b, "| Exec to first 200 from /healthz (ms) | %s | %s |\n",
		FormatSummary(p.Baseline.HealthzMS, 2), FormatSummary(p.Installed.HealthzMS, 2))
	fmt.Fprintf(b, "| Processes in core's tree | %s | %s |\n",
		FormatSummary(p.Baseline.TreeProcs, 0), FormatSummary(p.Installed.TreeProcs, 0))
	fmt.Fprintf(b, "| Extension processes | %s | %s |\n",
		FormatSummary(p.Baseline.Extensions, 0), FormatSummary(p.Installed.Extensions, 0))
	fmt.Fprintf(b, "| Idle RSS, core's tree (MB) | %s | %s |\n\n",
		FormatSummary(p.Baseline.RSSMB, 2), FormatSummary(p.Installed.RSSMB, 2))
}
