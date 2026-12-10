package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func quotaAccount(srv *agtest.Server, access string) protocol.Account {
	return protocol.Account{ID: "ag", Settings: srv.Settings(), Credential: signedIn(access, "r")}
}

func readQuota(acct protocol.Account) (*protocol.Quota, error) {
	return quota(context.Background(), sdk.QuotaCall{ID: "q", Account: acct})
}

func pf(v float64) *float64 { return &v }

func unix(y int, m time.Month, d, h int) int64 {
	return time.Date(y, m, d, h, 0, 0, 0, time.UTC).Unix()
}

func TestQuotaReadsSummaryAndPlan(t *testing.T) {
	srv := agtest.New(t)
	srv.PaidTier = "g1-pro-tier"
	access, _ := srv.Grant()
	q, err := readQuota(quotaAccount(srv, access))
	if err != nil {
		t.Fatal(err)
	}

	var quotaReq, planReq *agtest.Request
	reqs := srv.Requests()
	for i := range reqs {
		switch reqs[i].Path {
		case "/v1internal:retrieveUserQuotaSummary":
			quotaReq = &reqs[i]
		case "/v1internal:loadCodeAssist":
			planReq = &reqs[i]
		}
	}
	if len(reqs) != 2 || quotaReq == nil || planReq == nil {
		t.Fatalf("requests = %+v, want retrieveUserQuotaSummary and loadCodeAssist", reqs)
	}
	for _, r := range reqs {
		if r.Header.Get("Authorization") != "Bearer "+access || r.Header.Get("User-Agent") != clientUserAgent || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s headers = %v, want the bearer token, the Antigravity User-Agent and JSON", r.Path, r.Header)
		}
	}
	var body struct{ Project string }
	if err := json.Unmarshal(quotaReq.Body, &body); err != nil || body.Project != agtest.Project {
		t.Errorf("quota request body = %s, want the credential's project %q", quotaReq.Body, agtest.Project)
	}

	if q.Plan != "Pro" {
		t.Errorf("plan = %q, want Pro (the paid tier)", q.Plan)
	}
	models := []string{"Gemini 3 Pro", "Gemini 3 Flash"}
	want := []protocol.QuotaLimit{
		{ID: "gemini_models_five_hour", Label: "Gemini models 5-hour limit", UsedPercent: pf(60), ResetsAt: unix(2026, 11, 9, 15), WindowSeconds: 18000, Models: models},
		{ID: "gemini_models_weekly", Label: "Gemini models weekly limit", UsedPercent: pf(25), ResetsAt: unix(2026, 11, 14, 0), WindowSeconds: 604800, Models: models},
		{ID: "claude_and_gpt_models_weekly", Label: "Claude and GPT models weekly limit", UsedPercent: pf(0), ResetsAt: unix(2026, 11, 14, 0), WindowSeconds: 604800,
			Models: []string{"Claude Sonnet 4.6", "GPT-OSS 120B"}},
	}
	if !reflect.DeepEqual(q.Limits, want) {
		got, _ := json.Marshal(q.Limits)
		exp, _ := json.Marshal(want)
		t.Errorf("limits:\n got %s\nwant %s", got, exp)
	}
	var raw struct{ Usage, Profile json.RawMessage }
	if err := json.Unmarshal(q.Raw, &raw); err != nil || len(raw.Usage) == 0 || len(raw.Profile) == 0 {
		t.Errorf("raw = %s (%v), want the quota and the code assist replies", q.Raw, err)
	}
}

func TestQuotaPlanFromCurrentTier(t *testing.T) {
	srv := agtest.New(t)
	access, _ := srv.Grant()
	q, err := readQuota(quotaAccount(srv, access))
	if err != nil || q.Plan != "Free" {
		t.Errorf("plan %q, err %v; want Free", q.Plan, err)
	}
}

func TestQuotaUsesAccountSettings(t *testing.T) {
	srv := agtest.New(t)
	access, _ := srv.Grant()
	acct := quotaAccount(srv, access)
	acct.Settings, _ = json.Marshal(map[string]any{"base_url": srv.URL + "/", "auth_base_url": srv.URL, "user_agent": "custom-agent/9"})
	if _, err := readQuota(acct); err != nil {
		t.Fatal(err)
	}
	for _, r := range srv.Requests() {
		if r.Header.Get("User-Agent") != "custom-agent/9" {
			t.Errorf("%s sent User-Agent %q, want the account's", r.Path, r.Header.Get("User-Agent"))
		}
	}
}

func TestQuotaWithoutPlan(t *testing.T) {
	srv := agtest.New(t)
	srv.ProfileStatus = 500
	access, _ := srv.Grant()
	q, err := readQuota(quotaAccount(srv, access))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]json.RawMessage
	if q.Plan != "" || len(q.Limits) != 3 || json.Unmarshal(q.Raw, &raw) != nil || raw["usage"] == nil || raw["profile"] != nil {
		t.Errorf("plan %q, %d limits, raw %s; want no plan, 3 limits and only the quota reply", q.Plan, len(q.Limits), q.Raw)
	}
}

func TestQuotaErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*agtest.Server, string)
		code  string
		scope string
	}{
		{"revoked token", func(s *agtest.Server, a string) { s.Revoke(a) }, llm.CodeAuth, llm.ScopeCredential},
		{"forbidden", func(s *agtest.Server, _ string) { s.QuotaStatus = 403 }, llm.CodePermission, llm.ScopeCredential},
		{"rate limited", func(s *agtest.Server, _ string) { s.QuotaStatus = 429 }, llm.CodeRateLimit, llm.ScopeCredential},
		{"server error", func(s *agtest.Server, _ string) { s.QuotaStatus = 500 }, llm.CodeUpstream, llm.ScopeEndpoint},
		{"not found", func(s *agtest.Server, _ string) { s.QuotaStatus = 404 }, llm.CodeUpstream, llm.ScopeEndpoint},
		{"not JSON", func(s *agtest.Server, _ string) { s.QuotaSummary = "<html>" }, llm.CodeUpstream, llm.ScopeEndpoint},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := agtest.New(t)
			access, _ := srv.Grant()
			tc.setup(srv, access)
			_, err := readQuota(quotaAccount(srv, access))
			var e *llm.Error
			if !errors.As(err, &e) || e.Code != tc.code || e.Scope != tc.scope {
				t.Errorf("err = %+v, want %s with scope %s", err, tc.code, tc.scope)
			}
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		srv := agtest.New(t)
		access, _ := srv.Grant()
		acct := quotaAccount(srv, access)
		srv.Close()
		_, err := readQuota(acct)
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnavailable || !e.Retryable {
			t.Errorf("err = %+v, want a retryable unavailable error", err)
		}
	})
}

func TestQuotaNeedsALoginWithAProject(t *testing.T) {
	srv := agtest.New(t)
	access, _ := srv.Grant()
	noProject := signedIn(access, "r")
	noProject.Data = []byte(`{}`)
	apiKey := &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: access}
	for _, tc := range []struct {
		name string
		c    *protocol.Credential
		code string
	}{{"no project", noProject, llm.CodeAuth}, {"no credential", nil, llm.CodeAuth}, {"api key", apiKey, llm.CodeUnsupported}} {
		_, err := readQuota(protocol.Account{ID: "ag", Settings: srv.Settings(), Credential: tc.c})
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != tc.code || e.Scope != llm.ScopeCredential {
			t.Errorf("%s: err = %+v, want %s with scope credential", tc.name, err, tc.code)
		}
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("%d requests were made for accounts with nothing to read, want none", n)
	}
}

func TestQuotaSummaryLimits(t *testing.T) {
	var qs quotaSummary
	if err := json.Unmarshal([]byte(`{"groups":[
		{"buckets":[
			{"bucketId":"b1","displayName":"Monthly Limit","remainingFraction":2},
			{"bucketId":"b2","displayName":"Credits","remaining_fraction":"-1","reset_time":"bad"},
			{"displayName":"No share"},
			{"bucketId":"b4","description":"Described","window":"hourly","remainingFraction":"0.5"},
			{"bucketId":"b5","displayName":"Daily limit remaining","remainingFraction":0.9}]},
		{"display_name":"Other models","description":"Not a model list","buckets":[
			{"window":"week","remainingFraction":0.2},{"window":"week","remainingFraction":0.3}]},
		{"displayName":"Empty","buckets":[{"remainingFraction":"x"}]}]}`), &qs); err != nil {
		t.Fatal(err)
	}
	got, _ := qs.limits()
	type row struct {
		id, label string
		used      float64
		window    int64
	}
	var rows []row
	for _, l := range got {
		rows = append(rows, row{l.ID, l.Label, *l.UsedPercent, l.WindowSeconds})
	}
	want := []row{
		{"quota_group_1_b2", "Quota Group 1 Credits", 100, 0},
		{"quota_group_1_daily", "Quota Group 1 daily limit", 10, 86400},
		{"quota_group_1_hourly", "Quota Group 1 Described", 50, 0},
		{"quota_group_1_monthly", "Quota Group 1 monthly limit", 0, 0},
		{"other_models_weekly", "Other models weekly limit", 80, 604800},
		{"other_models_weekly_2", "Other models weekly limit", 70, 604800},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("limits:\n got %+v\nwant %+v", rows, want)
	}
	for _, l := range got {
		if l.Models != nil {
			t.Errorf("%s has models %v, but its group names none", l.ID, l.Models)
		}
	}
}

func TestLoginGrantCarriesIdentity(t *testing.T) {
	srv := agtest.New(t)
	access, rt := srv.Grant()
	set, _ := readSettings(srv.Settings())
	g, err := finishLogin(context.Background(), set, &tokenResponse{AccessToken: access, RefreshToken: rt, ExpiresIn: 3600})
	if err != nil {
		t.Fatal(err)
	}
	if want := (map[string]string{"email": agtest.Email}); !reflect.DeepEqual(g.Identity, want) {
		t.Errorf("identity = %v, want %v", g.Identity, want)
	}
	if g.Label != agtest.Email {
		t.Errorf("label = %q, want the e-mail address", g.Label)
	}
	b, _ := json.Marshal(g.Identity)
	for _, secret := range []string{access, rt, clientSecret} {
		if strings.Contains(string(b), secret) {
			t.Errorf("identity %s holds a secret", b)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func blockExternalHosts(t *testing.T) func() []string {
	t.Helper()
	orig := authClient.Transport
	var mu sync.Mutex
	var hosts []string
	authClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		h := r.URL.Hostname()
		if h != "127.0.0.1" && h != "localhost" && h != "::1" {
			mu.Lock()
			hosts = append(hosts, r.URL.Scheme+"://"+r.URL.Host)
			mu.Unlock()
			return nil, fmt.Errorf("blocked external host %s", r.URL.Host)
		}
		return orig.RoundTrip(r)
	})
	t.Cleanup(func() { authClient.Transport = orig })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), hosts...)
	}
}

func quotaHostsAccount(settings map[string]any, access string) protocol.Account {
	raw, _ := json.Marshal(settings)
	return protocol.Account{ID: "ag", Settings: raw, Credential: signedIn(access, "r")}
}

func TestQuotaHostFallback(t *testing.T) {
	blockExternalHosts(t)
	h1, h2, h3 := agtest.New(t), agtest.New(t), agtest.New(t)
	h1.QuotaStatus = 500
	h2.PaidTier = "g1-ultra-tier"
	access, _ := h1.Grant()
	h2.Grant()
	h3.Grant()

	q, err := readQuota(quotaHostsAccount(map[string]any{
		"quota_base_urls": []string{h1.URL, h2.URL, h3.URL},
	}, access))
	if err != nil {
		t.Fatal(err)
	}
	if q.Plan != "Ultra" {
		t.Errorf("plan = %q, want Ultra", q.Plan)
	}
	if len(q.Limits) != 3 {
		t.Errorf("limits = %d, want 3", len(q.Limits))
	}
	if reqs := h1.Requests(); len(reqs) != 1 || reqs[0].Path != "/v1internal:retrieveUserQuotaSummary" {
		t.Errorf("h1 requests = %+v, want only retrieveUserQuotaSummary", reqs)
	}
	if reqs := h2.Requests(); len(reqs) != 2 || reqs[0].Path != "/v1internal:retrieveUserQuotaSummary" || reqs[1].Path != "/v1internal:loadCodeAssist" {
		t.Errorf("h2 requests = %+v, want retrieveUserQuotaSummary then loadCodeAssist", reqs)
	}
	if reqs := h3.Requests(); len(reqs) != 0 {
		t.Errorf("h3 requests = %+v, want none", reqs)
	}
}

func TestQuotaSkipsEmptyGroups(t *testing.T) {
	t.Run("moves on to next host", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		h1.QuotaSummary = `{"groups":[]}`
		h2.PaidTier = "g1-pro-tier"
		access, _ := h1.Grant()
		h2.Grant()

		q, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access))
		if err != nil {
			t.Fatal(err)
		}
		if q.Plan != "Pro" || len(q.Limits) != 3 {
			t.Errorf("plan = %q, limits = %d; want Pro and 3 limits", q.Plan, len(q.Limits))
		}
		if reqs := h1.Requests(); len(reqs) != 1 {
			t.Errorf("h1 requests = %d, want 1", len(reqs))
		}
		if reqs := h2.Requests(); len(reqs) != 2 {
			t.Errorf("h2 requests = %d, want 2", len(reqs))
		}
	})

	t.Run("all empty returns empty quota", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		h1.QuotaSummary = `{"groups":[]}`
		h2.QuotaSummary = `{"groups":[{"displayName":"Empty","buckets":[{}]}]}`
		h2.PaidTier = "g1-pro-tier"
		access, _ := h1.Grant()
		h2.Grant()

		q, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access))
		if err != nil {
			t.Fatal(err)
		}
		if q.Plan != "Pro" || len(q.Limits) != 0 {
			t.Errorf("plan = %q, limits = %d; want Pro and 0 limits", q.Plan, len(q.Limits))
		}
		if reqs := h2.Requests(); len(reqs) != 2 || reqs[1].Path != "/v1internal:loadCodeAssist" {
			t.Errorf("h2 requests = %+v, want retrieveUserQuotaSummary and loadCodeAssist", reqs)
		}
	})

	t.Run("an empty reply beats a later host's error", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		h1.QuotaSummary = `{"groups":[]}`
		h2.QuotaStatus = http.StatusForbidden
		access, _ := h1.Grant()
		h2.Grant()

		q, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access))
		if err != nil {
			t.Fatalf("err = %v, want the first host's empty quota", err)
		}
		if len(q.Limits) != 0 {
			t.Errorf("limits = %d, want 0", len(q.Limits))
		}
	})

	t.Run("groups whose limits are all used up end the search", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		h1.QuotaSummary = `{"groups":[{"displayName":"Gemini Models","buckets":[{"bucketId":"gemini-5h","window":"5h","resetTime":"2026-12-03T15:00:00Z"}]}]}`
		access, _ := h1.Grant()
		h2.Grant()

		if _, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access)); err != nil {
			t.Fatal(err)
		}
		if n := len(h2.Requests()); n != 0 {
			t.Errorf("h2 requests = %d, want none once h1 answered with groups", n)
		}
	})

	t.Run("the first empty reply is kept", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		h1.QuotaSummary = `{"groups":[]}`
		h1.PaidTier = "g1-pro-tier"
		h2.QuotaSummary = `{"groups":[]}`
		access, _ := h1.Grant()
		h2.Grant()

		q, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access))
		if err != nil {
			t.Fatal(err)
		}
		if q.Plan != "Pro" {
			t.Errorf("plan = %q, want Pro from the first host", q.Plan)
		}
		if reqs := h2.Requests(); len(reqs) != 1 {
			t.Errorf("h2 requests = %d, want only its quota summary", len(reqs))
		}
	})
}

func TestQuotaErrorPriority(t *testing.T) {
	t.Run("the first host's error when none answers", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2, h3 := agtest.New(t), agtest.New(t), agtest.New(t)
		h1.QuotaStatus = 404
		h2.QuotaStatus = 502
		h3.QuotaStatus = 500
		access, _ := h1.Grant()
		h2.Grant()
		h3.Grant()

		_, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL, h3.URL},
		}, access))
		var e *llm.Error
		if !errors.As(err, &e) || e.Status != 404 || e.Code != llm.CodeUpstream || e.Scope != llm.ScopeEndpoint {
			t.Errorf("err = %+v, want 404 upstream endpoint error", err)
		}
		if len(h1.Requests()) != 1 || len(h2.Requests()) != 1 || len(h3.Requests()) != 1 {
			t.Errorf("requests = %d, %d, %d; want 1 on each host", len(h1.Requests()), len(h2.Requests()), len(h3.Requests()))
		}
	})

	t.Run("a later host's 403 does not replace the first host's error", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2, h3 := agtest.New(t), agtest.New(t), agtest.New(t)
		h1.QuotaStatus = 500
		h2.QuotaStatus = 403
		h3.QuotaStatus = 500
		access, _ := h1.Grant()
		h2.Grant()
		h3.Grant()

		_, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL, h3.URL},
		}, access))
		var e *llm.Error
		if !errors.As(err, &e) || e.Status != 500 || e.Code == llm.CodePermission {
			t.Errorf("err = %+v, want the first host's 500", err)
		}
	})

	t.Run("unreachable host moves on", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		h2.PaidTier = "g1-pro-tier"
		access, _ := h1.Grant()
		h2.Grant()
		h1.Close()

		q, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access))
		if err != nil {
			t.Fatal(err)
		}
		if q.Plan != "Pro" || len(q.Limits) != 3 {
			t.Errorf("plan = %q, limits = %d; want Pro and 3 limits", q.Plan, len(q.Limits))
		}
	})

	t.Run("all unreachable returns unavailable", func(t *testing.T) {
		blockExternalHosts(t)
		h1, h2 := agtest.New(t), agtest.New(t)
		access, _ := h1.Grant()
		h2.Grant()
		h1.Close()
		h2.Close()

		_, err := readQuota(quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access))
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeUnavailable || !e.Retryable || !strings.Contains(e.Message, h1.URL) {
			t.Errorf("err = %+v, want retryable unavailable error from the first host %s", err, h1.URL)
		}
	})

	t.Run("cancelled context stops immediately", func(t *testing.T) {
		blockExternalHosts(t)
		ctx, cancel := context.WithCancel(context.Background())
		h1, h2 := agtest.New(t), agtest.New(t)
		access, _ := h1.Grant()
		h2.Grant()
		h1.Answer = func(w http.ResponseWriter, r *http.Request) bool {
			cancel()
			w.WriteHeader(http.StatusInternalServerError)
			return true
		}

		_, err := quota(ctx, sdk.QuotaCall{ID: "q", Account: quotaHostsAccount(map[string]any{
			"quota_base_urls": []string{h1.URL, h2.URL},
		}, access)})
		if !errors.Is(err, context.Canceled) {
			t.Errorf("err = %v, want context.Canceled", err)
		}
		if reqs := h2.Requests(); len(reqs) != 0 {
			t.Errorf("h2 requests = %d, want 0 after cancellation", len(reqs))
		}
	})
}

func TestQuotaExplicitBaseURL(t *testing.T) {
	seen := blockExternalHosts(t)
	h1, h2 := agtest.New(t), agtest.New(t)
	h1.QuotaStatus = 500
	access, _ := h1.Grant()
	h2.Grant()

	_, err := readQuota(quotaHostsAccount(map[string]any{"base_url": h1.URL}, access))
	var e *llm.Error
	if !errors.As(err, &e) || e.Status != 500 {
		t.Errorf("explicit base_url err = %+v, want 500", err)
	}
	if len(h1.Requests()) != 1 || len(seen()) != 0 {
		t.Errorf("explicit base_url: h1 saw %d requests and other hosts %v, want 1 and none", len(h1.Requests()), seen())
	}

	q, err := readQuota(quotaHostsAccount(map[string]any{
		"base_url":        h1.URL,
		"quota_base_urls": []string{h1.URL, h2.URL},
	}, access))
	if err != nil {
		t.Fatalf("with quota_base_urls beside base_url, unexpected err = %v", err)
	}
	if len(q.Limits) != 3 || len(h2.Requests()) != 2 {
		t.Errorf("with quota_base_urls: limits=%d h2=%d, want 3 and 2", len(q.Limits), len(h2.Requests()))
	}
}

func TestQuotaBaseURLsOnlyUnderTest(t *testing.T) {
	seen := blockExternalHosts(t)
	h1 := agtest.New(t)
	access, _ := h1.Grant()
	acct := quotaHostsAccount(map[string]any{
		"quota_base_urls": []string{h1.URL},
	}, access)

	t.Setenv(protocol.EnvTestLoginHosts, "")
	if _, err := readQuota(acct); err == nil {
		t.Fatal("without PLUXY_TEST_LOGIN_HOSTS=1, quota unexpectedly succeeded")
	}
	if reqs := h1.Requests(); len(reqs) != 0 {
		t.Errorf("without PLUXY_TEST_LOGIN_HOSTS=1, h1 got %d requests, want 0", len(reqs))
	}
	wantHosts := []string{
		"https://daily-cloudcode-pa.googleapis.com",
		"https://daily-cloudcode-pa.sandbox.googleapis.com",
		"https://cloudcode-pa.googleapis.com",
	}
	if got := seen(); !reflect.DeepEqual(got, wantHosts) {
		t.Errorf("external hosts tried = %v, want %v", got, wantHosts)
	}

	t.Setenv(protocol.EnvTestLoginHosts, "1")
	q, err := readQuota(acct)
	if err != nil {
		t.Fatalf("with PLUXY_TEST_LOGIN_HOSTS=1, unexpected err = %v", err)
	}
	if len(q.Limits) != 3 || len(h1.Requests()) != 2 {
		t.Errorf("with PLUXY_TEST_LOGIN_HOSTS=1: limits=%d h1=%d, want 3 and 2", len(q.Limits), len(h1.Requests()))
	}
}

func TestQuotaPlanTier(t *testing.T) {
	for _, tc := range []struct {
		paidTier string
		wantPlan string
		wantTier string
	}{
		{"", "Free", "free"},
		{"g1-plus-tier", "Plus", "5"},
		{"g1-pro-tier", "Pro", "20"},
		{"g1-ultra-lite-tier", "Ultra Lite", "100"},
		{"g1-ultra-tier", "Ultra", "200"},
		{"standard-tier", "standard-tier", ""},
	} {
		srv := agtest.New(t)
		srv.PaidTier = tc.paidTier
		access, _ := srv.Grant()
		q, err := readQuota(quotaAccount(srv, access))
		if err != nil {
			t.Fatalf("paidTier %q: %v", tc.paidTier, err)
		}
		if q.Plan != tc.wantPlan || q.PlanTier != tc.wantTier {
			t.Errorf("paidTier %q: plan %q, tier %q; want %q, %q", tc.paidTier, q.Plan, q.PlanTier, tc.wantPlan, tc.wantTier)
		}
		if q.PlanTier != "" && !slices.Contains(protocol.PlanTiers, q.PlanTier) {
			t.Errorf("paidTier %q: tier %q is not one of protocol.PlanTiers", tc.paidTier, q.PlanTier)
		}
	}
}
