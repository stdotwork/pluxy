package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/usage"
	"github.com/stdotwork/pluxy/sdk/bounded"
	"github.com/stdotwork/pluxy/sdk/llm"
)

var demoPackages = []pkg{
	{id: "demo/aurora", version: "0.3.0", file: "aurora.tar.gz", title: "Aurora", summary: "Fake provider with a usage window", kind: "provider", tier: "verified"},
	{id: "demo/borealis", version: "1.2.0", file: "borealis.tar.gz", title: "Borealis", summary: "Fake provider with no usage windows", kind: "provider", tier: "verified"},
}

const (
	modelLarge     = "gpt-demo-large"
	modelMini      = "gpt-demo-mini"
	modelSonnet    = "claude-demo-sonnet"
	modelHaiku     = "claude-demo-haiku"
	modelPro       = "gemini-demo-pro"
	modelFlash     = "gemini-demo-flash"
	modelLong      = "gemini-demo-pro-preview-with-an-unusually-long-model-name-for-layout-2026-11-23-extended-context"
	chainName      = "demo-best"
	longAccount    = "alpha-shared-research-workspace-account-with-a-deliberately-very-long-name-0123456789"
	demoHoldPrompt = "[demo:hold] "
	demoRetryPause = 500 * time.Millisecond
)

type demoAccount struct {
	extension string
	entry     map[string]any
}

type demoSetup struct {
	now     time.Time
	keys    []string
	pool    bool
	history int
	dir     string
}

func demoSettings(now time.Time, extra map[string]any) map[string]any {
	s := map[string]any{
		"report_usage":        true,
		"hold_prompt":         demoHoldPrompt,
		"five_hour_resets_at": now.Add(2 * time.Hour).Unix(),
		"weekly_resets_at":    now.Add(3 * 24 * time.Hour).Unix(),
	}
	for k, v := range extra {
		s[k] = v
	}
	return s
}

func aliased(upstream, alias string) map[string]string {
	return map[string]string{"name": upstream, "alias": alias}
}

func demoKey(id string) string {
	return fmt.Sprintf("demo-%08x", crc32.ChecksumIEEE([]byte(id)))
}

func demoConfigAccounts(now time.Time) []demoAccount {
	account := func(id string, priority int, models []any, settings map[string]any) map[string]any {
		return map[string]any{
			"id": id, "priority": priority, "models": models, "settings": demoSettings(now, settings),
			"credential": map[string]any{"kind": "api_key", "api_key": demoKey(id)},
		}
	}
	return []demoAccount{
		{"demo/aurora", account("aurora-exhausted", 30, []any{modelLarge},
			map[string]any{"exhausted_until": now.Add(3 * time.Hour).Unix()})},
		{"demo/aurora", account("aurora-team", 20, []any{aliased("rate-limited", modelLarge), modelMini},
			map[string]any{"five_hour_percent": 35, "weekly_percent": 18})},
		{"demo/aurora", account("aurora-pro", 10, []any{modelLarge, modelMini},
			map[string]any{"five_hour_percent": 93, "weekly_percent": 71})},
		{"demo/borealis", account("borealis-closed", 20, []any{aliased("account-closed", modelSonnet)}, nil)},
		{"demo/borealis", account("borealis-main", 10, []any{modelSonnet, modelHaiku},
			map[string]any{"no_limits": true})},
		{"test/alpha", account(longAccount, 10, []any{modelPro, modelLong, aliased("server-error", modelFlash)},
			map[string]any{"five_hour_percent": 64, "weekly_percent": 97})},
	}
}

func demoConfig(cfg map[string]any, setup *demoSetup) {
	now := setup.now
	cfg["client_keys"] = setup.keys
	cfg["logs"] = map[string]any{"to_file": true, "request_log": true}
	exts := cfg["extensions"].(map[string]any)
	for _, a := range demoConfigAccounts(now) {
		ext, _ := exts[a.extension].(map[string]any)
		if ext == nil {
			ext = map[string]any{}
			exts[a.extension] = ext
		}
		ext["accounts"] = append(accountsOf(ext), a.entry)
	}
}

func accountsOf(ext map[string]any) []any {
	l, _ := ext["accounts"].([]any)
	return l
}

type demo struct {
	base, key string
	dir       string
	http      *http.Client
	rng       *rand.Rand
	now       time.Time
}

func seedDemo(base, key string, setup *demoSetup) error {
	d := &demo{base: base, key: key, http: &http.Client{Timeout: startTimeout}, rng: rand.New(rand.NewPCG(20261123, 7)), now: setup.now}
	if err := d.loginAccounts(); err != nil {
		return err
	}
	if err := d.call(http.MethodPut, "/chains/"+chainName, map[string]any{"steps": []any{
		map[string]any{"model": modelLarge, "provider": "demo/aurora", "accounts": []string{"aurora-exhausted"}},
		map[string]any{"model": modelHaiku, "provider": "demo/borealis"},
	}}, nil); err != nil {
		return fmt.Errorf("demo chain: %w", err)
	}
	return d.requests(setup.keys)
}

func startDemoRunning(parent context.Context, base string, keys []string) func() {
	ctx, cancel := context.WithCancel(parent)
	client := &http.Client{Transport: &http.Transport{}}
	specs := []struct {
		model        string
		keyIndex     int
		useResponses bool
	}{
		{modelLarge, 0, false},
		{modelSonnet, 1, false},
		{modelPro, 2, false},
		{modelMini, 0, true},
	}
	var wg sync.WaitGroup
	for _, sp := range specs {
		req := buildHoldRequest(sp.model, sp.useResponses)
		key := keys[sp.keyIndex%len(keys)]
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				holdStream(ctx, client, base, key, req)
				if ctx.Err() != nil {
					return
				}
				timer := time.NewTimer(demoRetryPause)
				select {
				case <-ctx.Done():
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}
	return func() {
		cancel()
		client.CloseIdleConnections()
		wg.Wait()
	}
}

func buildHoldRequest(model string, useResponses bool) clientRequest {
	text := demoHoldPrompt + "streaming demo request for " + model
	switch {
	case strings.HasPrefix(model, "claude"):
		return clientRequest{"/v1/messages", map[string]any{"model": model, "max_tokens": 256, "stream": true,
			"messages": []any{map[string]any{"role": "user", "content": text}}}}
	case strings.HasPrefix(model, "gemini"):
		return clientRequest{"/v1beta/models/" + url.PathEscape(model) + ":streamGenerateContent?alt=sse", map[string]any{
			"contents":         []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": text}}}},
			"generationConfig": map[string]any{"maxOutputTokens": 256}}}
	case useResponses:
		return clientRequest{"/v1/responses", map[string]any{"model": model, "input": text, "max_output_tokens": 256, "stream": true}}
	}
	return clientRequest{"/v1/chat/completions", map[string]any{"model": model, "max_tokens": 256, "stream": true,
		"messages": []any{map[string]any{"role": "user", "content": text}}}}
}

func holdStream(ctx context.Context, client *http.Client, base, key string, r clientRequest) {
	b, err := json.Marshal(r.body)
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+r.path, bytes.NewReader(b))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
}

func (d *demo) call(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, d.base+"/v0/management"+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, _ := bounded.ReadAll(resp.Body, 4<<20)
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: status %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(b)))
	}
	if out != nil {
		return json.Unmarshal(b, out)
	}
	return nil
}

func (d *demo) addLogin(id, extension, method string, input map[string]string, fields map[string]any) (string, error) {
	body := map[string]any{"id": id, "extension": extension, "method": method, "input": input, "settings": demoSettings(d.now, nil)}
	for k, v := range fields {
		body[k] = v
	}
	var reply struct {
		Login struct{ ID string } `json:"login"`
	}
	if err := d.call(http.MethodPost, "/accounts", body, &reply); err != nil {
		return "", fmt.Errorf("demo account %s: %w", id, err)
	}
	return reply.Login.ID, nil
}

func (d *demo) browserLogin(id, extension, code string, fields map[string]any) error {
	login, err := d.addLogin(id, extension, "browser", nil, fields)
	if err != nil {
		return err
	}
	if err := d.waitLogin(login, "pending"); err != nil {
		return err
	}
	redirect := map[string]string{"redirect_url": "https://login.example.test/callback?code=" + code}
	if err := d.call(http.MethodPost, "/logins/"+login+"/input", map[string]any{"input": redirect}, nil); err != nil {
		return fmt.Errorf("demo account %s: %w", id, err)
	}
	return d.waitLogin(login, "done")
}

func (d *demo) loginAccounts() error {
	if err := d.browserLogin("aurora-old-login", "demo/aurora", "revoked", map[string]any{"priority": 10, "models": []any{modelMini}}); err != nil {
		return err
	}
	_ = d.call(http.MethodPost, "/accounts/aurora-old-login/refresh", nil, nil)

	login, err := d.addLogin("borealis-paused", "demo/borealis", "api_key", map[string]string{"api_key": "demo-6b1d3f09", "label": "Paused account"},
		map[string]any{"priority": 10, "models": []any{modelHaiku}})
	if err != nil {
		return err
	}
	if err := d.waitLogin(login, "done"); err != nil {
		return err
	}
	return d.call(http.MethodPatch, "/accounts/borealis-paused", map[string]any{"disabled": true}, nil)
}

func (d *demo) waitLogin(login, state string) error {
	deadline := time.Now().Add(startTimeout)
	var last error
	for time.Now().Before(deadline) {
		var reply struct {
			Login struct{ State string } `json:"login"`
		}
		last = d.call(http.MethodGet, "/logins/"+login, nil, &reply)
		if last == nil {
			if reply.Login.State == state {
				return nil
			}
			last = fmt.Errorf("state %s", reply.Login.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("demo sign-in %s did not reach %s within %s (last seen: %v)", login, state, startTimeout, last)
}

type clientRequest struct {
	path string
	body map[string]any
}

var words = strings.Fields("the quick brown fox jumps over lazy dog while server routes request through account window limit " +
	"model reply stream token usage cache chain fallback cooldown quota reset panel proxy upstream client key log retry")

func (d *demo) prompt(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(words[d.rng.IntN(len(words))])
	}
	return b.String()
}

func (d *demo) build(model string, stream bool) clientRequest {
	text := d.prompt(4 + d.rng.IntN(120))
	maxTokens := []int{64, 128, 256, 512, 1024, 2048}[d.rng.IntN(6)]
	switch {
	case strings.HasPrefix(model, "claude"):
		return clientRequest{"/v1/messages", map[string]any{"model": model, "max_tokens": maxTokens, "stream": stream,
			"messages": []any{map[string]any{"role": "user", "content": text}}}}
	case strings.HasPrefix(model, "gemini"):
		method := ":generateContent"
		if stream {
			method = ":streamGenerateContent?alt=sse"
		}
		return clientRequest{"/v1beta/models/" + url.PathEscape(model) + method, map[string]any{
			"contents":         []any{map[string]any{"role": "user", "parts": []any{map[string]any{"text": text}}}},
			"generationConfig": map[string]any{"maxOutputTokens": maxTokens}}}
	case strings.HasPrefix(model, "gpt") && d.rng.IntN(3) == 0:
		return clientRequest{"/v1/responses", map[string]any{"model": model, "input": text, "max_output_tokens": maxTokens, "stream": stream}}
	}
	return clientRequest{"/v1/chat/completions", map[string]any{"model": model, "max_tokens": maxTokens, "stream": stream,
		"messages": []any{map[string]any{"role": "user", "content": text}}}}
}

func (d *demo) ask(key string, r clientRequest) (int, error) {
	return d.askPinned(key, r, "")
}

func (d *demo) askPinned(key string, r clientRequest, account string) (int, error) {
	b, err := json.Marshal(r.body)
	if err != nil {
		return 0, err
	}
	req, err := http.NewRequest(http.MethodPost, d.base+r.path, bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	if account != "" {
		req.Header.Set("X-Pluxy-Account", account)
	}
	resp, err := d.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, nil
}

func (d *demo) send(model string, key string, stream, expectFail bool) error {
	code, err := d.ask(key, d.build(model, stream))
	if err != nil {
		return fmt.Errorf("demo request for %s: %w", model, err)
	}
	if code/100 != 2 && !expectFail {
		return fmt.Errorf("demo request for %s: status %d", model, code)
	}
	return nil
}

func (d *demo) requests(keys []string) error {
	send := d.send
	for _, model := range []string{chainName, modelLarge, modelSonnet} {
		if err := send(model, keys[0], false, false); err != nil {
			return err
		}
	}
	for range 3 {
		if code, err := d.askPinned(keys[0], d.build(modelSonnet, false), "borealis-closed"); err != nil {
			return fmt.Errorf("demo request pinned to borealis-closed: %w", err)
		} else if code/100 == 2 {
			return fmt.Errorf("demo request pinned to borealis-closed: status %d, want the closed account to refuse it", code)
		}
	}
	mix := []struct {
		model  string
		weight int
		fail   bool
	}{
		{modelLarge, 14, false}, {modelMini, 18, false}, {modelSonnet, 14, false}, {modelHaiku, 12, false},
		{modelPro, 9, false}, {modelLong, 4, false}, {chainName, 6, false}, {"fake-model", 3, false}, {"alpha-model", 4, false},
		{modelFlash, 7, true},
		{"gpt-demo-ultra", 2, true},
	}
	var total int
	for _, m := range mix {
		total += m.weight
	}
	const n = 110
	for i := 0; i < n; i++ {
		pick := d.rng.IntN(total)
		m := mix[0]
		for _, c := range mix {
			if pick < c.weight {
				m = c
				break
			}
			pick -= c.weight
		}
		key := keys[d.rng.IntN(len(keys))]
		if err := send(m.model, key, d.rng.IntN(4) == 0, m.fail); err != nil {
			return err
		}
		if i == n/2 {
			if err := d.call(http.MethodPost, "/accounts/aurora-team/cooldown/reset", nil, nil); err != nil {
				return fmt.Errorf("demo cooldown reset: %w", err)
			}
			if err := send(modelLarge, key, false, false); err != nil {
				return err
			}
		}
	}
	return nil
}

var dayWeight = [24]int{1, 1, 1, 1, 1, 2, 3, 5, 8, 10, 11, 10, 8, 9, 11, 11, 10, 8, 6, 5, 4, 3, 2, 1}

type pastModel struct {
	name, provider, endpoint string
	accounts                 []string
	weight                   int
}

var pastModels = []pastModel{
	{modelLarge, "demo/aurora", "/v1/chat/completions", []string{"aurora-pro", "aurora-pro", "aurora-team", "aurora-exhausted"}, 18},
	{modelMini, "demo/aurora", "/v1/chat/completions", []string{"aurora-pro", "aurora-team", "aurora-old-login"}, 24},
	{modelSonnet, "demo/borealis", "/v1/messages", []string{"borealis-main", "borealis-closed"}, 18},
	{modelHaiku, "demo/borealis", "/v1/messages", []string{"borealis-main", "borealis-paused"}, 14},
	{modelPro, "test/alpha", "/v1beta/models/" + modelPro + ":generateContent", []string{longAccount}, 10},
	{modelLong, "test/alpha", "/v1beta/models/" + modelLong + ":generateContent", []string{longAccount}, 4},
	{modelFlash, "test/alpha", "/v1beta/models/" + modelFlash + ":generateContent", []string{longAccount}, 5},
	{"alpha-model", "test/alpha", "/v1/chat/completions", []string{"alpha-1", "alpha-2"}, 5},
	{"fake-model", "test/local", "/v1/chat/completions", []string{"local-1"}, 2},
}

func (s *demoSetup) keyIDs(dir string) ([]string, error) {
	ids, err := configdoc.LoadKeyID(filepath.Join(dir, "state", "key-id.key"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, k := range s.keys {
		out = append(out, ids.ID(k))
	}
	return out, nil
}

func writeDemoUsage(dir string, setup *demoSetup) error {
	var total int
	for _, m := range pastModels {
		total += m.weight
	}
	rng := rand.New(rand.NewPCG(20261122, 3))
	return writeUsage(dir, setup, rng, 0, func(day time.Time, keyIDs []string) usage.Event {
		return pastEvent(rng, day, total, keyIDs[rng.IntN(len(keyIDs))])
	})
}

const quietBeforeStart = 65 * time.Minute

func writeUsage(dir string, setup *demoSetup, rng *rand.Rand, recent int, event func(day time.Time, keyIDs []string) usage.Event) error {
	keyIDs, err := setup.keyIDs(dir)
	if err != nil {
		return err
	}
	usageDir := filepath.Join(dir, "usage")
	if err := os.MkdirAll(usageDir, 0o700); err != nil {
		return err
	}
	end := setup.now.Add(-5 * time.Minute)
	utc := setup.now.UTC()
	today := time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
	var seq uint64
	days := 7
	if setup.history > 0 {
		days = 89
	}
	for back := days; back >= 0; back-- {
		day := today.AddDate(0, 0, -back)
		count := 50 + (7-back)*6
		if setup.history > 0 {
			count = setup.history * (300 - 2*back) / 17000
		}
		if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
			count /= 3
		}
		if back == 0 {
			count = max(100, setup.history/90) * int(end.Sub(today)/time.Minute) / (24 * 60)
		}
		events := make([]usage.Event, 0, count+recent)
		add := func(e usage.Event) {
			if !e.Failed || setup.now.Sub(e.Timestamp) > quietBeforeStart {
				events = append(events, e)
			}
		}
		for range count {
			if e := event(day, keyIDs); e.Timestamp.Before(end) {
				add(e)
			}
		}
		for i := 0; back == 0 && i < recent; i++ {
			e := event(day, keyIDs)
			e.Timestamp = end.UTC().Add(-time.Duration(1+rng.IntN(120)) * time.Second)
			if i > 0 {
				e.Timestamp = end.UTC().Add(-time.Duration(1+rng.IntN(40*60)) * time.Second)
			}
			if !e.Timestamp.Before(day) {
				add(e)
			}
		}
		slices.SortFunc(events, func(a, b usage.Event) int { return a.Timestamp.Compare(b.Timestamp) })
		var buf bytes.Buffer
		for _, e := range events {
			seq++
			e.Seq = seq
			b, err := json.Marshal(struct {
				V int `json:"v"`
				usage.Event
			}{1, e})
			if err != nil {
				return err
			}
			buf.Write(append(b, '\n'))
		}
		if err := os.WriteFile(filepath.Join(usageDir, day.Format("2006-01-02")+".jsonl"), buf.Bytes(), 0o600); err != nil {
			return err
		}
	}
	return nil
}

func pastTime(rng *rand.Rand, day time.Time) time.Time {
	hour := 0
	for pick, sum := rng.IntN(100), 0; hour < 23; hour++ {
		if sum += dayWeight[hour]; pick < sum {
			break
		}
	}
	return day.Add(time.Duration(hour)*time.Hour + time.Duration(rng.IntN(3600))*time.Second)
}

func pastTokenCounts(rng *rand.Rand) (int64, int64) {
	return int64(20 + rng.IntN(1800)), int64([]int{64, 128, 256, 512, 1024, 2048}[rng.IntN(6)])
}

func pastEvent(rng *rand.Rand, day time.Time, total int, keyID string) usage.Event {
	ts := pastTime(rng, day)
	pick := rng.IntN(total)
	m := pastModels[0]
	for _, c := range pastModels {
		if pick < c.weight {
			m = c
			break
		}
		pick -= c.weight
	}
	in, out := pastTokenCounts(rng)
	e := usage.Event{
		Timestamp: ts, Endpoint: m.endpoint, Stream: rng.IntN(4) == 0, Model: m.name, Provider: m.provider,
		Account: m.accounts[rng.IntN(len(m.accounts))], Attempts: 1, KeyID: keyID, ClientIP: "127.0.0.1",
		Status: http.StatusOK, LatencyMS: int64(180 + rng.IntN(5200)),
		Tokens: usage.TokensOf(&llm.Usage{InputTokens: &in, OutputTokens: &out}),
	}
	switch {
	case m.name == modelFlash:
		e.Failed, e.Status, e.ErrorCode, e.Tokens = true, http.StatusInternalServerError, llm.CodeUpstream, usage.Tokens{}
	case rng.IntN(40) == 0:
		e.Failed, e.Status, e.ErrorCode, e.Tokens = true, http.StatusTooManyRequests, llm.CodeRateLimit, usage.Tokens{}
	}
	return e
}
