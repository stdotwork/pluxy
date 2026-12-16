package e2e

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
)

func antigravityLogin(t *testing.T, base string, srv *agtest.Server, id string) {
	t.Helper()
	var l struct {
		Login struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Prompt *struct {
				URL string `json:"url"`
			} `json:"prompt"`
			Error *struct{ Code, Message string } `json:"error"`
		} `json:"login"`
	}
	if code := manage(t, base, "POST", "/accounts", map[string]any{
		"id": id, "method": "browser", "settings": srv.Settings(),
	}, &l); code != http.StatusAccepted || l.Login.Prompt == nil || l.Login.Prompt.URL == "" {
		t.Fatalf("starting the login: status %d, %+v", code, l.Login)
	}
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := noFollow.Get(l.Login.Prompt.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	redirect := resp.Header.Get("Location")
	if resp.StatusCode != http.StatusFound || redirect == "" {
		t.Fatalf("the sign-in page answered %d without a redirect", resp.StatusCode)
	}
	if code := manage(t, base, "POST", "/logins/"+l.Login.ID+"/input", map[string]any{
		"input": map[string]string{"redirect_url": redirect},
	}, nil); code/100 != 2 {
		t.Fatalf("sending the redirect address: status %d", code)
	}
	deadline := time.Now().Add(15 * time.Second)
	for l.Login.State == "pending" {
		if time.Now().After(deadline) {
			t.Fatal("the login did not finish")
		}
		time.Sleep(50 * time.Millisecond)
		manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
	}
	if l.Login.State != "done" {
		t.Fatalf("login ended %s: %+v", l.Login.State, l.Login.Error)
	}
}

func TestAntigravityAccount(t *testing.T) {
	t.Parallel()
	srv := agtest.New(t)
	srv.PaidTier = "g1-pro-tier"
	srv.TotalTokens = 42
	srv.Models = map[string]map[string]any{
		"gemini-3.8-flash-high":  {"displayName": "Gemini 3.8 Flash (High)", "maxTokens": 1048576, "maxOutputTokens": 65536},
		"gemini-9-preview":       {"displayName": "Gemini 9 Preview", "maxTokens": 2000000, "maxOutputTokens": 100000},
		"tab_flash_lite_preview": {"isInternal": true},
		"chat_20706":             {},
	}
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "antigravity", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	antigravityLogin(t, base, srv, "ag")

	var models struct {
		From   string `json:"from"`
		Models []struct {
			ID            string `json:"id"`
			DisplayName   string `json:"display_name"`
			ContextLength int    `json:"context_length"`
		} `json:"models"`
	}
	if code := manage(t, base, "GET", "/accounts/ag/models", nil, &models); code != http.StatusOK {
		t.Fatalf("account models: status %d", code)
	}
	var ids []string
	for _, m := range models.Models {
		ids = append(ids, m.ID)
		if m.ID == "gemini-9-preview" && (m.DisplayName != "Gemini 9 Preview" || m.ContextLength != 2000000) {
			t.Errorf("gemini-9-preview = %+v, want the name and context length Cloud Code sent", m)
		}
	}
	if models.From != "account" || !slices.Equal(ids, []string{"gemini-3.8-flash-high", "gemini-9-preview"}) {
		t.Errorf("account models from %q: %v; want the two public models Cloud Code listed, from the account", models.From, ids)
	}

	for _, tc := range []struct{ name, path, body, want string }{
		{"openai", "/v1/chat/completions", `{"model":"gemini-9-preview","messages":[{"role":"user","content":"Hi"}]}`, `"content":"Hello"`},
		{"openai stream", "/v1/chat/completions", `{"model":"gemini-9-preview","stream":true,"messages":[{"role":"user","content":"Hi"}]}`, `"content":"lo"`},
		{"claude", "/v1/messages", `{"model":"gemini-9-preview","max_tokens":64,"messages":[{"role":"user","content":"Hi"}]}`, `"text":"Hello"`},
		{"claude stream", "/v1/messages", `{"model":"gemini-9-preview","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"Hi"}]}`, `"text":"lo"`},
		{"gemini", "/v1beta/models/gemini-9-preview:generateContent", `{"contents":[{"role":"user","parts":[{"text":"Hi"}]}]}`, `"text":"Hello"`},
		{"gemini stream", "/v1beta/models/gemini-9-preview:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"Hi"}]}]}`, `"text":"lo"`},
	} {
		resp := postPath(t, context.Background(), base, tc.path, clientKey, tc.body)
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), tc.want) {
			t.Errorf("%s: status %d, body %s; want 200 with %s", tc.name, resp.StatusCode, b, tc.want)
		}
		if got := resp.Header.Get("X-Pluxy-Provider"); got != "pluxy/antigravity" {
			t.Errorf("%s: served by %q, want pluxy/antigravity", tc.name, got)
		}
	}
	var streamed, unary int
	for _, r := range srv.Requests() {
		switch r.Path {
		case "/v1internal:streamGenerateContent?alt=sse":
			streamed++
		case "/v1internal:generateContent":
			unary++
			if !strings.Contains(string(r.Body), `"project":"`+agtest.Project+`"`) {
				t.Errorf("generate body %s does not name the signed-in project", r.Body)
			}
		}
	}
	if streamed != 3 || unary != 3 {
		t.Errorf("upstream saw %d streamed and %d unary generate calls, want 3 and 3", streamed, unary)
	}

	resp := postPath(t, context.Background(), base, "/v1/messages/count_tokens", clientKey,
		`{"model":"gemini-9-preview","messages":[{"role":"user","content":"Hi"}]}`)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"input_tokens":42`) {
		t.Errorf("count_tokens: status %d, body %s; want Cloud Code's count of 42", resp.StatusCode, b)
	}

	var quota struct {
		Quota struct {
			Plan   string `json:"plan"`
			Limits []struct {
				ID       string `json:"id"`
				ResetsAt int64  `json:"resets_at"`
			} `json:"limits"`
		} `json:"quota"`
	}
	if code := manage(t, base, "GET", "/accounts/ag/quota", nil, &quota); code != http.StatusOK {
		t.Fatalf("quota: status %d", code)
	}
	if quota.Quota.Plan != "Pro" || len(quota.Quota.Limits) != 3 || quota.Quota.Limits[0].ID != "gemini_models_five_hour" || quota.Quota.Limits[0].ResetsAt == 0 {
		t.Errorf("quota = %+v, want plan Pro and the three windows of the summary, the Gemini five-hour window first", quota.Quota)
	}
}

func TestAntigravityRequestsAreCosted(t *testing.T) {
	t.Parallel()
	srv := agtest.New(t)
	srv.Models = map[string]map[string]any{
		"gemini-3.8-flash-high": {"displayName": "Gemini 3.8 Flash (High)", "maxTokens": 1048576, "maxOutputTokens": 65536},
		"gpt-oss-120b-medium":   {"displayName": "GPT-OSS 120B (Medium)", "maxTokens": 131072, "maxOutputTokens": 32768},
	}
	base := runCore(t, map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "antigravity", "pluxy-extension.json"),
			"accounts": []any{},
		},
	})
	antigravityLogin(t, base, srv, "ag")

	for _, model := range []string{"gemini-3.8-flash-high", "gpt-oss-120b-medium"} {
		resp := postPath(t, context.Background(), base, "/v1/chat/completions", clientKey,
			`{"model":"`+model+`","messages":[{"role":"user","content":"Hi"}]}`)
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: status %d", model, resp.StatusCode)
		}
	}

	var events struct {
		Events []struct {
			Model       string   `json:"model"`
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
	if code := manage(t, base, "GET", "/usage/events", nil, &events); code != http.StatusOK {
		t.Fatalf("usage events: status %d", code)
	}
	byModel := map[string]int{}
	for i, e := range events.Events {
		byModel[e.Model] = i
	}
	if len(events.Events) != 2 {
		t.Fatalf("usage events = %+v, want the two requests", events.Events)
	}
	priced := events.Events[byModel["gemini-3.8-flash-high"]]
	if priced.CostUSD == nil || *priced.CostUSD != 0.0000345 || priced.Price == nil ||
		priced.Price.Model != "gemini-3.8-flash" || priced.Price.Source != "models.dev" || priced.Price.Input != 0.75 || priced.Price.Output != 3.75 {
		t.Errorf("gemini-3.8-flash-high: cost %v, price %+v, missing %q; want 11 input and 7 output tokens at gemini-3.8-flash's 0.75 and 3.75 per million",
			priced.CostUSD, priced.Price, priced.CostMissing)
	}
	unpriced := events.Events[byModel["gpt-oss-120b-medium"]]
	if unpriced.CostUSD != nil || unpriced.CostMissing != "no_price" {
		t.Errorf("gpt-oss-120b-medium: cost %v, missing %q; want no price", unpriced.CostUSD, unpriced.CostMissing)
	}
}
