package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func quotaOf(t *testing.T, srv *xaitest.Server, c *protocol.Credential) (*protocol.Quota, error) {
	t.Helper()
	return quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{ID: "grok", Settings: srv.Settings(), Credential: c}})
}

func limitByID(t *testing.T, q *protocol.Quota, id string) protocol.QuotaLimit {
	t.Helper()
	for _, l := range q.Limits {
		if l.ID == id {
			return l
		}
	}
	t.Fatalf("no limit %q in %+v", id, q.Limits)
	return protocol.QuotaLimit{}
}

func f(v float64) *float64 { return &v }

func same(a, b *float64) bool { return a != nil && b != nil && *a == *b }

func TestQuota(t *testing.T) {
	srv := xaitest.New(t)
	access, _ := srv.Grant()
	q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access})
	if err != nil {
		t.Fatal(err)
	}
	reqs := srv.Requests()
	var got []string
	for _, r := range reqs {
		got = append(got, r.Method+" "+r.Path+"?"+r.Query)
		h := r.Header
		if h.Get("Authorization") != "Bearer "+access || h.Get("User-Agent") != "xai-grok-workspace/"+cliVersion || h.Get("X-XAI-Token-Auth") != "xai-grok-cli" ||
			h.Get("x-grok-client-version") != cliVersion || h.Get("x-grok-client-identifier") != "grok-shell" || h.Get("x-authenticateresponse") != "authenticate-response" {
			t.Errorf("%s %s headers %v", r.Method, r.Path, h)
		}
	}
	want := []string{"GET /v1/billing?format=credits", "GET /v1/billing?", "GET /v1/user?include=subscription", "GET /v1/settings?"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("requests %q, want %q", got, want)
	}
	if q.Plan != "SuperGrok" {
		t.Errorf("plan %q", q.Plan)
	}
	if len(q.Limits) != 5 {
		t.Fatalf("limits %+v", q.Limits)
	}
	pu := limitByID(t, q, "product_grok_build")
	if pu.Label != "grok-build (share of the weekly limit)" || !same(pu.UsedPercent, f(30)) || !pu.Feature || pu.ResetsAt != 1794182400 || pu.WindowSeconds != 7*24*3600 {
		t.Errorf("product row %+v", pu)
	}
	w := limitByID(t, q, "weekly")
	if w.Label != "Weekly limit" || !same(w.UsedPercent, f(42.5)) || w.ResetsAt != 1794182400 || w.WindowSeconds != 7*24*3600 {
		t.Errorf("weekly %+v", w)
	}
	m := limitByID(t, q, "monthly_credits")
	if m.Paid || m.Label != "Monthly credits" || m.Unit != "usd" || !same(m.Used, f(150)) || !same(m.Limit, f(150)) || !same(m.Remaining, f(0)) || !same(m.UsedPercent, f(100)) ||
		m.ResetsAt != 1796083200 || m.WindowSeconds != 30*24*3600 {
		t.Errorf("monthly %+v", m)
	}
	o := limitByID(t, q, "pay_as_you_go")
	if o.Label != "Pay as you go" || o.Unit != "usd" || !same(o.Used, f(10)) || !same(o.Limit, f(50)) || !same(o.Remaining, f(40)) || !same(o.UsedPercent, f(20)) || !o.Paid {
		t.Errorf("pay as you go %+v", o)
	}
	p := limitByID(t, q, "prepaid")
	if p.Label != "Prepaid" || p.Unit != "usd" || !same(p.Remaining, f(25)) || !p.Paid {
		t.Errorf("prepaid %+v", p)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(q.Raw, &raw); err != nil || len(raw) != 4 {
		t.Errorf("raw %s: %v", q.Raw, err)
	}
	if strings.Contains(string(q.Raw), access) {
		t.Error("raw holds the token")
	}
}

func TestQuotaAPIKeyUnsupported(t *testing.T) {
	srv := xaitest.New(t)
	_, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.Key()})
	var e *llm.Error
	if !asLLM(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential || e.Message != sdk.NoPlanQuotaMessage {
		t.Errorf("error %v, want unsupported with scope credential and the shared no-plan wording", err)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("%d requests reached the fake for an API key", n)
	}
}

func asLLM(err error, e **llm.Error) bool {
	x, ok := err.(*llm.Error)
	*e = x
	return ok
}

func TestQuotaErrors(t *testing.T) {
	cred := func(srv *xaitest.Server) *protocol.Credential {
		a, _ := srv.Grant()
		return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a}
	}
	t.Run("401", func(t *testing.T) {
		srv := xaitest.New(t)
		a, _ := srv.Grant()
		srv.Revoke(a)
		_, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
		var e *llm.Error
		if !asLLM(err, &e) || e.Code != llm.CodeAuth || e.Scope != llm.ScopeCredential || e.Status != http.StatusUnauthorized {
			t.Errorf("error %#v", err)
		}
	})
	t.Run("429", func(t *testing.T) {
		srv := xaitest.New(t)
		srv.Billing = func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"slow down"}`, http.StatusTooManyRequests)
		}
		_, err := quotaOf(t, srv, cred(srv))
		var e *llm.Error
		if !asLLM(err, &e) || e.Code != llm.CodeRateLimit || e.Scope != llm.ScopeCredential {
			t.Errorf("error %#v", err)
		}
	})
	t.Run("500", func(t *testing.T) {
		srv := xaitest.New(t)
		srv.Billing = func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
		}
		_, err := quotaOf(t, srv, cred(srv))
		var e *llm.Error
		if !asLLM(err, &e) || e.Code != llm.CodeUpstream {
			t.Errorf("error %#v", err)
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		srv := xaitest.New(t)
		c := cred(srv)
		settings := srv.Settings()
		srv.Close()
		_, err := quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{Settings: settings, Credential: c}})
		var e *llm.Error
		if !asLLM(err, &e) || e.Code != llm.CodeUnavailable || !e.Retryable {
			t.Errorf("error %#v", err)
		}
	})
	t.Run("no usage", func(t *testing.T) {
		srv := xaitest.New(t)
		srv.Billing = func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"config":{}}`)) }
		_, err := quotaOf(t, srv, cred(srv))
		var e *llm.Error
		if !asLLM(err, &e) || e.Code != llm.CodeUnsupported || e.Scope != llm.ScopeCredential {
			t.Errorf("error %#v", err)
		}
	})
}

func TestQuotaPartial(t *testing.T) {
	srv := xaitest.New(t)
	srv.Billing = func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/billing" && r.URL.Query().Get("format") == "credits":
			http.Error(w, "no", http.StatusNotFound)
		case r.URL.Path == "/v1/billing":
			w.Write([]byte(`{"config":{"monthlyLimit":{"val":150000},"used":{"val":30000},"onDemandCap":{"val":0}}}`))
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	}
	a, _ := srv.Grant()
	q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
	if err != nil {
		t.Fatal(err)
	}
	if q.Plan != "SuperGrok Heavy" || len(q.Limits) != 1 {
		t.Fatalf("plan %q limits %+v", q.Plan, q.Limits)
	}
	m := limitByID(t, q, "monthly_credits")
	if !same(m.UsedPercent, f(20)) || !same(m.Remaining, f(1200)) || m.ResetsAt != 0 {
		t.Errorf("monthly %+v", m)
	}
}

func TestLoginIdentity(t *testing.T) {
	srv := xaitest.New(t)
	set, _ := readSettings(srv.Settings())
	g, err := deviceLogin(context.Background(), set, promptFunc(func(p protocol.Prompt) { srv.Approve(p.UserCode) }))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Identity) != 2 || g.Identity["email"] != xaitest.Email || g.Identity["sub"] != "user-1" {
		t.Errorf("identity %v", g.Identity)
	}
	var data credentialData
	if err := json.Unmarshal(g.Credential.Data, &data); err != nil || data.Subject != "user-1" {
		t.Errorf("credential data %s keeps no sub", g.Credential.Data)
	}
	renewed, err := refresh(context.Background(), sdk.RefreshCall{Account: protocol.Account{Settings: srv.Settings(), Credential: g.Credential}})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(renewed.Data, &data); err != nil || data.Subject != "user-1" || data.TokenEndpoint != srv.URL+"/oauth2/token" {
		t.Errorf("renewed credential data %s lost the sub or the token endpoint", renewed.Data)
	}
	for k, v := range g.Identity {
		if strings.Contains(v, g.Credential.AccessToken) || strings.Contains(v, g.Credential.RefreshToken) || k == "" {
			t.Errorf("identity %q holds a secret", k)
		}
	}
}

func TestQuotaPlanTier(t *testing.T) {
	for _, tc := range []struct {
		plan     string
		wantTier string
	}{
		{"Free", "free"},
		{"SuperGrok", "30"},
		{"supergrok", "30"},
		{"API Key", "api"},
		{"xAI API", "api"},
		{"SuperGrok Heavy", ""},
	} {
		t.Run("settings/"+tc.plan, func(t *testing.T) {
			srv := xaitest.New(t)
			srv.Billing = func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/billing":
					w.Write([]byte(xaitest.BillingBody))
				case "/v1/settings":
					_ = json.NewEncoder(w).Encode(map[string]string{"subscription_tier_display": tc.plan})
				default:
					http.Error(w, "no", http.StatusNotFound)
				}
			}
			a, _ := srv.Grant()
			q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
			if err != nil {
				t.Fatal(err)
			}
			if q.Plan != tc.plan || q.PlanTier != tc.wantTier {
				t.Errorf("plan %q, tier %q; want %q, %q", q.Plan, q.PlanTier, tc.plan, tc.wantTier)
			}
			if q.PlanTier != "" && !slices.Contains(protocol.PlanTiers, q.PlanTier) {
				t.Errorf("tier %q is not one of protocol.PlanTiers", q.PlanTier)
			}
		})
	}

	for _, tc := range []struct {
		name     string
		limit    int
		wantPlan string
		wantTier string
	}{
		{"allowance SuperGrok", superGrokLimitCents, "SuperGrok", "30"},
		{"allowance SuperGrok Heavy", superGrokHeavyLimitCents, "SuperGrok Heavy", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := xaitest.New(t)
			srv.Billing = func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/billing" && r.URL.Query().Get("format") == "" {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(map[string]any{"config": map[string]any{"monthlyLimit": map[string]int{"val": tc.limit}, "used": map[string]int{"val": 0}}})
					return
				}
				http.Error(w, "no", http.StatusNotFound)
			}
			a, _ := srv.Grant()
			q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
			if err != nil {
				t.Fatal(err)
			}
			if q.Plan != tc.wantPlan || q.PlanTier != tc.wantTier {
				t.Errorf("plan %q, tier %q; want %q, %q", q.Plan, q.PlanTier, tc.wantPlan, tc.wantTier)
			}
		})
	}

	for _, tc := range []struct {
		userTier string
		wantPlan string
		wantTier string
	}{
		{"GrokPro", "SuperGrok", "30"},
		{"SuperGrokPro", "SuperGrok Heavy", ""},
		{"Free", "Free", "free"},
		{"XBasic", "X Basic", ""},
		{"SuperGrokLite", "SuperGrokLite", ""},
	} {
		t.Run("user/"+tc.userTier, func(t *testing.T) {
			srv := xaitest.New(t)
			srv.Billing = func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Path {
				case "/v1/billing":
					w.Write([]byte(xaitest.BillingBody))
				case "/v1/user":
					_ = json.NewEncoder(w).Encode(map[string]string{"subscriptionTier": tc.userTier})
				default:
					http.Error(w, "no", http.StatusNotFound)
				}
			}
			a, _ := srv.Grant()
			q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
			if err != nil {
				t.Fatal(err)
			}
			if q.Plan != tc.wantPlan || q.PlanTier != tc.wantTier {
				t.Errorf("plan %q, tier %q; want %q, %q", q.Plan, q.PlanTier, tc.wantPlan, tc.wantTier)
			}
		})
	}

	t.Run("official api", func(t *testing.T) {
		srv := xaitest.New(t)
		srv.Billing = func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/v1/me" {
				w.Header().Set("Content-Type", "application/json")
				w.Write([]byte(`{"team_blocked":false}`))
				return
			}
			http.Error(w, "no", http.StatusNotFound)
		}
		q, err := quota(context.Background(), sdk.QuotaCall{Account: protocol.Account{
			Settings:   withSettings(t, srv, map[string]any{"official_api": true}),
			Credential: signInAs(srv, "user-1"),
		}})
		if err != nil {
			t.Fatal(err)
		}
		if q.Plan != planOfficialAPI || q.PlanTier != "api" {
			t.Errorf("plan %q, tier %q; want %q, api", q.Plan, q.PlanTier, planOfficialAPI)
		}
	})
}

func TestQuotaPayAsYouGoWithNothingSpentHasRoom(t *testing.T) {
	srv := xaitest.New(t)
	srv.Billing = func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/billing" && r.URL.Query().Get("format") == "credits":
			w.Write([]byte(`{"config":{"currentPeriod":{"type":"BILLING_PERIOD_TYPE_WEEKLY","start":"2026-11-02T00:00:00Z","end":"2026-11-09T00:00:00Z"},"creditUsagePercent":100}}`))
		case r.URL.Path == "/v1/billing":
			w.Write([]byte(`{"config":{"onDemandCap":{"val":"5000"},"billingPeriodEnd":"2026-12-01T00:00:00Z"}}`))
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	}
	a, _ := srv.Grant()
	q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
	if err != nil {
		t.Fatal(err)
	}
	o := limitByID(t, q, "pay_as_you_go")
	if !o.Paid || !same(o.Limit, f(50)) || !same(o.Used, f(0)) || !same(o.Remaining, f(50)) || !same(o.UsedPercent, f(0)) {
		t.Errorf("pay as you go %+v, want $50 left of $50: a field left out is zero", o)
	}
}

func TestQuotaHasNoMonthlyCreditsRowWithoutAmounts(t *testing.T) {
	srv := xaitest.New(t)
	srv.Billing = func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/billing" && r.URL.Query().Get("format") == "credits":
			w.Write([]byte(`{"config":{"currentPeriod":{"type":"BILLING_PERIOD_TYPE_WEEKLY","start":"2026-11-02T00:00:00Z","end":"2026-11-09T00:00:00Z"},"creditUsagePercent":40}}`))
		case r.URL.Path == "/v1/billing":
			w.Write([]byte(`{"config":{"billingPeriodEnd":"2026-12-01T00:00:00Z"}}`))
		default:
			http.Error(w, "no", http.StatusNotFound)
		}
	}
	a, _ := srv.Grant()
	q, err := quotaOf(t, srv, &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: a})
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range q.Limits {
		if l.ID == "monthly_credits" {
			t.Errorf("monthly credits row %+v, want none when the billing reply has no amounts", l)
		}
	}
	if len(q.Limits) == 0 || q.Limits[0].ID != "weekly" {
		t.Errorf("limits %+v, want the weekly limit kept", q.Limits)
	}
}

func TestQuotaReadsThePlanAtMostEveryHalfHour(t *testing.T) {
	srv := xaitest.New(t)
	access, _ := srv.Grant()
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}
	for range 3 {
		q, err := quotaOf(t, srv, c)
		if err != nil || q.Plan != "SuperGrok" {
			t.Fatalf("plan %+v, %v", q, err)
		}
	}
	count := map[string]int{}
	for _, r := range srv.Requests() {
		count[r.Path]++
	}
	if count["/v1/billing"] != 6 || count["/v1/user"] != 1 || count["/v1/settings"] != 1 {
		t.Errorf("requests per path %v, want billing read every time and the plan once", count)
	}
}
