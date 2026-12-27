package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func readQuota(t *testing.T, acct protocol.Account) (*protocol.Quota, *llm.Error) {
	t.Helper()
	q, err := quota(context.Background(), sdk.QuotaCall{ID: "q", Account: acct})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		t.Fatalf("quota returned %v, want nil or an *llm.Error", err)
	}
	return q, e
}

func usageRequests(srv *codextest.Server) []codextest.Request {
	var out []codextest.Request
	for _, r := range srv.Requests() {
		if strings.HasSuffix(r.Path, "/wham/usage") {
			out = append(out, r)
		}
	}
	return out
}

func pct(v float64) *float64 { return &v }

func TestQuotaOptionalReadsFailIndependently(t *testing.T) {
	for _, c := range []struct {
		name, subscriptions, credits string
		end                          int64
		reset                        bool
	}{
		{"subscription unavailable", "", `{"available_count":2,"credits":[{"id":"c1","status":"available"},{"id":"c2","status":"available"}]}`, 0, true},
		{"credits unavailable", `{"active_until":"2031-01-01T00:00:00Z"}`, "", 1924992000, false},
		{"malformed", "<html>", "<html>", 0, false},
		{"invalid fields", `{"active_until":"invalid"}`, `{"available_count":-1}`, 0, false},
		{"absent fields", `{}`, `{}`, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			srv := codextest.New(t)
			srv.Subscriptions, srv.ResetCredits = c.subscriptions, c.credits
			q, e := readQuota(t, testAccount(srv, subscription(srv.IssueToken("text"), "")))
			if e != nil {
				t.Fatalf("quota failed: %+v", e)
			}
			b, _ := json.Marshal(q)
			var result struct {
				PlanEndsAt int64 `json:"plan_ends_at"`
			}
			_ = json.Unmarshal(b, &result)
			if result.PlanEndsAt != c.end {
				t.Errorf("plan_ends_at = %d, want %d", result.PlanEndsAt, c.end)
			}
			if limitByID(q, "reset_credits") != nil {
				t.Errorf("limits = %+v, want no reset_credits limit: banked resets are listed in resets", q.Limits)
			}
			if got := len(q.Resets) == 2; got != c.reset {
				t.Errorf("resets = %+v, want 2: %v", q.Resets, c.reset)
			}
		})
	}
}

func TestQuotaRenewalAndManualResets(t *testing.T) {
	srv := codextest.New(t)
	srv.Subscriptions = `{"active_until":"2031-01-01T00:00:00Z"}`
	srv.ResetCredits = `{"available_count":0,"credits":[]}`
	token := srv.IssueToken("text")
	q, e := readQuota(t, testAccount(srv, subscription(token, "")))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	requests := srv.Requests()
	if len(requests) != 3 {
		t.Fatalf("quota requests = %d, want usage, subscriptions and reset credits", len(requests))
	}
	for i, path := range []string{"/backend-api/wham/usage", "/backend-api/subscriptions?account_id=" + codextest.AccountID, "/backend-api/wham/rate-limit-reset-credits"} {
		if requests[i].Path != path {
			t.Errorf("request %d path = %q, want %q", i, requests[i].Path, path)
		}
		for name, want := range map[string]string{"Authorization": "Bearer " + token, "Chatgpt-Account-Id": codextest.AccountID, "User-Agent": settings{}.userAgent(), "Originator": codexOriginator, "OpenAI-Beta": ""} {
			if got := requests[i].Header.Get(name); got != want {
				t.Errorf("request %d %s = %q, want %q", i, name, got, want)
			}
		}
	}
	b, _ := json.Marshal(q)
	var result struct {
		PlanEndsAt int64 `json:"plan_ends_at"`
	}
	if err := json.Unmarshal(b, &result); err != nil || result.PlanEndsAt != 1924992000 {
		t.Errorf("quota = %s, want plan_ends_at 1924992000", b)
	}
	if limitByID(q, "reset_credits") != nil || len(q.Resets) != 0 || !strings.Contains(string(q.Raw), `"available_count":0`) {
		t.Errorf("quota = %+v raw %s, want no resets, no reset_credits limit and the reset credits kept raw", q, q.Raw)
	}
}

func TestQuotaReadsUsage(t *testing.T) {
	srv := codextest.New(t)
	token := srv.IssueToken("text")
	q, e := readQuota(t, testAccount(srv, subscription(token, "")))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	reqs := usageRequests(srv)
	if len(reqs) != 1 {
		t.Fatalf("usage requests = %d, want 1", len(reqs))
	}
	h := reqs[0].Header
	if reqs[0].Path != "/backend-api/wham/usage" {
		t.Errorf("path = %q, want /backend-api/wham/usage (the base URL without /codex)", reqs[0].Path)
	}
	for name, want := range map[string]string{
		"Authorization":      "Bearer " + token,
		"Chatgpt-Account-Id": codextest.AccountID,
		"User-Agent":         settings{}.userAgent(),
		"Originator":         codexOriginator,
	} {
		if got := h.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if n := len(srv.Requests()); n != 3 {
		t.Errorf("the fake saw %d requests, want three quota reads (a quota read must not generate)", n)
	}

	if q.Plan != "plus" {
		t.Errorf("plan = %q, want plus", q.Plan)
	}
	type want struct {
		id, label string
		used      *float64
		resets    int64
		window    int64
		feature   bool
		models    []string
	}
	spark := []string{"gpt-5.3-codex-spark"}
	wants := []want{
		{"five_hour", "5-hour limit", pct(42), 1794268800, 18000, false, nil},
		{"weekly", "Weekly limit", pct(7.5), 1794668800, 604800, false, nil},
		{"code_review_weekly", "Code review weekly limit", pct(0), 1794768800, 604800, true, nil},
		{"gpt_5_3_codex_spark_five_hour", "GPT-5.3-Codex-Spark 5-hour limit", pct(10), 1794260000, 18000, false, spark},
		{"gpt_5_3_codex_spark_weekly", "GPT-5.3-Codex-Spark weekly limit", pct(3), 1794270000, 604800, false, spark},
	}
	if len(q.Limits) != len(wants)+1 {
		t.Fatalf("limits = %+v, want %d windows and the credit balance", q.Limits, len(wants))
	}
	for i, w := range wants {
		l := q.Limits[i]
		if l.ID != w.id || l.Label != w.label || l.UsedPercent == nil || *l.UsedPercent != *w.used || l.ResetsAt != w.resets || l.WindowSeconds != w.window ||
			l.Feature != w.feature || !slices.Equal(l.Models, w.models) {
			t.Errorf("limits[%d] = %+v, want %+v", i, l, w)
		}
	}
	c := q.Limits[len(wants)]
	if c.ID != "credits" || c.Label != "Credit balance" || c.Remaining == nil || *c.Remaining != 12.5 || c.Unit != "credits" || c.Unlimited || c.Feature || !c.Paid {
		t.Errorf("credit limit = %+v, want a paid balance of 12.5 credits", c)
	}
	var raw struct {
		Usage struct {
			PlanType string `json:"plan_type"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(q.Raw, &raw); err != nil || raw.Usage.PlanType != "plus" {
		t.Errorf("raw = %s (%v), want the usage reply under \"usage\"", q.Raw, err)
	}
}

func TestQuotaFollowsCodexIdentitySetting(t *testing.T) {
	srv := codextest.New(t)
	acct := testAccount(srv, subscription(srv.IssueToken("text"), ""))
	acct.Settings, _ = json.Marshal(map[string]any{"base_url": srv.URL + "/backend-api/codex/", "codex_identity": false})
	if _, e := readQuota(t, acct); e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	h := usageRequests(srv)[0].Header
	if strings.Contains(h.Get("User-Agent"), "codex") {
		t.Errorf("User-Agent = %q, want none of the Codex client's", h.Get("User-Agent"))
	}
	if h.Get("Originator") != codexOriginator || h.Get("Chatgpt-Account-Id") != codextest.AccountID {
		t.Errorf("Originator %q, Chatgpt-Account-Id %q; want %q and %q", h.Get("Originator"), h.Get("Chatgpt-Account-Id"), codexOriginator, codextest.AccountID)
	}
}

func TestQuotaAPIKeyIsUnsupported(t *testing.T) {
	srv := codextest.New(t)
	_, e := readQuota(t, testAccount(srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-test"}))
	if e == nil || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || e.Message != sdk.NoPlanQuotaMessage {
		t.Errorf("error = %+v, want code unsupported, scope credential, the shared no-plan wording", e)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("the fake saw %d requests, want none", n)
	}
}

func TestQuotaErrors(t *testing.T) {
	srv := codextest.New(t)
	for _, c := range []struct {
		name      string
		token     string
		code      string
		retryable bool
		waitMS    int64
	}{
		{"expired token", "not-issued", llm.CodeAuth, true, 0},
		{"rate limited", srv.IssueToken("rate_limited"), llm.CodeRateLimit, true, 20000},
	} {
		_, e := readQuota(t, testAccount(srv, subscription(c.token, "")))
		if e == nil || e.Code != c.code || e.Scope != llm.ScopeCredential || e.Retryable != c.retryable || e.RetryAfterMS != c.waitMS {
			t.Errorf("%s: error = %+v, want code %s, scope credential, retryable %v, wait %d ms", c.name, e, c.code, c.retryable, c.waitMS)
		}
	}

	acct := testAccount(srv, subscription(srv.IssueToken("text"), ""))
	srv.Close()
	if _, e := readQuota(t, acct); e == nil || e.Code != llm.CodeUnavailable || !e.Retryable {
		t.Errorf("unreachable: error = %+v, want code unavailable, retryable", e)
	}
}

func TestQuotaBadReplies(t *testing.T) {
	for name, body := range map[string]string{"not JSON": `<html>`, "not an object": `[1]`, "null": `null`} {
		srv := codextest.New(t)
		srv.Usage = body
		if _, e := readQuota(t, testAccount(srv, subscription(srv.IssueToken("text"), ""))); e == nil || e.Code != llm.CodeUpstream {
			t.Errorf("%s: error = %+v, want code upstream", name, e)
		}
	}
}

func TestQuotaWindows(t *testing.T) {
	const body = `{
	  "plan_type": "team",
	  "rate_limit": {
	    "allowed": false, "limit_reached": true,
	    "primary_window": {"limit_window_seconds": 18000, "reset_after_seconds": 600},
	    "secondary_window": {"used_percent": "55", "limit_window_seconds": 2592000, "reset_at": 1794268800000}
	  },
	  "code_review_rate_limit": {
	    "primary_window": {"used_percent": 140},
	    "secondary_window": {"used_percent": 5}
	  },
	  "credits": {"has_credits": true, "unlimited": true, "balance": null}
	}`
	srv := codextest.New(t)
	srv.Usage = body
	start := time.Now().Unix()
	q, e := readQuota(t, testAccount(srv, subscription(srv.IssueToken("text"), "")))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	got := map[string]protocol.QuotaLimit{}
	for _, l := range q.Limits {
		got[l.ID] = l
	}
	if len(got) != len(q.Limits) || len(got) != 5 {
		t.Fatalf("limits = %+v, want 5 with distinct ids", q.Limits)
	}
	if l := got["five_hour"]; l.UsedPercent == nil || *l.UsedPercent != 100 || l.ResetsAt < start+600 || l.ResetsAt > start+610 {
		t.Errorf("five_hour = %+v, want 100%% used (limit reached), resetting in 600 s", l)
	}
	if l := got["monthly"]; l.Label != "Monthly limit" || l.UsedPercent == nil || *l.UsedPercent != 55 || l.ResetsAt != 1794268800 || l.WindowSeconds != 2592000 {
		t.Errorf("monthly = %+v, want 55%% used, reset at 1794268800", l)
	}
	if l := got["code_review_five_hour"]; l.UsedPercent == nil || *l.UsedPercent != 100 {
		t.Errorf("code_review_five_hour = %+v, want a share clamped to 100", l)
	}
	if l := got["code_review_weekly"]; l.UsedPercent == nil || *l.UsedPercent != 5 {
		t.Errorf("code_review_weekly = %+v, want 5%% used", l)
	}
	if l := got["credits"]; !l.Unlimited || l.Remaining != nil || !l.Paid {
		t.Errorf("credits = %+v, want unlimited and paid", l)
	}
	if q.Plan != "team" {
		t.Errorf("plan = %q, want team", q.Plan)
	}
}

func TestLoginGrantsCarryIdentity(t *testing.T) {
	g, err := grantFrom(&tokenResponse{AccessToken: "opaque", RefreshToken: "r", IDToken: codextest.IDToken()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"email": codextest.Email, "account_id": codextest.AccountID}
	if len(g.Identity) != len(want) || g.Identity["email"] != want["email"] || g.Identity["account_id"] != want["account_id"] {
		t.Errorf("identity = %v, want %v", g.Identity, want)
	}
	if g.Label != codextest.Email {
		t.Errorf("label = %q, want the e-mail address as before", g.Label)
	}
	for k, v := range g.Identity {
		if strings.Contains(v, "opaque") || strings.Contains(k, "token") {
			t.Errorf("identity %q: %q looks like a secret", k, v)
		}
	}

	srv := codextest.New(t)
	k, err := login(context.Background(), sdk.LoginCall{Account: testAccount(srv, nil), Method: "api_key", Input: map[string]string{"api_key": srv.IssueToken("text")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(k.Identity) != 0 {
		t.Errorf("an API key login names an identity: %v", k.Identity)
	}
}

func TestAnAdditionalLimitNamedAfterAModelHoldsOnlyThatModel(t *testing.T) {
	window := func(reset int64) *rateLimit {
		return &rateLimit{PrimaryWindow: &usageWindow{UsedPercent: number{100, true}, ResetAt: number{float64(reset), true}, LimitWindowSeconds: number{fiveHourSeconds, true}}}
	}
	u := usagePayload{Additional: []extraRate{
		{LimitName: "GPT-6.1-Terra", RateLimit: window(1794260000)},
		{LimitName: "Something else", RateLimit: window(1794270000)},
		{LimitName: "GPT-6.1-Codex-Spark", MeteredFeature: "codex_bengalfox", RateLimit: window(1794280000)},
		{MeteredFeature: "codex_bengalfox", RateLimit: window(1794290000)},
	}}
	limits := u.limits(time.Unix(1794000000, 0))
	if len(limits) != 4 {
		t.Fatalf("limits = %+v, want four", limits)
	}
	if l := limits[2]; l.Feature || !slices.Equal(l.Models, []string{"gpt-6.1-codex-spark"}) {
		t.Errorf("a limit named like a model the plan list lacks = %+v, want it held to that model's ID", l)
	}
	if l := limits[3]; !l.Feature || len(l.Models) != 0 {
		t.Errorf("a limit with only a metered feature = %+v, want a feature limit for no model", l)
	}
	if l := limits[0]; l.Feature || !slices.Equal(l.Models, []string{"gpt-6.1-terra"}) {
		t.Errorf("the model's own limit = %+v, want it held to gpt-6.1-terra and not a feature", l)
	}
	if l := limits[1]; !l.Feature || len(l.Models) != 0 {
		t.Errorf("an unnamed limit = %+v, want a feature limit for no model", l)
	}
}

func quotaOf(t *testing.T, usage, resetCredits string) *protocol.Quota {
	t.Helper()
	srv := codextest.New(t)
	srv.Usage, srv.ResetCredits = usage, resetCredits
	q, e := readQuota(t, testAccount(srv, subscription(srv.IssueToken("text"), "")))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	return q
}

func limitByID(q *protocol.Quota, id string) *protocol.QuotaLimit {
	for i := range q.Limits {
		if q.Limits[i].ID == id {
			return &q.Limits[i]
		}
	}
	return nil
}

func TestQuotaPlanTier(t *testing.T) {
	for plan, want := range map[string]string{
		"free": "free", "guest": "free", "free_workspace": "free", "go": "8", "plus": "20",
		"prolite": "100", "pro": "200", "promax": "500", "team": "30", "business": "30",
		"enterprise": "", "edu": "", "k12": "", "something_new": "",
	} {
		q := quotaOf(t, `{"plan_type":"`+plan+`"}`, "")
		if q.PlanTier != want {
			t.Errorf("%s: plan tier = %q, want %q", plan, q.PlanTier, want)
		}
		if want != "" && !slices.Contains(protocol.PlanTiers, q.PlanTier) {
			t.Errorf("%s: %q is not one of protocol.PlanTiers", plan, q.PlanTier)
		}
	}
	if q := quotaOf(t, `{}`, ""); q.Plan != codextest.PlanType || q.PlanTier != "20" {
		t.Errorf("a reply without a plan = %q tier %q, want the sign-in's plus and 20", q.Plan, q.PlanTier)
	}
}

func TestQuotaSpendLimit(t *testing.T) {
	body := func(unit, reset string) string {
		return `{"spend_control":{"reached":false,"individual_limit":{` + unit + `"limit":"500","used":"120.5","remaining":"379.5","used_percent":24,"remaining_percent":76,` + reset + `}}}`
	}
	for _, c := range []struct{ name, unit, want string }{
		{"credit", `"unit":"credit",`, "credits"},
		{"usd", `"unit":"usd",`, "usd"},
		{"no unit", "", "credits"},
	} {
		l := limitByID(quotaOf(t, body(c.unit, `"reset_after_seconds":60,"reset_at":1796789337`), ""), "spend_limit")
		if l == nil || l.Label != "Spend limit" || l.Unit != c.want || l.Feature || l.ResetsAt != 1796789337 ||
			l.Used == nil || *l.Used != 120.5 || l.Limit == nil || *l.Limit != 500 || l.Remaining == nil || *l.Remaining != 379.5 ||
			l.UsedPercent == nil || *l.UsedPercent != 24 || !l.Paid {
			t.Errorf("%s: spend limit = %+v", c.name, l)
		}
	}
	start := time.Now().Unix()
	if l := limitByID(quotaOf(t, body("", `"reset_after_seconds":600`), ""), "spend_limit"); l == nil || l.ResetsAt < start+600 || l.ResetsAt > start+610 {
		t.Errorf("without reset_at = %+v, want a reset in 600 s", l)
	}
	for name, usage := range map[string]string{
		"unknown unit":          body(`"unit":"tokens",`, `"reset_at":1796789337`),
		"reached without limit": `{"spend_control":{"reached":true,"individual_limit":null}}`,
	} {
		if q := quotaOf(t, usage, ""); len(q.Limits) != 0 {
			t.Errorf("%s: limits = %+v, want none", name, q.Limits)
		}
	}
}

func TestQuotaFreeAccountWithNullBalance(t *testing.T) {
	q := quotaOf(t, `{"plan_type":"free",
	  "rate_limit":{"allowed":false,"limit_reached":true,
	    "primary_window":{"used_percent":100,"limit_window_seconds":2592000,"reset_after_seconds":421848,"reset_at":1796789337},
	    "secondary_window":null},
	  "code_review_rate_limit":null,"additional_rate_limits":null,"model_usage":{},
	  "credits":{"has_credits":false,"unlimited":false,"overage_limit_reached":false,"balance":null},
	  "spend_control":{"reached":false,"individual_limit":null}}`, "")
	if q.PlanTier != "free" || len(q.Limits) != 1 || q.Limits[0].ID != "monthly" {
		t.Errorf("tier %q, limits %+v; want free and only the monthly window", q.PlanTier, q.Limits)
	}
}

func TestQuotaAdditionalLimitNamesItsModel(t *testing.T) {
	q := quotaOf(t, `{"additional_rate_limits":[{"limit_name":"GPT-6.1-Terra","metered_feature":"codex_x","normal_model_slug":"gpt-6.1-sol",
	  "rate_limit":{"primary_window":{"used_percent":1,"limit_window_seconds":18000}}}]}`, "")
	if l := limitByID(q, "gpt_6_1_terra_five_hour"); l == nil || l.Feature || !slices.Equal(l.Models, []string{"gpt-6.1-sol"}) {
		t.Errorf("limit = %+v, want it held to gpt-6.1-sol", l)
	}
}

func TestQuotaListsResetCreditsAsResets(t *testing.T) {
	q := quotaOf(t, `{}`, `{"available_count":1,"credits":[
	  {"id":"c1","reset_type":"codex_rate_limits","status":"available","granted_at":"2026-12-01T00:00:00Z","expires_at":"2026-12-31T00:00:00Z","title":"Weekend reset"},
	  {"id":"c2","reset_type":"codex_rate_limits","status":"available","granted_at":"2026-12-01T00:00:00Z","expires_at":null,"title":null},
	  {"id":"c3","reset_type":"codex_rate_limits","status":"redeeming","granted_at":"2026-12-01T00:00:00Z"},
	  {"id":"c4","reset_type":"codex_rate_limits","status":"redeemed","granted_at":"2026-12-01T00:00:00Z"}]}`)
	want := []protocol.QuotaReset{
		{ID: "c1", Label: "Weekend reset", ExpiresAt: 1798675200, Usable: true},
		{ID: "c2", Label: "Full reset", Usable: true},
		{ID: "c3", Label: "Full reset", Reason: "being used"},
	}
	if !slices.EqualFunc(q.Resets, want, func(a, b protocol.QuotaReset) bool {
		return a.ID == b.ID && a.Label == b.Label && a.ExpiresAt == b.ExpiresAt && a.Usable == b.Usable && a.Reason == b.Reason && a.Left == b.Left
	}) {
		t.Errorf("resets = %+v, want %+v", q.Resets, want)
	}
	if limitByID(q, "reset_credits") != nil {
		t.Errorf("limits = %+v, want no reset_credits limit", q.Limits)
	}
	if !strings.Contains(string(q.Raw), "2026-12-31T00:00:00Z") {
		t.Errorf("raw = %s, want the expiry kept", q.Raw)
	}
}

func TestQuotaCreditSignals(t *testing.T) {
	open := func(l *protocol.QuotaLimit) bool {
		return l != nil && l.Paid && (l.Unlimited || l.UsedPercent != nil && *l.UsedPercent < 100 || l.UsedPercent == nil && l.Remaining != nil && *l.Remaining > 0)
	}
	for _, c := range []struct {
		name  string
		quota *protocol.Quota
		limit string
		open  bool
	}{
		{"credits available without a balance", quotaOf(t, `{"credits":{"has_credits":true,"unlimited":false,"balance":null}}`, ""), "credits", true},
		{"credit overage limit reached", quotaOf(t, `{"credits":{"has_credits":true,"overage_limit_reached":true,"balance":"50"}}`, ""), "credits", false},
		{"spend control reached", quotaOf(t, `{"spend_control":{"reached":true,"individual_limit":{"limit":"500","used":"120","remaining":"380","used_percent":24}}}`, ""), "spend_limit", false},
		{"reply says credits, no balance", headerQuota(http.Header{"X-Codex-Credits-Has-Credits": {"true"}}), "credits", true},
		{"reply says no credits", headerQuota(http.Header{"X-Codex-Credits-Has-Credits": {"False"}}), "credits", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.quota == nil {
				t.Fatal("no quota")
			}
			l := limitByID(c.quota, c.limit)
			if l == nil || open(l) != c.open {
				t.Errorf("%s = %+v, want a paid limit with room %v", c.limit, l, c.open)
			}
		})
	}
}
