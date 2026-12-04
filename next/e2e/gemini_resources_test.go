package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/gemini/geminitest"
)

type geminiPool struct {
	srv          *geminitest.Server
	base         string
	other, maker string
}

func startGeminiPool(t *testing.T) geminiPool {
	t.Helper()
	srv := geminitest.New(t)
	p := geminiPool{srv: srv, other: srv.IssueKey(), maker: srv.IssueKey()}
	account := func(id, key, model string) map[string]any {
		return map[string]any{
			"id":         id,
			"settings":   map[string]any{"base_url": srv.URL, "interactions": true},
			"credential": map[string]any{"kind": "api_key", "api_key": key},
			"models":     []string{model},
		}
	}
	p.base = runCore(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"routing":        map[string]any{"strategy": "fill-first"},
		"extension": map[string]any{
			"manifest": geminiManifest(t),
			"accounts": []any{account("g-other", p.other, "gemini-other"), account("g-maker", p.maker, "gemini-2.5-flash")},
		},
	})
	return p
}

func (p geminiPool) do(t *testing.T, method, path, body string, headers map[string]string) (int, http.Header, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, p.base+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Goog-Api-Key", clientKey)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, raw
}

func (p geminiPool) since(n int) []geminitest.ResourceCall {
	return p.srv.ResourceCalls()[n:]
}

func (p geminiPool) onlyMaker(t *testing.T, what string, calls []geminitest.ResourceCall) {
	t.Helper()
	if len(calls) != 1 || calls[0].Key != p.maker {
		t.Errorf("%s reached the upstream as %+v, want one call with the key of the account that made it", what, calls)
	}
}

func TestGeminiResourcesStayOnTheirAccount(t *testing.T) {
	p := startGeminiPool(t)

	code, _, raw := p.do(t, http.MethodPost, "/v1beta/cachedContents",
		`{"model":"models/gemini-2.5-flash","contents":[{"role":"user","parts":[{"text":"a long document"}]}],"ttl":"300s"}`, nil)
	if code != http.StatusOK {
		t.Fatalf("create cache: status %d: %s", code, raw)
	}
	var cache struct{ Name string }
	_ = json.Unmarshal(raw, &cache)
	if !strings.HasPrefix(cache.Name, "cachedContents/") {
		t.Fatalf("create cache answered %s", raw)
	}
	p.onlyMaker(t, "the cache create", p.since(0))

	n := len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodGet, "/v1/"+cache.Name, "", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), cache.Name) {
		t.Fatalf("GET %s: status %d: %s", cache.Name, code, raw)
	}
	p.onlyMaker(t, "the cache GET", p.since(n))

	n = len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodPost, "/v1beta/interactions", `{"model":"gemini-2.5-flash","input":"research this","background":true}`, nil)
	if code != http.StatusOK {
		t.Fatalf("create interaction: status %d: %s", code, raw)
	}
	var in struct{ ID, Status string }
	_ = json.Unmarshal(raw, &in)
	if in.ID == "" || in.Status != "in_progress" {
		t.Fatalf("create interaction answered %s", raw)
	}
	p.onlyMaker(t, "the interaction create", p.since(n))
	n = len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodGet, "/v1beta/interactions/"+in.ID, "", nil)
	if code != http.StatusOK || !strings.Contains(string(raw), `"id":"`+in.ID+`"`) {
		t.Fatalf("GET interaction: status %d: %s", code, raw)
	}
	p.onlyMaker(t, "the interaction GET", p.since(n))

	n = len(p.srv.ResourceCalls())
	code, _, raw = p.do(t, http.MethodGet, "/v1beta/batches/never-made", "", nil)
	var g struct {
		Error struct {
			Code   int
			Status string
		}
	}
	if code != http.StatusNotFound || json.Unmarshal(raw, &g) != nil || g.Error.Code != 404 || g.Error.Status != "NOT_FOUND" {
		t.Errorf("GET of a batch no account holds: status %d: %s, want Google's 404", code, raw)
	}
	if calls := p.since(n); len(calls) != 2 {
		t.Errorf("the unknown batch was asked of %d accounts (%+v), want both", len(calls), calls)
	}

	code, _, raw = p.do(t, http.MethodPost, "/v1beta/models/gemini-other:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, nil)
	if code != http.StatusOK {
		t.Errorf("after answering that it holds none of them, the other account refused a generate: status %d: %s", code, raw)
	}

	code, h, raw := p.do(t, http.MethodGet, "/v1beta/interactions/"+in.ID+"?stream=true", "", nil)
	if code != http.StatusOK || !strings.HasPrefix(h.Get("Content-Type"), "text/event-stream") ||
		!strings.HasPrefix(string(raw), "event: interaction.start\n") || !strings.Contains(string(raw), "event: interaction.complete\n") {
		t.Errorf("GET interaction as a stream: status %d, %s: %s", code, h.Get("Content-Type"), raw)
	}
}
