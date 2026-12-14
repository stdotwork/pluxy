package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
	"github.com/stdotwork/pluxy/next/wirecase/wirecasetest"
)

func subscriptionAccount(srv *claudetest.Server) protocol.Account {
	access, refresh := srv.Grant()
	return protocol.Account{ID: "claude", Settings: srv.Settings(""),
		Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh}}
}

func readQuota(t *testing.T, acct protocol.Account) (*protocol.Quota, *llm.Error) {
	t.Helper()
	q, err := quota(context.Background(), sdk.QuotaCall{ID: "q", Account: acct})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		t.Fatalf("quota returned %v, want nil or an *llm.Error", err)
	}
	return q, e
}

func limitsByID(t *testing.T, q *protocol.Quota) map[string]protocol.QuotaLimit {
	t.Helper()
	m := map[string]protocol.QuotaLimit{}
	for _, l := range q.Limits {
		if _, dup := m[l.ID]; dup {
			t.Errorf("limit id %q is repeated", l.ID)
		}
		m[l.ID] = l
	}
	return m
}

func at(t *testing.T, s string) int64 {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v.Unix()
}

func near(p *float64, want float64) bool { return p != nil && *p == want }

func TestQuotaReadsUsageAndProfile(t *testing.T) {
	srv := claudetest.New(t)
	acct := subscriptionAccount(srv)
	q, e := readQuota(t, acct)
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}

	reqs := srv.OAuthRequests()
	if len(reqs) != 2 || reqs[0].Prefix != "/api/oauth/usage" || reqs[1].Prefix != "/api/oauth/profile" {
		t.Fatalf("requests = %+v, want GET /api/oauth/usage and /api/oauth/profile", reqs)
	}
	for _, r := range reqs {
		for name, want := range map[string]string{
			"Authorization":     "Bearer " + acct.Credential.AccessToken,
			"Anthropic-Beta":    oauthBeta,
			"Anthropic-Version": anthropicVersion,
			"Accept":            "application/json",
		} {
			if got := r.Header.Get(name); got != want {
				t.Errorf("%s %s = %q, want %q", r.Prefix, name, got, want)
			}
		}
		if r.Header.Get("X-Api-Key") != "" {
			t.Errorf("%s sent an API key header", r.Prefix)
		}
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("the fake saw %d Messages requests, want none (a quota read must not generate)", n)
	}

	if q.Plan != "Max 5x" {
		t.Errorf("plan = %q, want Max 5x", q.Plan)
	}
	ids := []string{}
	for _, l := range q.Limits {
		ids = append(ids, l.ID)
	}
	if got, want := strings.Join(ids, ","), "five_hour,seven_day,seven_day_sonnet,extra_usage"; got != want {
		t.Fatalf("limit ids = %s, want %s (windows the reply leaves null are left out)", got, want)
	}
	l := limitsByID(t, q)
	if x := l["five_hour"]; x.Label != "5-hour limit" || !near(x.UsedPercent, 37) || x.ResetsAt != at(t, "2026-11-09T15:00:00Z") || x.WindowSeconds != 18000 {
		t.Errorf("five_hour = %+v", x)
	}
	if x := l["seven_day"]; x.Label != "Weekly limit" || !near(x.UsedPercent, 12.5) || x.ResetsAt != at(t, "2026-11-14T09:00:00Z") || x.WindowSeconds != 604800 {
		t.Errorf("seven_day = %+v", x)
	}
	if x := l["seven_day_sonnet"]; x.Label != "Weekly Sonnet limit" || !near(x.UsedPercent, 0) {
		t.Errorf("seven_day_sonnet = %+v", x)
	}
	if x := l["extra_usage"]; x.Label != "Extra usage" || !near(x.UsedPercent, 25) || !near(x.Limit, 50) || !near(x.Used, 12.5) || !near(x.Remaining, 37.5) || x.Unit != "usd" {
		t.Errorf("extra_usage = %+v", x)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(q.Raw, &raw); err != nil || len(raw["usage"]) == 0 || len(raw["profile"]) == 0 {
		t.Errorf("raw = %s (%v), want the usage and profile replies", q.Raw, err)
	}
}

func TestQuotaAPIKeyIsUnsupported(t *testing.T) {
	srv := claudetest.New(t)
	_, e := readQuota(t, protocol.Account{ID: "claude", Settings: srv.Settings(""),
		Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}})
	if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || e.Message != sdk.NoPlanQuotaMessage {
		t.Errorf("error = %+v, want code unsupported, scope credential, the shared no-plan wording", e)
	}
	if n := len(srv.OAuthRequests()) + len(srv.Requests()); n != 0 {
		t.Errorf("the fake saw %d requests, want none", n)
	}
}

func TestQuotaExpiredTokenIsAuthError(t *testing.T) {
	srv := claudetest.New(t)
	acct := subscriptionAccount(srv)
	srv.Revoke(acct.Credential.AccessToken)
	_, e := readQuota(t, acct)
	if e == nil || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Status != http.StatusUnauthorized {
		t.Errorf("error = %+v, want code auth, scope credential, status 401", e)
	}
}

func TestQuotaUpstreamFailures(t *testing.T) {
	for _, c := range []struct {
		name      string
		status    int
		code      string
		scope     string
		retryable bool
		waitMS    int64
	}{
		{"rate limited", 429, llm.CodeRateLimit, llm.ScopeCredential, true, 20000},
		{"overloaded", 529, llm.CodeUnavailable, llm.ScopeEndpoint, true, 0},
		{"server error", 500, llm.CodeUpstream, llm.ScopeEndpoint, false, 0},
		{"endpoint missing", 404, llm.CodeNotFound, llm.ScopeEndpoint, false, 0},
	} {
		ts := httptest.NewServer(wirecasetest.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "20")
			w.WriteHeader(c.status)
			_, _ = w.Write([]byte(`{"type":"error","error":{"type":"api_error","message":"no"}}`))
		})))
		settings, _ := json.Marshal(map[string]string{"base_url": ts.URL})
		_, e := readQuota(t, protocol.Account{ID: "claude", Settings: settings, Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "tok"}})
		ts.Close()
		if e == nil || e.Code != c.code || e.Scope != c.scope || e.Retryable != c.retryable || (c.waitMS != 0 && e.RetryAfterMS != c.waitMS) {
			t.Errorf("%s: error = %+v, want code %s, scope %s, retryable %v, wait %d ms", c.name, e, c.code, c.scope, c.retryable, c.waitMS)
		}
	}

	srv := claudetest.New(t)
	acct := subscriptionAccount(srv)
	srv.Close()
	if _, e := readQuota(t, acct); e == nil || e.Code != llm.CodeUnavailable || !e.Retryable {
		t.Errorf("unreachable: error = %+v, want code unavailable, retryable", e)
	}
}

func TestQuotaBadUsageReply(t *testing.T) {
	for name, body := range map[string]string{"not JSON": `<html>`, "not an object": `[1]`, "null": `null`} {
		srv := claudetest.New(t)
		srv.Usage = body
		if _, e := readQuota(t, subscriptionAccount(srv)); e == nil || e.Code != llm.CodeUpstream {
			t.Errorf("%s: error = %+v, want code upstream", name, e)
		}
	}
}

func TestQuotaWithoutProfile(t *testing.T) {
	srv := claudetest.New(t)
	srv.ProfileStatus = http.StatusInternalServerError
	q, e := readQuota(t, subscriptionAccount(srv))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	if q.Plan != "" || len(q.Limits) != 4 {
		t.Errorf("plan %q, %d limits; want no plan and the 4 limits of the usage", q.Plan, len(q.Limits))
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(q.Raw, &raw)
	if _, has := raw["profile"]; has || len(raw["usage"]) == 0 {
		t.Errorf("raw = %s, want the usage reply only", q.Raw)
	}
}

func TestQuotaOtherWindows(t *testing.T) {
	srv := claudetest.New(t)
	srv.Usage = `{
	  "five_hour": {"utilization": "20", "resets_at": null},
	  "seven_day_cowork": {"utilization": 5, "resets_at": "2026-11-14T09:00:00Z"},
	  "iguana_necktie": {"utilization": 8, "resets_at": "2026-11-20T00:00:00Z", "limit_dollars": 100, "used_dollars": 8, "remaining_dollars": 92},
	  "monthly_pool": {"utilization": 1, "resets_at": "2026-12-01T00:00:00Z", "limit_dollars": 10, "used_dollars": 0.1, "remaining_dollars": 9.9},
	  "unrelated": {"something": 1},
	  "extra_usage": {"is_enabled": false, "monthly_limit": null, "used_credits": null, "utilization": null},
	  "limits": [{"kind": "weekly_scoped", "percent": 33, "resets_at": "2026-11-15T00:00:00Z", "is_active": true, "scope": {"model": {"display_name": "Fable"}}}]
	}`
	q, e := readQuota(t, subscriptionAccount(srv))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	l := limitsByID(t, q)
	if len(l) != 6 {
		t.Fatalf("limits = %+v, want 6", q.Limits)
	}
	if x := l["extra_usage"]; !x.Paid || x.Note != "Off." || x.UsedPercent != nil || x.Limit != nil || x.Remaining != nil || x.Unlimited {
		t.Errorf("extra_usage switched off = %+v, want a row with a note and no amounts", x)
	}
	if x := l["five_hour"]; !near(x.UsedPercent, 20) || x.ResetsAt != 0 {
		t.Errorf("five_hour = %+v, want 20%% and no reset time", x)
	}
	if x := l["seven_day_cowork"]; x.Label != "Weekly Cowork limit" || !near(x.UsedPercent, 5) {
		t.Errorf("seven_day_cowork = %+v", x)
	}
	if x := l["cloud_session_credits"]; x.Label != "Cloud session credits" || x.Unit != "usd" || !near(x.Limit, 100) || !near(x.Used, 8) || !near(x.Remaining, 92) || !near(x.UsedPercent, 8) {
		t.Errorf("cloud_session_credits = %+v", x)
	}
	if x := l["monthly_pool"]; x.Label != "monthly_pool" || x.Unit != "usd" || !near(x.Remaining, 9.9) {
		t.Errorf("monthly_pool = %+v", x)
	}
	if x := l["seven_day_fable"]; x.Label != "Weekly Fable limit" || !near(x.UsedPercent, 33) || x.ResetsAt != at(t, "2026-11-15T00:00:00Z") || x.WindowSeconds != 604800 {
		t.Errorf("seven_day_fable = %+v", x)
	}
}

func TestPlanOf(t *testing.T) {
	for _, c := range []struct{ name, profile, plan, tier string }{
		{"team", `{"organization":{"organization_type":"claude_team","subscription_status":"active"},"account":{"has_claude_pro":true}}`, "Team", ""},
		{"lapsed team, flags off", `{"organization":{"organization_type":"claude_team","subscription_status":"canceled"},"account":{"has_claude_max":false,"has_claude_pro":false}}`, "Free", ""},
		{"enterprise, flags off", `{"organization":{"organization_type":"claude_enterprise"},"account":{"has_claude_max":false,"has_claude_pro":false}}`, "Free", ""},
		{"max 20x", `{"organization":{"rate_limit_tier":"default_claude_max_20x"},"account":{"has_claude_max":true}}`, "Max 20x", "200"},
		{"max 5x", `{"organization":{"rate_limit_tier":"default_claude_max_5x"}}`, "Max 5x", "100"},
		{"max of unknown size", `{"account":{"has_claude_max":true,"has_claude_pro":true}}`, "Max", ""},
		{"pro", `{"account":{"has_claude_max":false,"has_claude_pro":"true"}}`, "Pro", "20"},
		{"free", `{"account":{"has_claude_max":false,"has_claude_pro":false}}`, "Free", "free"},
		{"unknown", `{"account":{}}`, "", ""},
		{"not an object", `[]`, "", ""},
	} {
		plan, tier := planOf(json.RawMessage(c.profile))
		if plan != c.plan || tier != c.tier {
			t.Errorf("%s: plan %q, tier %q; want %q, %q", c.name, plan, tier, c.plan, c.tier)
		}
		if tier != "" && !slices.Contains(protocol.PlanTiers, tier) {
			t.Errorf("%s: tier %q is not one of protocol.PlanTiers", c.name, tier)
		}
	}
}

func TestPlanTierReachesCore(t *testing.T) {
	srv := claudetest.New(t)
	q, e := startExtension(t).Quota(context.Background(), subscriptionAccount(srv))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	if q.Plan != "Max 5x" || q.PlanTier != "100" {
		t.Errorf("plan %q, tier %q; want Max 5x, 100", q.Plan, q.PlanTier)
	}
}

func TestLoginGrantsCarryIdentity(t *testing.T) {
	srv := claudetest.New(t)
	acct := subscriptionAccount(srv)
	var tr tokenResponse
	if f := tokenPost(context.Background(), srv.URL+"/v1/oauth/token", map[string]string{
		"grant_type": "refresh_token", "refresh_token": acct.Credential.RefreshToken, "client_id": claudetest.ClientID,
	}, &tr); f != nil {
		t.Fatalf("token request failed: %+v", f)
	}
	want := map[string]string{"email": claudetest.Email, "account_id": claudetest.AccountUUID, "organization_id": claudetest.OrganizationUUID}
	got := tr.identity()
	if len(got) != len(want) {
		t.Errorf("identity = %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("identity[%s] = %q, want %q", k, got[k], v)
		}
	}
	for k, v := range got {
		if v == tr.AccessToken || v == tr.RefreshToken {
			t.Errorf("identity[%s] is a token", k)
		}
	}

	var bare tokenResponse
	bare.Account.EmailAddress = "someone@example.invalid"
	if got := bare.identity(); len(got) != 1 || got["email"] != "someone@example.invalid" {
		t.Errorf("identity of a reply with only an e-mail address = %v", got)
	}
}

func TestQuotaWindowsSayWhatTheyCount(t *testing.T) {
	srv := claudetest.New(t)
	srv.Usage = `{
	  "five_hour": {"utilization": 100, "resets_at": "2026-11-14T09:00:00Z"},
	  "seven_day": {"utilization": 10, "resets_at": "2026-11-15T09:00:00Z"},
	  "seven_day_oauth_apps": {"utilization": 100, "resets_at": "2026-11-15T09:00:00Z"},
	  "seven_day_opus": {"utilization": 100, "resets_at": "2026-11-15T09:00:00Z"},
	  "seven_day_sonnet": {"utilization": 100, "resets_at": "2026-11-15T09:00:00Z"},
	  "seven_day_cowork": {"utilization": 100, "resets_at": "2026-11-15T09:00:00Z"},
	  "iguana_necktie": {"utilization": 100, "resets_at": "2026-11-20T00:00:00Z", "limit_dollars": 100, "used_dollars": 100, "remaining_dollars": 0},
	  "monthly_pool": {"utilization": 100, "resets_at": "2026-12-01T00:00:00Z", "limit_dollars": 10, "used_dollars": 10, "remaining_dollars": 0},
	  "extra_usage": {"is_enabled": true, "monthly_limit": 5000, "used_credits": 100, "utilization": 2},
	  "limits": [{"kind": "weekly_scoped", "percent": 100, "resets_at": "2026-11-15T00:00:00Z", "is_active": true, "scope": {"model": {"display_name": "Fable"}}}]
	}`
	q, e := readQuota(t, subscriptionAccount(srv))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	l := limitsByID(t, q)
	if len(l) != 10 {
		t.Fatalf("limits = %+v, want 10", q.Limits)
	}
	for _, id := range []string{"five_hour", "seven_day", "extra_usage"} {
		if x := l[id]; x.Feature || len(x.Models) != 0 {
			t.Errorf("%s = %+v, want a limit of the whole account", id, x)
		}
	}
	for _, id := range []string{"seven_day_oauth_apps", "seven_day_cowork", "cloud_session_credits", "monthly_pool"} {
		if x := l[id]; !x.Feature || len(x.Models) != 0 {
			t.Errorf("%s = %+v, want a feature's limit", id, x)
		}
	}
	families := map[string][]string{
		"seven_day_sonnet": {"claude-sonnet-4-6", "claude-sonnet-4-5-20250929", "claude-3-7-sonnet-20250219"},
		"seven_day_opus":   {"claude-opus-4-6", "claude-opus-4-20250514"},
		"seven_day_fable":  {"claude-fable-5"},
	}
	for id, some := range families {
		x := l[id]
		if x.Feature {
			t.Errorf("%s = %+v, want a limit of some models, not a feature's", id, x)
		}
		for _, m := range some {
			if !slices.Contains(x.Models, m) {
				t.Errorf("%s models = %v, want %s among them", id, x.Models, m)
			}
		}
		for other, theirs := range families {
			for _, m := range theirs {
				if other != id && slices.Contains(x.Models, m) {
					t.Errorf("%s models = %v, want no %s", id, x.Models, m)
				}
			}
		}
		if slices.Contains(x.Models, "claude-haiku-4-5-20251001") {
			t.Errorf("%s models = %v, want no Haiku", id, x.Models)
		}
	}
}

func TestExtraUsageRowSaysWhyItIsOffOrSpent(t *testing.T) {
	for _, c := range []struct {
		name, body, note string
		percent          float64
		open             bool
	}{
		{"off with a reason", `{"is_enabled": false, "disabled_reason": "org_level_disabled"}`, "Off: org_level_disabled.", -1, false},
		{"off by the user", `{"is_enabled": true, "user_disabled": true}`, "Switched off by the user.", -1, false},
		{"off, no reason", `{"is_enabled": false}`, "Off.", -1, false},
		{"monthly limit reached", `{"is_enabled": true, "monthly_limit": 5000, "used_credits": 5000, "utilization": 100, "spend_limit_reached": true}`, "The monthly spend limit is reached.", 100, false},
		{"on without a cap", `{"is_enabled": true, "monthly_limit": null, "used_credits": 12.5, "utilization": null}`, "", -1, true},
		{"on", `{"is_enabled": true, "monthly_limit": 5000, "used_credits": 120, "utilization": 2.4, "currency": "USD"}`, "", 2.4, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, ok := extraUsage(json.RawMessage(c.body))
			if !ok || !l.Paid || l.ID != "extra_usage" || l.Note != c.note {
				t.Fatalf("limit = %+v, ok %v, want note %q", l, ok, c.note)
			}
			if c.open != (l.Unlimited || l.UsedPercent != nil && *l.UsedPercent < 100) {
				t.Errorf("limit %+v: open = %v, want %v", l, !c.open, c.open)
			}
			if c.percent < 0 && l.UsedPercent != nil || c.percent >= 0 && !near(l.UsedPercent, c.percent) {
				t.Errorf("used percent = %v, want %v", l.UsedPercent, c.percent)
			}
		})
	}
	if _, ok := extraUsage(json.RawMessage(`{}`)); ok {
		t.Errorf("an empty extra usage object made a row")
	}
}
