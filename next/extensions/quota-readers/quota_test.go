package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/quota-readers/quotareaderstest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func account(srv *quotareaderstest.Server, service, key string) protocol.Account {
	return protocol.Account{ID: service, Settings: srv.Settings(service), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
}

func readQuota(acct protocol.Account) (*protocol.Quota, error) {
	return quota(context.Background(), sdk.QuotaCall{ID: "q", Account: acct})
}

func asLLMError(t *testing.T, err error) *llm.Error {
	t.Helper()
	var e *llm.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want an *llm.Error", err)
	}
	return e
}

func pf(v float64) *float64 { return &v }

func unix(s string) int64 {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t.Unix()
}

func limitsOf(q *protocol.Quota) map[string]protocol.QuotaLimit {
	out := map[string]protocol.QuotaLimit{}
	for _, l := range q.Limits {
		out[l.ID] = l
	}
	return out
}

func TestOllamaQuotaReadsTheDocumentedBalance(t *testing.T) {
	srv := quotareaderstest.New(t)
	key := srv.Key()
	q, err := readQuota(account(srv, "ollama", key))
	if err != nil {
		t.Fatal(err)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet || reqs[0].Path != "/api/balance" || reqs[0].Header.Get("Authorization") != "Bearer "+key {
		t.Fatalf("requests = %+v, want one GET /api/balance with the bearer key", reqs)
	}
	if q.Plan != "" || q.PlanTier != "" {
		t.Errorf("plan = %q, tier = %q, want none: the balance names no plan", q.Plan, q.PlanTier)
	}
	want := []protocol.QuotaLimit{
		{ID: "included_credit", Label: "Included credit", Unit: "usd", Remaining: pf(72.5), Limit: pf(100), Used: pf(27.5), UsedPercent: pf(27.5),
			ResetsAt: unix("2026-10-15T09:30:00Z"), WindowSeconds: unix("2026-10-15T09:30:00Z") - unix("2026-09-15T09:30:00Z")},
		{ID: "purchased_credit", Label: "Purchased credit", Unit: "usd", Remaining: pf(25)},
	}
	if !reflect.DeepEqual(q.Limits, want) {
		t.Errorf("limits = %+v, want %+v", q.Limits, want)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(q.Raw, &raw); err != nil || len(raw["balance"]) == 0 {
		t.Errorf("raw = %s, want the balance reply under balance", q.Raw)
	}
}

func TestOllamaQuotaReadsALegacyPlan(t *testing.T) {
	srv := quotareaderstest.New(t)
	srv.Ollama = &quotareaderstest.Reply{Status: http.StatusOK, Body: quotareaderstest.OllamaLegacyBalance}
	q, err := readQuota(account(srv, "ollama", srv.Key()))
	if err != nil {
		t.Fatal(err)
	}
	want := []protocol.QuotaLimit{
		{ID: "session", Label: "Session limit", UsedPercent: pf(25), ResetsAt: unix("2026-10-01T07:00:00Z")},
		{ID: "weekly", Label: "Weekly limit", UsedPercent: pf(60), ResetsAt: unix("2026-10-05T00:00:00Z")},
		{ID: "purchased_credit", Label: "Purchased credit", Unit: "usd", Remaining: pf(25)},
	}
	if !reflect.DeepEqual(q.Limits, want) {
		t.Errorf("limits = %+v, want %+v", q.Limits, want)
	}
}

func TestOllamaQuotaKeepsAnEmptyIncludedAllowance(t *testing.T) {
	srv := quotareaderstest.New(t)
	srv.Ollama = &quotareaderstest.Reply{Status: http.StatusOK, Body: `{"included":{"balance_usd":0,"allowance_usd":0,"period":{"from":"2026-09-15T09:30:00Z","until":"2026-10-15T09:30:00Z"}},"purchased":{"balance_usd":0}}`}
	q, err := readQuota(account(srv, "ollama", srv.Key()))
	if err != nil {
		t.Fatal(err)
	}
	l := limitsOf(q)["included_credit"]
	if l.UsedPercent != nil || l.Used != nil || l.Remaining == nil || *l.Remaining != 0 || l.Limit == nil || *l.Limit != 0 {
		t.Errorf("included credit = %+v, want remaining 0 and limit 0 with no share used", l)
	}
	if p := limitsOf(q)["purchased_credit"]; p.Remaining == nil || *p.Remaining != 0 {
		t.Errorf("purchased credit = %+v, want remaining 0", p)
	}
}

func TestOllamaQuotaReportsTheDocumentedErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		reply  quotareaderstest.Reply
		code   string
		scope  string
		status int
		after  int64
	}{
		{"suspended", quotareaderstest.Reply{Status: http.StatusForbidden, Body: `{"error":"account suspended"}`}, llm.CodeAccountClosed, llm.ScopeCredential, http.StatusForbidden, 0},
		{"unavailable", quotareaderstest.Reply{Status: http.StatusServiceUnavailable, Body: `{"error":"balance reporting is unavailable"}`}, llm.CodeUnavailable, llm.ScopeEndpoint, http.StatusServiceUnavailable, 0},
		{"rate limited", quotareaderstest.Reply{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"7"}}, Body: `{"error":"too many requests"}`}, llm.CodeRateLimit, llm.ScopeCredential, http.StatusTooManyRequests, 7000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := quotareaderstest.New(t)
			srv.Ollama = &tc.reply
			_, err := readQuota(account(srv, "ollama", srv.Key()))
			e := asLLMError(t, err)
			if e.Code != tc.code || e.Scope != tc.scope || e.Status != tc.status || e.RetryAfterMS != tc.after {
				t.Errorf("error = %+v, want code %s, scope %s, status %d, retry after %d ms", e, tc.code, tc.scope, tc.status, tc.after)
			}
		})
	}
	t.Run("unauthorized", func(t *testing.T) {
		srv := quotareaderstest.New(t)
		key := srv.Key()
		srv.Revoke(key)
		_, err := readQuota(account(srv, "ollama", key))
		if e := asLLMError(t, err); e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Status != http.StatusUnauthorized {
			t.Errorf("error = %+v, want code auth, scope credential, status 401", e)
		}
	})
}

func TestOllamaQuotaRefusesAReplyWithNoBalance(t *testing.T) {
	for name, body := range map[string]string{"not JSON": "<html>", "empty object": `{}`, "no amounts": `{"included":{},"purchased":{}}`} {
		t.Run(name, func(t *testing.T) {
			srv := quotareaderstest.New(t)
			srv.Ollama = &quotareaderstest.Reply{Status: http.StatusOK, Body: body}
			_, err := readQuota(account(srv, "ollama", srv.Key()))
			if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint {
				t.Errorf("error = %+v, want code upstream, scope endpoint", e)
			}
		})
	}
}

func TestZaiQuotaReadsTheScriptsLimits(t *testing.T) {
	srv := quotareaderstest.New(t)
	key := srv.Key()
	q, err := readQuota(account(srv, "zai", key))
	if err != nil {
		t.Fatal(err)
	}

	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet || reqs[0].Path != "/api/monitor/usage/quota/limit" {
		t.Fatalf("requests = %+v, want one GET /api/monitor/usage/quota/limit with no query", reqs)
	}
	if h := reqs[0].Header; h.Get("Authorization") != key || h.Get("Accept-Language") != "en-US,en" {
		t.Errorf("headers = %v, want the key alone in Authorization and the script's Accept-Language", h)
	}
	if q.Plan != "" || q.PlanTier != "" {
		t.Errorf("plan = %q, tier = %q, want none: the usage reply names no plan", q.Plan, q.PlanTier)
	}
	want := []protocol.QuotaLimit{
		{ID: "five_hour", Label: "5-hour token limit", UsedPercent: pf(42), WindowSeconds: 18000},
		{ID: "monthly_mcp", Label: "Monthly MCP usage limit", WindowSeconds: 30 * 24 * 60 * 60, UsedPercent: pf(10), Used: pf(100), Limit: pf(1000), Remaining: pf(900), Feature: true},
	}
	if !reflect.DeepEqual(q.Limits, want) {
		t.Errorf("limits = %+v, want %+v", q.Limits, want)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(q.Raw, &raw); err != nil || len(raw["quota_limit"]) == 0 {
		t.Errorf("raw = %s, want the usage reply under quota_limit", q.Raw)
	}
}

func TestZaiQuotaGivesEachLimitItsOwnID(t *testing.T) {
	srv := quotareaderstest.New(t)
	srv.Zai = &quotareaderstest.Reply{Status: http.StatusOK, Body: `{"data":{"limits":[{"type":"TOKENS_LIMIT","percentage":120},{"type":"TOKENS_LIMIT","percentage":-3},{"type":"OTHER","percentage":5}]}}`}
	q, err := readQuota(account(srv, "zai", srv.Key()))
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Limits) != 2 || q.Limits[0].ID != "five_hour" || *q.Limits[0].UsedPercent != 100 || q.Limits[1].ID != "five_hour_2" || *q.Limits[1].UsedPercent != 0 {
		t.Errorf("limits = %+v, want two token limits with distinct ids, clamped to 0..100, and the unknown type left out", q.Limits)
	}
}

func TestZaiQuotaRefusesAReplyWithNoLimits(t *testing.T) {
	for name, body := range map[string]string{"not JSON": "<html>", "no data": `{"msg":"nope"}`, "no known limit": `{"data":{"limits":[{"type":"OTHER"}]}}`, "no limits": `{"data":{}}`} {
		t.Run(name, func(t *testing.T) {
			srv := quotareaderstest.New(t)
			srv.Zai = &quotareaderstest.Reply{Status: http.StatusOK, Body: body}
			_, err := readQuota(account(srv, "zai", srv.Key()))
			if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint {
				t.Errorf("error = %+v, want code upstream, scope endpoint", e)
			}
		})
	}
}

func TestZaiQuotaReportsAHTTPFailure(t *testing.T) {
	srv := quotareaderstest.New(t)
	key := srv.Key()
	srv.Zai = &quotareaderstest.Reply{Status: http.StatusUnauthorized, Body: `{"msg":"bad token ` + key + `"}`}
	_, err := readQuota(account(srv, "zai", key))
	e := asLLMError(t, err)
	if e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Status != http.StatusUnauthorized {
		t.Errorf("error = %+v, want code auth, scope credential, status 401", e)
	}
	if shown, _ := json.Marshal(e.Message); strings.Contains(string(shown), key) {
		t.Errorf("the error shows the key: %s", shown)
	}
}

func TestZaiBaseURLIsAHostTheScriptSupportsOutsideATest(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "")
	for raw, want := range map[string]string{
		"":                                  "https://api.z.ai",
		"https://api.z.ai/api/anthropic":    "https://api.z.ai",
		"https://open.bigmodel.cn":          "https://open.bigmodel.cn",
		"https://DEV.bigmodel.cn/api/paas/": "https://dev.bigmodel.cn",
	} {
		if got, err := zaiBase(raw); err != nil || got != want {
			t.Errorf("zaiBase(%q) = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"http://api.z.ai", "https://example.com", "https://api.z.ai.example.com", "http://127.0.0.1:9", "::"} {
		if got, err := zaiBase(raw); err == nil {
			t.Errorf("zaiBase(%q) = %q, want a refusal", raw, got)
		} else if e := asLLMError(t, err); e.Code != llm.CodeInvalidRequest || e.Scope != llm.ScopeCredential {
			t.Errorf("zaiBase(%q) error = %+v, want invalid_request on the credential", raw, e)
		}
	}
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	if got, err := zaiBase("http://127.0.0.1:9/"); err != nil || got != "http://127.0.0.1:9" {
		t.Errorf("under test, zaiBase moved to %q, %v; want the settings' host", got, err)
	}
}

func TestOllamaBaseURLMovesOnlyUnderATest(t *testing.T) {
	t.Setenv(protocol.EnvTestLoginHosts, "")
	if got, _ := ollamaBase("http://127.0.0.1:9"); got != "https://ollama.com" {
		t.Errorf("outside a test the host is %q, want https://ollama.com", got)
	}
	t.Setenv(protocol.EnvTestLoginHosts, "1")
	if got, _ := ollamaBase("http://127.0.0.1:9/"); got != "http://127.0.0.1:9" {
		t.Errorf("under test the host is %q, want the settings'", got)
	}
}

func TestQuotaOfAnAccountThatCannotBeRead(t *testing.T) {
	srv := quotareaderstest.New(t)
	key := srv.Key()
	for name, tc := range map[string]struct {
		acct  protocol.Account
		code  string
		scope string
	}{
		"no service":   {protocol.Account{ID: "a", Settings: srv.BaseSettings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}, llm.CodeInvalidRequest, llm.ScopeCredential},
		"bad settings": {protocol.Account{ID: "a", Settings: json.RawMessage(`[1]`), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}, llm.CodeInvalidRequest, llm.ScopeCredential},
		"no key":       {protocol.Account{ID: "a", Settings: srv.Settings("ollama")}, llm.CodeAuth, llm.ScopeCredential},
		"a login":      {protocol.Account{ID: "a", Settings: srv.Settings("ollama"), Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}}, llm.CodeAuth, llm.ScopeCredential},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := readQuota(tc.acct)
			if e := asLLMError(t, err); e.Code != tc.code || e.Scope != tc.scope {
				t.Errorf("error = %+v, want code %s, scope %s", e, tc.code, tc.scope)
			}
		})
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("%d requests went out for accounts that cannot be read, want none", n)
	}
}

func TestQuotaFollowsNoRedirect(t *testing.T) {
	srv := quotareaderstest.New(t)
	srv.Ollama = &quotareaderstest.Reply{Status: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"http://127.0.0.1:1/elsewhere"}}}
	_, err := readQuota(account(srv, "ollama", srv.Key()))
	if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Status != http.StatusBadGateway {
		t.Errorf("error = %+v, want upstream, status 502 for a redirect", e)
	}
}
