package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
)

type usageTokens struct {
	Input      *int64 `json:"input_tokens"`
	Output     *int64 `json:"output_tokens"`
	Reasoning  *int64 `json:"reasoning_tokens"`
	Cached     *int64 `json:"cached_tokens"`
	CacheWrite *int64 `json:"cache_creation_tokens"`
	Total      *int64 `json:"total_tokens"`
}

type usageTried struct {
	Account  string `json:"account"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Result   string `json:"result"`
}

type usageLeftOut struct {
	Account string     `json:"account"`
	State   string     `json:"state"`
	Until   *time.Time `json:"until"`
}

type usageEvent struct {
	Seq           uint64         `json:"seq"`
	ID            string         `json:"id"`
	Timestamp     time.Time      `json:"timestamp"`
	Endpoint      string         `json:"endpoint"`
	Stream        bool           `json:"stream"`
	Model         string         `json:"model"`
	UpstreamModel string         `json:"upstream_model"`
	ServedModel   string         `json:"served_model"`
	Provider      string         `json:"provider"`
	Account       string         `json:"account"`
	Attempts      int            `json:"attempts"`
	Why           string         `json:"why"`
	Tried         []usageTried   `json:"tried"`
	LeftOut       []usageLeftOut `json:"left_out"`
	KeyID         string         `json:"key_id"`
	Label         string         `json:"label"`
	ClientIP      string         `json:"client_ip"`
	Failed        bool           `json:"failed"`
	Status        int            `json:"status"`
	ErrorCode     string         `json:"error_code"`
	Error         string         `json:"error"`
	RetryAt       *time.Time     `json:"retry_at"`
	LatencyMS     int64          `json:"latency_ms"`
	Tokens        usageTokens    `json:"tokens"`
}

type usagePage struct {
	Enabled bool         `json:"enabled"`
	Events  []usageEvent `json:"events"`
	Next    uint64       `json:"next"`
	More    bool         `json:"more"`
	Lost    bool         `json:"lost"`
}

type usageTotals struct {
	Requests    int64   `json:"total_requests"`
	Success     int64   `json:"success_count"`
	Failure     int64   `json:"failure_count"`
	SuccessRate float64 `json:"success_rate"`
	Tokens      struct {
		Input  int64 `json:"input_tokens"`
		Output int64 `json:"output_tokens"`
		Total  int64 `json:"total_tokens"`
	} `json:"tokens"`
}

type usageGroup struct {
	Name     string `json:"name"`
	Provider string `json:"provider"`
	usageTotals
}

type usageSummary struct {
	Enabled bool `json:"enabled"`
	usageTotals
	Models        []usageGroup `json:"models"`
	Providers     []usageGroup `json:"providers"`
	Accounts      []usageGroup `json:"accounts"`
	Keys          []usageGroup `json:"keys"`
	Dropped       uint64       `json:"dropped"`
	BucketSeconds int64        `json:"bucket_seconds"`
	Series        []struct {
		Start    time.Time `json:"start"`
		Requests int64     `json:"requests"`
		Failure  int64     `json:"failure_count"`
		Tokens   int64     `json:"total_tokens"`
	} `json:"series"`
}

func (c *mcore) usageEvents(t *testing.T, query string) (usagePage, string) {
	t.Helper()
	b := c.expect(t, http.StatusOK, http.MethodGet, "/usage/events"+query, nil)
	var p usagePage
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	return p, string(b)
}

func (c *mcore) usageSummary(t *testing.T, query string) (usageSummary, string) {
	t.Helper()
	b := c.expect(t, http.StatusOK, http.MethodGet, "/usage"+query, nil)
	var s usageSummary
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s, string(b)
}

func chatReply(t *testing.T, base, key string, stream bool, header ...string) (int, string, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	body := fmt.Sprintf(`{"model":"gpt-4o","stream":%v,"messages":[{"role":"user","content":"hi"}]}`, stream)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/chat/completions", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("X-CPA-TRACE-ID"), string(b)
}

func i64Is(p *int64, want int64) bool { return p != nil && *p == want }

func TestUsageRecordsRequests(t *testing.T) {
	t.Parallel()
	c := startManaged(t, false)
	start := time.Now().Add(-time.Second)

	code, trace, _ := chatReply(t, c.base, clientKey, false)
	if code != http.StatusOK || trace == "" {
		t.Fatalf("plain request: status %d, trace %q", code, trace)
	}
	if code, _, _ = chatReply(t, c.base, secondClientKey, true, "X-Forwarded-For", "198.51.100.7"); code != http.StatusOK {
		t.Fatalf("streamed request: status %d", code)
	}
	code, refusedTrace, _ := chatReply(t, c.base, clientKey, false, "X-Pluxy-Account", "nobody")
	if code != http.StatusNotFound || refusedTrace == "" {
		t.Fatalf("pinned to no account: status %d, trace %q", code, refusedTrace)
	}
	if code, _, _ = chatReply(t, c.base, "wrong-key", false); code != http.StatusUnauthorized {
		t.Fatalf("wrong key: status %d", code)
	}

	keys := c.keys(t)
	idOf := map[string]string{}
	for _, k := range keys {
		idOf[k.Masked] = k.ID
	}
	id1, id2 := idOf[mask(clientKey)], idOf[mask(secondClientKey)]
	if id1 == "" || id2 == "" {
		t.Fatalf("client keys %+v", keys)
	}

	p, raw := c.usageEvents(t, "")
	wantNoSecrets(t, "GET /usage/events", raw, clientKey, secondClientKey, upstreamKey, managementKey)
	if !p.Enabled || len(p.Events) != 3 || p.More || p.Lost {
		t.Fatalf("events: %s", raw)
	}
	plain, streamed, refused := p.Events[0], p.Events[1], p.Events[2]
	if plain.ID != trace || plain.Endpoint != "/v1/chat/completions" || plain.Stream || plain.Model != "gpt-4o" ||
		plain.UpstreamModel != "" || plain.ServedModel != "gpt-test-upstream" || plain.Provider != "pluxy/openai-compatible" || plain.Account != "upstream-1" ||
		plain.KeyID != id1 || plain.ClientIP != "127.0.0.1" || plain.Failed || plain.Status != 200 || plain.ErrorCode != "" ||
		!i64Is(plain.Tokens.Input, 9) || !i64Is(plain.Tokens.Output, 3) || !i64Is(plain.Tokens.Total, 12) ||
		plain.Timestamp.Before(start) || plain.Timestamp.After(time.Now()) || plain.LatencyMS < 0 {
		t.Errorf("plain request's event: %+v", plain)
	}
	if !streamed.Stream || streamed.KeyID != id2 || streamed.ClientIP != "127.0.0.1" || streamed.Failed || streamed.Status != 200 ||
		streamed.Model != "gpt-4o" || streamed.ServedModel != "gpt-test-upstream" || !i64Is(streamed.Tokens.Total, 12) ||
		streamed.Seq <= plain.Seq {
		t.Errorf("streamed request's event: %+v", streamed)
	}
	if !refused.Failed || refused.Status != 404 || refused.ErrorCode != "not_found" || refused.Account != "" || refused.ID != refusedTrace ||
		!strings.Contains(refused.Error, "account does not exist") || strings.Contains(refused.Error, "nobody") || refused.RetryAt != nil || refused.Tokens.Total != nil {
		t.Errorf("refused request's event: %+v", refused)
	}

	if again, _ := c.usageEvents(t, ""); len(again.Events) != 3 {
		t.Fatalf("second read: %d events", len(again.Events))
	}
	if after, _ := c.usageEvents(t, fmt.Sprintf("?after=%d", plain.Seq)); len(after.Events) != 2 || after.Events[0].Seq != streamed.Seq {
		t.Errorf("after %d: %+v", plain.Seq, after)
	}
	if one, _ := c.usageEvents(t, "?limit=1"); len(one.Events) != 1 || !one.More || one.Next != plain.Seq {
		t.Errorf("limit 1: %+v", one)
	}
	if failed, _ := c.usageEvents(t, "?failed=true"); len(failed.Events) != 1 || failed.Events[0].Seq != refused.Seq {
		t.Errorf("failed=true: %+v", failed)
	}
	if byKey, _ := c.usageEvents(t, "?key_id="+id2); len(byKey.Events) != 1 || byKey.Events[0].Seq != streamed.Seq {
		t.Errorf("key_id: %+v", byKey)
	}
	if future, _ := c.usageEvents(t, "?since="+time.Now().Add(time.Hour).UTC().Format(time.RFC3339)); len(future.Events) != 0 {
		t.Errorf("since an hour from now: %+v", future)
	}
	for _, bad := range []string{"?after=x", "?limit=0", "?limit=1001", "?failed=maybe", "?since=yesterday"} {
		if code, b := c.call(t, http.MethodGet, "/usage/events"+bad, nil); code != http.StatusBadRequest || errorCode(t, b) != "invalid_request" {
			t.Errorf("%s: status %d: %s", bad, code, b)
		}
	}

	s, raw := c.usageSummary(t, "")
	wantNoSecrets(t, "GET /usage", raw, clientKey, secondClientKey, upstreamKey, managementKey)
	if !s.Enabled || s.Requests != 3 || s.Success != 2 || s.Failure != 1 || s.SuccessRate < 0.66 || s.SuccessRate > 0.67 ||
		s.Tokens.Input != 18 || s.Tokens.Output != 6 || s.Tokens.Total != 24 {
		t.Errorf("totals: %s", raw)
	}
	if len(s.Models) != 1 || s.Models[0].Name != "gpt-4o" || s.Models[0].Requests != 3 {
		t.Errorf("models: %+v", s.Models)
	}
	if len(s.Accounts) != 1 || s.Accounts[0].Name != "upstream-1" || s.Accounts[0].Provider != "pluxy/openai-compatible" ||
		s.Accounts[0].Requests != 2 || s.Accounts[0].SuccessRate != 1 {
		t.Errorf("accounts: %+v", s.Accounts)
	}
	if len(s.Providers) != 1 || s.Providers[0].Name != "pluxy/openai-compatible" {
		t.Errorf("providers: %+v", s.Providers)
	}
	if len(s.Keys) != 2 || s.Keys[0].Name != id1 || s.Keys[0].Requests != 2 || s.Keys[1].Name != id2 {
		t.Errorf("keys: %+v", s.Keys)
	}
	var inSeries int64
	for _, b := range s.Series {
		inSeries += b.Requests
	}
	if s.BucketSeconds != 60 || len(s.Series) != 60 || inSeries != 3 {
		t.Errorf("series: %d buckets of %ds holding %d requests", len(s.Series), s.BucketSeconds, inSeries)
	}
	if acct, _ := c.usageSummary(t, "?account=upstream-1&bucket=10s&buckets=6"); acct.Requests != 2 || len(acct.Series) != 6 || acct.BucketSeconds != 10 {
		t.Errorf("one account: %+v", acct)
	}
	for _, bad := range []string{"?bucket=0s", "?bucket=48h", "?buckets=0", "?buckets=1441", "?until=soon"} {
		if code, b := c.call(t, http.MethodGet, "/usage"+bad, nil); code != http.StatusBadRequest {
			t.Errorf("%s: status %d: %s", bad, code, b)
		}
	}
	if code, _ := mcall(t, c.base, clientKey, http.MethodGet, "/usage", nil); code != http.StatusUnauthorized {
		t.Errorf("usage with a client key: status %d", code)
	}
}

func TestUsageRecordsLeftOut(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, _ []byte) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "6831")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"requests","code":"rate_limit_exceeded"}}`)
	}
	base := startExplainCore(t, u, map[string]any{"explain": false}, explainAccount{id: "acct-a", key: "sk-a"}, explainAccount{id: "acct-b", key: "sk-b"})
	ids, _ := publicIDs(t, base)
	for i := range 2 {
		resp := post(t, context.Background(), base, clientKey, plainBody)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusTooManyRequests || strings.Contains(string(b), "left_out") {
			t.Fatalf("request %d: %d %s; want a 429 without the pluxy member", i+1, resp.StatusCode, b)
		}
	}
	c := &mcore{base: base}
	p, raw := c.usageEvents(t, "")
	if len(p.Events) != 2 {
		t.Fatalf("events: %s", raw)
	}
	if first := p.Events[0]; first.Attempts != 2 || len(first.Tried) != 2 || first.LeftOut != nil {
		t.Errorf("the request that tried both accounts: %+v, want both tried and none left out", first)
	}
	second := p.Events[1]
	if second.Account != "" || second.Provider != "" || second.Attempts != 0 || !second.Failed || len(second.LeftOut) != 2 {
		t.Fatalf("the request that tried nothing: %s", raw)
	}
	seen := map[string]bool{}
	for _, l := range second.LeftOut {
		seen[l.Account] = true
		if l.State != "cooling" || l.Until == nil || time.Until(*l.Until) < time.Hour {
			t.Errorf("left out %+v, want cooling until about 6831s from now", l)
		}
	}
	if !seen[ids["acct-a"]] || !seen[ids["acct-b"]] {
		t.Errorf("left out %+v, want accounts %v by public ID", second.LeftOut, ids)
	}
}

func TestUsageStatisticsSwitch(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			if !c.usageOn(t) {
				t.Fatal("usage statistics are off by default")
			}
			chatStatus(t, c.base, clientKey)
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"usage": {"enabled": false}}`)
			if c.usageOn(t) {
				t.Fatal("still on after the change")
			}
			want := `"enabled": false`
			if f.yaml {
				want = "usage-statistics-enabled: false"
			}
			if file := c.file(t); !strings.Contains(file, want) {
				t.Fatalf("config file has no %q:\n%s", want, file)
			}
			chatStatus(t, c.base, clientKey)
			if p, raw := c.usageEvents(t, ""); p.Enabled || len(p.Events) != 1 {
				t.Fatalf("while off: %s", raw)
			}
			c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"usage": {"enabled": true}}`)
			chatStatus(t, c.base, clientKey)
			if p, raw := c.usageEvents(t, ""); !p.Enabled || len(p.Events) != 2 {
				t.Fatalf("on again: %s", raw)
			}
			if code, b := c.call(t, http.MethodPatch, "/settings", `{"usage": {"enabled": "yes"}}`); code != http.StatusBadRequest {
				t.Fatalf("a non-boolean: status %d: %s", code, b)
			}
		})
	}
}

func (c *mcore) usageOn(t *testing.T) bool {
	t.Helper()
	var s struct {
		Usage struct {
			Enabled *bool `json:"enabled"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/settings", nil), &s); err != nil || s.Usage.Enabled == nil {
		t.Fatalf("settings: %v", err)
	}
	return *s.Usage.Enabled
}

func TestUsageUpstreamModelAndCancel(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = u.streamReply
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"trusted_proxies": []string{"127.0.0.1"},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":          "aliased",
				"model_alias": []any{map[string]any{"name": "gpt-test-upstream", "alias": "fast"}},
				"settings":    map[string]any{"base_url": u.URL + "/v1"},
				"credential":  map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	c := &mcore{base: base}

	ctx, cancel := context.WithCancel(context.Background())
	resp := post(t, ctx, base, clientKey, `{"model":"fast","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	readData(t, bufio.NewReader(resp.Body))
	cancel()
	resp.Body.Close()
	select {
	case <-u.cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the upstream request was not cancelled")
	}

	var p usagePage
	deadline := time.Now().Add(10 * time.Second)
	for {
		p, _ = c.usageEvents(t, "")
		if len(p.Events) > 0 || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if len(p.Events) != 1 {
		t.Fatalf("events: %+v", p)
	}
	e := p.Events[0]
	if e.Model != "fast" || e.UpstreamModel != "gpt-test-upstream" || e.Account != "aliased" || !e.Failed ||
		e.ErrorCode != "cancelled" || e.Status != 200 || !e.Stream || e.KeyID == "" || e.ClientIP != "127.0.0.1" {
		t.Fatalf("cancelled stream's event: %+v", e)
	}

	if code, _, _ := chatReply(t, base, clientKey, false, "X-Pluxy-Account", "nobody",
		"X-Forwarded-For", "203.0.113.50, 198.51.100.7, 127.0.0.1"); code != http.StatusNotFound {
		t.Fatalf("pinned to no account: status %d", code)
	}
	if p, raw := c.usageEvents(t, "?after="+strconv.FormatUint(e.Seq, 10)); len(p.Events) != 1 || p.Events[0].ClientIP != "198.51.100.7" {
		t.Fatalf("forwarded request's event: %s", raw)
	}
}

func TestUsageRecordsWebSocketTurns(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "acct-ws",
				"models":     []string{"gpt-test"},
				"settings":   map[string]any{"base_url": u.URL + "/v1", "websockets": true},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-ws"},
			}},
		},
	})
	conn := dialResponses(t, base)
	if m := wsTurn(t, conn, wsCreate("hello", "")); m["type"] != "response.completed" {
		t.Fatalf("turn: %v", m)
	}
	c := &mcore{base: base}
	p, raw := c.usageEvents(t, "")
	wantNoSecrets(t, "GET /usage/events", raw, clientKey, "sk-ws")
	if len(p.Events) != 1 {
		t.Fatalf("events: %s", raw)
	}
	e := p.Events[0]
	if e.Endpoint != "/v1/responses" || !e.Stream || e.Model != "gpt-test" || e.Account != "acct-ws" || e.Provider != "pluxy/codex" ||
		e.Failed || e.Status != 200 || e.Tokens.Total != nil || e.Attempts != 1 || e.Tried != nil {
		t.Fatalf("turn's event: %+v", e)
	}
}

func TestUsageRecordsCacheWriteTokens(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
		var req struct {
			Stream bool `json:"stream"`
		}
		_ = json.Unmarshal(body, &req)
		const usageJSON = `{"prompt_tokens":12000,"completion_tokens":50,"total_tokens":12050,"prompt_tokens_details":{"cached_tokens":4000,"cache_write_tokens":7000}}`
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			const head = `"id":"chatcmpl-cw","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o"`
			fmt.Fprintf(w, "data: {"+head+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`+"\n\n")
			fmt.Fprintf(w, "data: {"+head+`,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n")
			fmt.Fprintf(w, "data: {"+head+`,"choices":[],"usage":`+usageJSON+"}\n\n")
			fmt.Fprintf(w, "data: [DONE]\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"chatcmpl-cw","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":`+usageJSON+`}`)
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-cw",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})

	for _, stream := range []bool{false, true} {
		if code, _, body := chatReply(t, base, clientKey, stream); code != http.StatusOK {
			t.Fatalf("stream=%v: status %d: %s", stream, code, body)
		}
	}

	c := &mcore{base: base}
	p, raw := c.usageEvents(t, "")
	if len(p.Events) != 2 {
		t.Fatalf("events: %s", raw)
	}
	for i, ev := range p.Events {
		if ev.Failed || ev.Status != http.StatusOK ||
			!i64Is(ev.Tokens.Input, 12000) ||
			!i64Is(ev.Tokens.Output, 50) ||
			!i64Is(ev.Tokens.Cached, 4000) ||
			!i64Is(ev.Tokens.CacheWrite, 7000) ||
			!i64Is(ev.Tokens.Total, 12050) {
			t.Errorf("event %d (%v stream=%v): tokens = %+v, want input=12000 cached=4000 cache_creation_tokens=7000 output=50 total=12050 (raw: %s)",
				i, ev.Endpoint, ev.Stream, ev.Tokens, raw)
		}
	}
}

func TestUsageSurvivesRestart(t *testing.T) {
	t.Parallel()
	u := answeringUpstream(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeConfig(t, cfgPath, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey, secondClientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})

	var id1, id2, dayFile string
	var lastSeqBeforeRestart uint64
	t.Run("before restart", func(t *testing.T) {
		base, _ := runCoreFile(t, cfgPath, noWatch...)
		c := &mcore{base: base}

		if code, _, _ := chatReply(t, base, clientKey, false); code != http.StatusOK {
			t.Fatalf("first request: status %d", code)
		}
		if code, _, _ := chatReply(t, base, clientKey, true); code != http.StatusOK {
			t.Fatalf("second request: status %d", code)
		}
		if code, _, _ := chatReply(t, base, secondClientKey, false); code != http.StatusOK {
			t.Fatalf("third request: status %d", code)
		}

		for _, k := range c.keys(t) {
			switch k.Masked {
			case mask(clientKey):
				id1 = k.ID
			case mask(secondClientKey):
				id2 = k.ID
			}
		}
		if id1 == "" || id2 == "" {
			t.Fatalf("client keys missing IDs: %+v", c.keys(t))
		}

		p, _ := c.usageEvents(t, "")
		if len(p.Events) != 3 {
			t.Fatalf("events before restart: %d, want 3", len(p.Events))
		}
		lastSeqBeforeRestart = p.Events[len(p.Events)-1].Seq
		dayFile = filepath.Join(dir, "usage", p.Events[0].Timestamp.UTC().Format("2006-01-02")+".jsonl")
	})

	info, err := os.Stat(dayFile)
	if err != nil {
		t.Fatalf("usage file %s missing after stop: %v", dayFile, err)
	}
	if mode := info.Mode().Perm(); !ownerOnly(t, dayFile) {
		t.Errorf("usage file mode = %o, want 0600", mode)
	}
	rawFile, err := os.ReadFile(dayFile)
	if err != nil {
		t.Fatal(err)
	}
	wantNoSecrets(t, dayFile, string(rawFile), clientKey, secondClientKey, upstreamKey, managementKey)
	lines := strings.Split(strings.TrimSuffix(string(rawFile), "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("usage file lines = %d, want 3:\n%s", len(lines), rawFile)
	}
	for i, line := range lines {
		var row struct {
			V int `json:"v"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil || row.V != 1 {
			t.Fatalf("line %d = %s (%v), want valid JSON with v: 1", i, line, err)
		}
	}

	keyInfo, err := os.Stat(filepath.Join(dir, "state", "key-id.key"))
	if err != nil {
		t.Fatalf("state/key-id.key missing: %v", err)
	}
	if mode := keyInfo.Mode().Perm(); !ownerOnly(t, filepath.Join(dir, "state", "key-id.key")) {
		t.Errorf("state/key-id.key mode = %o, want 0600", mode)
	}

	t.Run("after restart", func(t *testing.T) {
		base, _ := runCoreFile(t, cfgPath, noWatch...)
		c := &mcore{base: base}

		var afterID1, afterID2 string
		for _, k := range c.keys(t) {
			switch k.Masked {
			case mask(clientKey):
				afterID1 = k.ID
			case mask(secondClientKey):
				afterID2 = k.ID
			}
		}
		if afterID1 != id1 || afterID2 != id2 {
			t.Fatalf("key IDs changed across restart: got (%q, %q), want (%q, %q)", afterID1, afterID2, id1, id2)
		}

		s, raw := c.usageSummary(t, "")
		if s.Requests != 3 || s.Success != 3 || s.Tokens.Total != 36 || s.Dropped != 0 {
			t.Fatalf("usage summary after restart: %s", raw)
		}
		if len(s.Keys) != 2 || s.Keys[0].Name != id1 || s.Keys[0].Requests != 2 || s.Keys[1].Name != id2 || s.Keys[1].Requests != 1 {
			t.Fatalf("usage keys after restart: %+v (want %s:2, %s:1)", s.Keys, id1, id2)
		}

		if code, _, _ := chatReply(t, base, clientKey, false); code != http.StatusOK {
			t.Fatalf("request after restart: status %d", code)
		}
		afterRestart, rawAfter := c.usageEvents(t, fmt.Sprintf("?after=%d", lastSeqBeforeRestart))
		if len(afterRestart.Events) != 1 || afterRestart.Events[0].Seq <= lastSeqBeforeRestart {
			t.Fatalf("after restart with after=%d: %s", lastSeqBeforeRestart, rawAfter)
		}
		latest, rawBefore := c.usageEvents(t, "?before=0&limit=2")
		if len(latest.Events) != 2 || !latest.More || latest.Events[0].Seq != afterRestart.Events[0].Seq ||
			latest.Events[1].Seq != lastSeqBeforeRestart {
			t.Fatalf("before=0 limit=2 after restart: %s", rawBefore)
		}
		s, raw = c.usageSummary(t, "")
		if s.Requests != 4 || s.Tokens.Total != 48 || s.Keys[0].Name != id1 || s.Keys[0].Requests != 3 {
			t.Fatalf("usage summary after new request: %s", raw)
		}
	})

	afterRaw, err := os.ReadFile(dayFile)
	if err != nil {
		t.Fatal(err)
	}
	afterLines := strings.Split(strings.TrimSuffix(string(afterRaw), "\n"), "\n")
	if len(afterLines) != 4 {
		t.Fatalf("usage file lines after restart+request = %d, want 4", len(afterLines))
	}
}

func TestUsageMultiDayRangeAndCLI(t *testing.T) {
	t.Parallel()
	u := answeringUpstream(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeConfig(t, cfgPath, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-1",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})

	closedDay := time.Now().UTC().AddDate(0, 0, -10)
	closedDayStr := closedDay.Format("2006-01-02")
	usageDir := filepath.Join(dir, "usage")
	if err := os.MkdirAll(usageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	oldLine := fmt.Sprintf(`{"v":1,"seq":1,"timestamp":%q,"endpoint":"/v1/chat/completions","model":"gpt-4o","provider":"pluxy/openai-compatible","account":"upstream-older","key_id":"k-older","latency_ms":50,"tokens":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}`+"\n",
		closedDay.Truncate(time.Hour).Format(time.RFC3339))
	if err := os.WriteFile(filepath.Join(usageDir, closedDayStr+".jsonl"), []byte(oldLine), 0o600); err != nil {
		t.Fatal(err)
	}

	base, _ := runCoreFile(t, cfgPath, noWatch...)
	if code, _, _ := chatReply(t, base, clientKey, false); code != http.StatusOK {
		t.Fatalf("live request: status %d", code)
	}

	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}

	r := runCLI(t, env, "usage", "--since", "30d", "--by", "account")
	if r.code != 0 || !strings.Contains(r.stdout, "upstream-1") || !strings.Contains(r.stdout, "upstream-older") || !strings.Contains(r.stdout, "ACCOUNT") {
		t.Fatalf("pluxy usage --since 30d --by account: %s", r)
	}

	rj := runCLI(t, env, "usage", "--since", "30d", "--by", "account", "--json")
	if rj.code != 0 {
		t.Fatalf("pluxy usage --json: %s", rj)
	}
	var got struct {
		usageSummary
		By        string       `json:"by"`
		Breakdown []usageGroup `json:"breakdown"`
	}
	if err := json.Unmarshal([]byte(rj.stdout), &got); err != nil {
		t.Fatalf("invalid json from pluxy usage --json: %v\n%s", err, rj.stdout)
	}
	if got.Requests != 2 || got.Tokens.Total != 27 || got.By != "account" || len(got.Breakdown) != 2 || got.BucketSeconds != 86400 {
		t.Fatalf("unexpected --since 30d --by account JSON: %+v\nraw=%s", got, rj.stdout)
	}

	sumPath := filepath.Join(usageDir, "summary", closedDayStr+".json")
	info, err := os.Stat(sumPath)
	if err != nil {
		t.Fatalf("closed day summary missing: %v", err)
	}
	if mode := info.Mode().Perm(); !ownerOnly(t, sumPath) {
		t.Errorf("summary mode = %o, want 0600", mode)
	}

	re := runCLI(t, env, "usage", "events", "--before", "--limit", "1")
	if re.code != 0 || !strings.Contains(re.stdout, "upstream-1") || !strings.Contains(re.stdout, "gpt-4o") {
		t.Fatalf("pluxy usage events --before: %s", re)
	}
}

func TestUsageCostsAModelAPersonPriced(t *testing.T) {
	t.Parallel()
	u := newUpstream(t)
	u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"chatcmpl-pr","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2000,"completion_tokens":1000,"total_tokens":3000}}`)
	}
	base := runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "upstream-pr",
				"settings":   map[string]any{"base_url": u.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
			}},
		},
	})
	c := &mcore{base: base}

	if code, _, body := chatReply(t, base, clientKey, false); code != http.StatusOK {
		t.Fatalf("first request: status %d: %s", code, body)
	}
	if code, b := c.call(t, http.MethodPatch, "/settings", `{"models":{"prices":{"GPT-4o":{"input":-1,"output":8}}}}`); code != http.StatusBadRequest {
		t.Errorf("a negative price: status %d: %s; want 400", code, b)
	}
	if code, b := c.call(t, http.MethodPatch, "/settings", `{"models":{"prices":{"GPT-4o":{"output":8}}}}`); code != http.StatusBadRequest {
		t.Errorf("a price without an input rate: status %d: %s; want 400", code, b)
	}
	c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"models":{"prices":{"GPT-4o":{"input":2,"output":8,"cache_read":0.5}}}}`)
	var settings struct {
		Models struct {
			Prices map[string]struct {
				Input, Output float64
			} `json:"prices"`
		} `json:"models"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/settings", nil), &settings); err != nil || settings.Models.Prices["GPT-4o"].Output != 8 {
		t.Errorf("settings after the price was entered: %+v, %v", settings.Models.Prices, err)
	}
	if code, _, body := chatReply(t, base, clientKey, false); code != http.StatusOK {
		t.Fatalf("second request: status %d: %s", code, body)
	}

	var page struct {
		Events []struct {
			CostUSD     *float64 `json:"cost_usd"`
			CostMissing string   `json:"cost_missing"`
			Price       *struct {
				Model  string  `json:"model"`
				Source string  `json:"source"`
				Input  float64 `json:"input"`
				Output float64 `json:"output"`
			} `json:"price"`
		} `json:"events"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/usage/events", nil), &page); err != nil || len(page.Events) != 2 {
		t.Fatalf("usage events: %+v, %v", page.Events, err)
	}
	before, after := page.Events[0], page.Events[1]
	if before.CostUSD != nil || before.CostMissing != "no_price" {
		t.Errorf("before the price: cost %v, missing %q; want no_price", before.CostUSD, before.CostMissing)
	}
	if after.CostUSD == nil || *after.CostUSD != 0.012 || after.Price == nil || after.Price.Source != "config" || after.Price.Model != "gpt-4o" || after.Price.Input != 2 || after.Price.Output != 8 {
		t.Errorf("after the price: cost %v, price %+v; want 2000 input and 1000 output tokens at 2 and 8 per million = 0.012 from config", after.CostUSD, after.Price)
	}
	var sum struct {
		CostUSD          float64 `json:"cost_usd"`
		UnpricedRequests int64   `json:"unpriced_requests"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/usage", nil), &sum); err != nil || sum.CostUSD != 0.012 || sum.UnpricedRequests != 1 {
		t.Errorf("usage totals: %+v, %v; want 0.012 spent and 1 request still unpriced", sum, err)
	}
}

func TestUsagePricesAOneHourCacheWriteAtItsOwnRate(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	srv.Messages = func(w http.ResponseWriter, r *http.Request, req claudetest.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"id":"msg_1h","type":"message","role":"assistant","model":"claude-opus-4-6","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","stop_sequence":null,`+
			`"usage":{"input_tokens":100,"output_tokens":10,"cache_creation_input_tokens":1000000,"cache_creation":{"ephemeral_5m_input_tokens":400000,"ephemeral_1h_input_tokens":600000}}}`)
	}
	base := startClaudeCore(t)
	subscriptionLogin(t, base, srv, "cl")
	if code, body := postClaudeCode(t, base); code != http.StatusOK {
		t.Fatalf("request: status %d: %s", code, body)
	}
	c := &mcore{base: base}
	var page struct {
		Events []struct {
			Tokens struct {
				CacheWrite   *int64 `json:"cache_creation_tokens"`
				CacheWrite1h *int64 `json:"cache_creation_1h_tokens"`
			} `json:"tokens"`
			CostUSD *float64 `json:"cost_usd"`
			Price   *struct {
				Model        string   `json:"model"`
				CacheWrite   *float64 `json:"cache_write"`
				CacheWrite1h *float64 `json:"cache_write_1h"`
			} `json:"price"`
		} `json:"events"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/usage/events", nil), &page); err != nil || len(page.Events) != 1 {
		t.Fatalf("usage events: %+v, %v", page.Events, err)
	}
	e := page.Events[0]
	if !i64Is(e.Tokens.CacheWrite, 1000000) || !i64Is(e.Tokens.CacheWrite1h, 600000) {
		t.Errorf("tokens: cache writes %v, one-hour %v; want 1000000 and 600000", e.Tokens.CacheWrite, e.Tokens.CacheWrite1h)
	}
	if e.Price == nil || e.Price.CacheWrite == nil || *e.Price.CacheWrite != 6.25 || e.Price.CacheWrite1h == nil || *e.Price.CacheWrite1h != 10 {
		t.Errorf("price %+v; want claude-opus-4-6 with 6.25 for a five-minute write and 10 for a one-hour write", e.Price)
	}
	if e.CostUSD == nil {
		t.Fatal("the request has no cost")
	}
	if *e.CostUSD != 8.50075 {
		t.Errorf("cost %v; want 8.50075 (100 input at 5, 400000 five-minute writes at 6.25, 600000 one-hour writes at 10, 10 output at 25)", *e.CostUSD)
	}
}

func TestUsageUsesTheCostOpenRouterReports(t *testing.T) {
	t.Parallel()
	const reply = `{"id":"gen-1","object":"chat.completion","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":2000,"completion_tokens":1000,"total_tokens":3000,"cost":0.00345}}`
	const streamed = `data: {"id":"gen-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}

data: {"id":"gen-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}

data: {"id":"gen-2","object":"chat.completion.chunk","created":1700000000,"model":"gpt-4o","choices":[],"usage":{"prompt_tokens":2000,"completion_tokens":1000,"total_tokens":3000,"cost":0.00345}}

data: [DONE]

`
	type event struct {
		CostUSD     *float64 `json:"cost_usd"`
		CostMissing string   `json:"cost_missing"`
		CostSource  string   `json:"cost_source"`
		Price       *struct {
			Source string `json:"source"`
		} `json:"price"`
	}
	run := func(t *testing.T, openRouter bool) (*mcore, []event) {
		u := newUpstream(t)
		u.respond = func(w http.ResponseWriter, r *http.Request, body []byte) {
			if strings.Contains(string(body), `"stream":true`) {
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, streamed)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, reply)
		}
		account := map[string]any{
			"id":         "upstream-or",
			"settings":   map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": upstreamKey},
		}
		if openRouter {
			account["proxy_url"] = newHTTPProxy(t, false).URL("http")
			account["settings"] = map[string]any{"base_url": "http://" + net.JoinHostPort("openrouter.ai", port(t, u.URL)) + "/v1"}
		}
		base := runCore(t, map[string]any{
			"listen":         "127.0.0.1:0",
			"client_keys":    []string{clientKey},
			"management_key": managementKeyHash,
			"extension":      map[string]any{"manifest": filepath.Join(binDir, "pluxy-extension.json"), "accounts": []any{account}},
		})
		c := &mcore{base: base}
		for _, stream := range []bool{false, true} {
			if code, _, body := chatReply(t, base, clientKey, stream); code != http.StatusOK {
				t.Fatalf("stream %v: status %d: %s", stream, code, body)
			}
		}
		var page struct {
			Events []event `json:"events"`
		}
		if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/usage/events", nil), &page); err != nil || len(page.Events) != 2 {
			t.Fatalf("usage events: %+v, %v", page.Events, err)
		}
		return c, page.Events
	}

	t.Run("openrouter.ai", func(t *testing.T) {
		t.Parallel()
		c, events := run(t, true)
		for i, e := range events {
			if e.CostUSD == nil || *e.CostUSD != 0.00345 || e.CostSource != "upstream" || e.Price != nil || e.CostMissing != "" {
				t.Errorf("request %d: cost %v, source %q, price %+v, missing %q; want the 0.00345 the upstream reported", i, e.CostUSD, e.CostSource, e.Price, e.CostMissing)
			}
		}
		c.expect(t, http.StatusOK, http.MethodPatch, "/settings", `{"models":{"prices":{"gpt-4o":{"input":2,"output":8}}}}`)
		if code, _, body := chatReply(t, c.base, clientKey, false); code != http.StatusOK {
			t.Fatalf("after entering a price: status %d: %s", code, body)
		}
		var page struct {
			Events []event `json:"events"`
		}
		if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/usage/events", nil), &page); err != nil || len(page.Events) != 3 {
			t.Fatalf("usage events: %+v, %v", page.Events, err)
		}
		if e := page.Events[2]; e.CostUSD == nil || *e.CostUSD != 0.00345 || e.CostSource != "upstream" {
			t.Errorf("with a price entered too: cost %v, source %q; want the reported cost", e.CostUSD, e.CostSource)
		}
		var sum struct {
			CostUSD          float64 `json:"cost_usd"`
			UnpricedRequests int64   `json:"unpriced_requests"`
		}
		if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/usage", nil), &sum); err != nil || math.Abs(sum.CostUSD-3*0.00345) > 1e-9 || sum.UnpricedRequests != 0 {
			t.Errorf("usage totals: %+v, %v; want three requests costing 0.01035 and none unpriced", sum, err)
		}
	})

	t.Run("any other host", func(t *testing.T) {
		t.Parallel()
		_, events := run(t, false)
		for i, e := range events {
			if e.CostUSD != nil || e.CostSource != "" || e.CostMissing != "no_price" {
				t.Errorf("request %d: cost %v, source %q, missing %q; want a reported cost ignored from a host not known to report USD", i, e.CostUSD, e.CostSource, e.CostMissing)
			}
		}
	})
}
