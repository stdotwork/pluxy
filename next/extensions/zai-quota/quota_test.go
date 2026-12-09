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

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/quotereader"
	"github.com/stdotwork/pluxy/next/quotereader/quotereadertest"
	"github.com/stdotwork/pluxy/next/sdk"
)

var ext = quotereader.Extension(id, version, zai)

func account(srv *quotereadertest.Server, key string) protocol.Account {
	return protocol.Account{ID: "zai", Settings: srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
}

func readQuota(acct protocol.Account) (*protocol.Quota, error) {
	return ext.Quota(context.Background(), sdk.QuotaCall{ID: "q", Account: acct})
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

func TestZaiQuotaReadsTheScriptsLimits(t *testing.T) {
	srv := quotereadertest.New(t)
	key := srv.Key()
	q, err := readQuota(account(srv, key))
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
	srv := quotereadertest.New(t)
	srv.Zai = &quotereadertest.Reply{Status: http.StatusOK, Body: `{"data":{"limits":[{"type":"TOKENS_LIMIT","percentage":120},{"type":"TOKENS_LIMIT","percentage":-3},{"type":"OTHER","percentage":5}]}}`}
	q, err := readQuota(account(srv, srv.Key()))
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
			srv := quotereadertest.New(t)
			srv.Zai = &quotereadertest.Reply{Status: http.StatusOK, Body: body}
			_, err := readQuota(account(srv, srv.Key()))
			if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint {
				t.Errorf("error = %+v, want code upstream, scope endpoint", e)
			}
		})
	}
}

func TestZaiQuotaReportsAHTTPFailure(t *testing.T) {
	srv := quotereadertest.New(t)
	key := srv.Key()
	srv.Zai = &quotereadertest.Reply{Status: http.StatusUnauthorized, Body: `{"msg":"bad token ` + key + `"}`}
	_, err := readQuota(account(srv, key))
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
