package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/quotereader"
	"github.com/stdotwork/pluxy/next/quotereader/quotereadertest"
	"github.com/stdotwork/pluxy/next/sdk"
)

var ext = quotereader.Extension(id, version, ollama)

func account(srv *quotereadertest.Server, key string) protocol.Account {
	return protocol.Account{ID: "ollama", Settings: srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}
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

func TestOllamaQuotaReadsTheDocumentedBalance(t *testing.T) {
	srv := quotereadertest.New(t)
	key := srv.Key()
	q, err := readQuota(account(srv, key))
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
	srv := quotereadertest.New(t)
	srv.Ollama = &quotereadertest.Reply{Status: http.StatusOK, Body: quotereadertest.OllamaLegacyBalance}
	q, err := readQuota(account(srv, srv.Key()))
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
	srv := quotereadertest.New(t)
	srv.Ollama = &quotereadertest.Reply{Status: http.StatusOK, Body: `{"included":{"balance_usd":0,"allowance_usd":0,"period":{"from":"2026-09-15T09:30:00Z","until":"2026-10-15T09:30:00Z"}},"purchased":{"balance_usd":0}}`}
	q, err := readQuota(account(srv, srv.Key()))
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
		reply  quotereadertest.Reply
		code   string
		scope  string
		status int
		after  int64
	}{
		{"suspended", quotereadertest.Reply{Status: http.StatusForbidden, Body: `{"error":"account suspended"}`}, llm.CodeAccountClosed, llm.ScopeCredential, http.StatusForbidden, 0},
		{"unavailable", quotereadertest.Reply{Status: http.StatusServiceUnavailable, Body: `{"error":"balance reporting is unavailable"}`}, llm.CodeUnavailable, llm.ScopeEndpoint, http.StatusServiceUnavailable, 0},
		{"rate limited", quotereadertest.Reply{Status: http.StatusTooManyRequests, Header: http.Header{"Retry-After": {"7"}}, Body: `{"error":"too many requests"}`}, llm.CodeRateLimit, llm.ScopeCredential, http.StatusTooManyRequests, 7000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := quotereadertest.New(t)
			srv.Ollama = &tc.reply
			_, err := readQuota(account(srv, srv.Key()))
			e := asLLMError(t, err)
			if e.Code != tc.code || e.Scope != tc.scope || e.Status != tc.status || e.RetryAfterMS != tc.after {
				t.Errorf("error = %+v, want code %s, scope %s, status %d, retry after %d ms", e, tc.code, tc.scope, tc.status, tc.after)
			}
		})
	}
	t.Run("unauthorized", func(t *testing.T) {
		srv := quotereadertest.New(t)
		key := srv.Key()
		srv.Revoke(key)
		_, err := readQuota(account(srv, key))
		if e := asLLMError(t, err); e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Status != http.StatusUnauthorized {
			t.Errorf("error = %+v, want code auth, scope credential, status 401", e)
		}
	})
}

func TestOllamaQuotaRefusesAReplyWithNoBalance(t *testing.T) {
	for name, body := range map[string]string{"not JSON": "<html>", "empty object": `{}`, "no amounts": `{"included":{},"purchased":{}}`} {
		t.Run(name, func(t *testing.T) {
			srv := quotereadertest.New(t)
			srv.Ollama = &quotereadertest.Reply{Status: http.StatusOK, Body: body}
			_, err := readQuota(account(srv, srv.Key()))
			if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint {
				t.Errorf("error = %+v, want code upstream, scope endpoint", e)
			}
		})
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
	srv := quotereadertest.New(t)
	key := srv.Key()
	for name, tc := range map[string]struct {
		acct  protocol.Account
		code  string
		scope string
	}{
		"bad settings": {protocol.Account{ID: "a", Settings: json.RawMessage(`[1]`), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}, llm.CodeInvalidRequest, llm.ScopeCredential},
		"no key":       {protocol.Account{ID: "a", Settings: srv.Settings()}, llm.CodeAuth, llm.ScopeCredential},
		"a login":      {protocol.Account{ID: "a", Settings: srv.Settings(), Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "t"}}, llm.CodeAuth, llm.ScopeCredential},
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
	srv := quotereadertest.New(t)
	srv.Ollama = &quotereadertest.Reply{Status: http.StatusTemporaryRedirect, Header: http.Header{"Location": {"http://127.0.0.1:1/elsewhere"}}}
	_, err := readQuota(account(srv, srv.Key()))
	if e := asLLMError(t, err); e.Code != llm.CodeUpstream || e.Status != http.StatusBadGateway {
		t.Errorf("error = %+v, want upstream, status 502 for a redirect", e)
	}
}
