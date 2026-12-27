package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	farFuture = "2099-01-01T00:00:00Z"
	farUnix   = 4070908800
)

func summaryWith(items ...string) string {
	return `{"groups":[{"displayName":"Gemini models","buckets":[
 {"bucketId":"gemini-5h","displayName":"Five Hour Limit","window":"5h","remainingFraction":0.4},
 {"bucketId":"gemini-weekly","displayName":"Weekly Limit","window":"weekly","remainingFraction":0.75}]}],
 "bankedResets":[` + strings.Join(items, ",") + `]}`
}

func readResets(t *testing.T, summary string) []protocol.QuotaReset {
	t.Helper()
	srv := agtest.New(t)
	srv.QuotaSummary = summary
	access, _ := srv.Grant()
	q, err := readQuota(quotaAccount(srv, access))
	if err != nil {
		t.Fatal(err)
	}
	return q.Resets
}

func TestQuotaListsBankedResets(t *testing.T) {
	got := readResets(t, summaryWith(
		`{"resetId":"full","displayLabel":"Weekly refill","expireTime":"`+farFuture+`","claimable":true,"ineligibleReason":"BANKED_QUOTA_RESET_INELIGIBLE_REASON_UNSPECIFIED","remainingCount":2,"bucketIds":["gemini-5h","gemini-weekly","gone"]}`,
		`{"reset_id":"low","display_label":"  ","claimable":false,"ineligible_reason":"BANKED_QUOTA_RESET_INELIGIBLE_REASON_USAGE_BELOW_THRESHOLD","bucket_ids":["gemini-5h"]}`,
		`{"resetId":"manager","claimable":false,"ineligibleReason":"PLAN_MANAGER_ONLY","remainingCount":1}`,
		`{"resetId":"other","claimable":false,"ineligibleReason":"BANKED_QUOTA_RESET_INELIGIBLE_REASON_COOLING_DOWN_NOW"}`,
		`{"resetId":"unspecified","claimable":false,"ineligibleReason":"BANKED_QUOTA_RESET_INELIGIBLE_REASON_UNSPECIFIED"}`,
		`{"resetId":"nothing-said"}`,
	))
	want := []protocol.QuotaReset{
		{ID: "full", Label: "Weekly refill", Left: 2, ExpiresAt: farUnix, Usable: true, Clears: []string{"gemini_models_five_hour", "gemini_models_weekly"}},
		{ID: "low", Label: "Quota reset", Reason: "only once more of the limit is used", Clears: []string{"gemini_models_five_hour"}},
		{ID: "manager", Label: "Quota reset", Left: 1, Reason: "only the plan's manager can use it"},
		{ID: "other", Label: "Quota reset", Reason: "cooling down now"},
		{ID: "unspecified", Label: "Quota reset", Reason: "not available now"},
		{ID: "nothing-said", Label: "Quota reset", Reason: "not available now"},
	}
	if !reflect.DeepEqual(got, want) {
		g, _ := json.Marshal(got)
		w, _ := json.Marshal(want)
		t.Errorf("resets:\n got %s\nwant %s", g, w)
	}
}

func TestQuotaResetDistinguishesSuffixedWindows(t *testing.T) {
	resets := readResets(t, `{"groups":[{"displayName":"Group","buckets":[
		{"bucketId":"a","window":"x","remainingFraction":0.1},
		{"bucketId":"b","window":"x","remainingFraction":0.2},
		{"bucketId":"c","window":"x_2","remainingFraction":0.3}]}],
		"bankedResets":[{"resetId":"refill","claimable":true,"bucketIds":["a","b","c"]}]}`)
	want := []string{"group_x", "group_x_2", "group_x_2_2"}
	if len(resets) != 1 || !reflect.DeepEqual(resets[0].Clears, want) {
		t.Errorf("resets = %+v, want one reset clearing %v", resets, want)
	}
}

func TestQuotaSkipsBankedResetsItCannotOffer(t *testing.T) {
	long := strings.Repeat("x", protocol.MaxResetIDBytes+1)
	got := readResets(t, summaryWith(
		`{"resetId":"empty-count","claimable":true,"remainingCount":0}`,
		`{"resetId":"negative","claimable":true,"remainingCount":-1}`,
		`{"resetId":"string-zero","claimable":true,"remaining_count":"0"}`,
		`{"resetId":"expired","claimable":true,"expireTime":"2020-01-01T00:00:00Z"}`,
		`{"claimable":true}`,
		`{"resetId":"`+long+`","claimable":true}`,
		`{"resetId":7,"claimable":true}`,
		`"not an object"`,
		`{"resetId":"dup","claimable":true}`,
		`{"resetId":"dup","claimable":true,"remainingCount":9}`,
		`{"resetId":"string-count","claimable":true,"remainingCount":"3"}`,
		`{"resetId":"soft-date","claimable":true,"expireTime":"someday"}`,
	))
	var ids []string
	for _, r := range got {
		ids = append(ids, fmt.Sprintf("%s/%d/%d", r.ID, r.Left, r.ExpiresAt))
	}
	want := []string{"dup/0/0", "string-count/3/0", "soft-date/0/0"}
	if !reflect.DeepEqual(ids, want) {
		t.Errorf("resets = %v, want only %v: an odd item is skipped alone", ids, want)
	}
}

func TestQuotaKeepsLimitsWhenBankedResetsAreMalformed(t *testing.T) {
	srv := agtest.New(t)
	srv.QuotaSummary = `{"groups":[{"displayName":"Gemini models","buckets":[{"bucketId":"a","window":"5h","remainingFraction":0.5}]}],"bankedResets":"oops"}`
	access, _ := srv.Grant()
	q, err := readQuota(quotaAccount(srv, access))
	if err != nil || len(q.Limits) != 1 || len(q.Resets) != 0 {
		t.Errorf("quota = %+v, %v, want the limit and no resets", q, err)
	}
}

func TestQuotaKeepsAtMostTheLimitCoreTakes(t *testing.T) {
	var items []string
	for i := range protocol.MaxQuotaResets + 20 {
		items = append(items, fmt.Sprintf(`{"resetId":"r%d","claimable":true}`, i))
	}
	if got := readResets(t, summaryWith(items...)); len(got) != protocol.MaxQuotaResets {
		t.Errorf("resets = %d, want %d", len(got), protocol.MaxQuotaResets)
	}
}

func TestQuotaResetsReadFromTheSummaryOfTheHostThatWon(t *testing.T) {
	blockExternalHosts(t)
	h1, h2 := agtest.New(t), agtest.New(t)
	h1.QuotaSummary = `{"groups":[],"bankedResets":[{"resetId":"from-h1","claimable":true}]}`
	h2.SetBankedResets(agtest.BankedReset{ID: "from-h2", Claimable: true, RemainingCount: 1})
	access, _ := h1.Grant()
	h2.Grant()
	q, err := readQuota(quotaHostsAccount(map[string]any{"quota_base_urls": []string{h1.URL, h2.URL}}, access))
	if err != nil || len(q.Resets) != 1 || q.Resets[0].ID != "from-h2" {
		t.Fatalf("quota = %+v, %v, want the reset of the host whose reply had groups", q, err)
	}
	if r := q.Resets[0]; r.Usable || r.Reason != otherHostReason {
		t.Errorf("reset from a fallback host = %+v, want listed but not usable: a claim goes to the first host", r)
	}
}

func spend(acct protocol.Account, id, requestID string) (protocol.ResetResult, *llm.Error) {
	res, err := useReset(context.Background(), sdk.UseResetCall{ID: "u", Account: acct, Reset: protocol.ResetUse{ID: id, RequestID: requestID}})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		return res, &llm.Error{Code: "test-not-an-llm-error", Message: err.Error()}
	}
	return res, e
}

func claimRequests(srv *agtest.Server) []agtest.Request {
	var out []agtest.Request
	for _, r := range srv.Requests() {
		if r.Path == "/v1internal:claimBankedQuotaReset" {
			out = append(out, r)
		}
	}
	return out
}

func TestUseResetSendsTheClaim(t *testing.T) {
	srv := agtest.New(t)
	srv.SetBankedResets(agtest.BankedReset{ID: "full", Claimable: true, RemainingCount: 2})
	access, _ := srv.Grant()
	res, e := spend(quotaAccount(srv, access), "full", "req-0001-aaaa")
	if e != nil || res.Outcome != protocol.ResetUsed {
		t.Fatalf("use_reset = %+v, %+v, want used", res, e)
	}
	reqs := claimRequests(srv)
	if len(reqs) != 1 || len(srv.Requests()) != 1 {
		t.Fatalf("requests = %+v, want exactly one claim and nothing else", srv.Requests())
	}
	r := reqs[0]
	for name, want := range map[string]string{"Authorization": "Bearer " + access, "User-Agent": clientUserAgent, "Content-Type": "application/json"} {
		if v := r.Header.Get(name); v != want {
			t.Errorf("%s = %q, want %q", name, v, want)
		}
	}
	var body map[string]string
	if err := json.Unmarshal(r.Body, &body); err != nil || !reflect.DeepEqual(body, map[string]string{"project": agtest.Project, "resetId": "full", "requestId": "req-0001-aaaa"}) {
		t.Errorf("body = %s, want project, resetId and requestId only", r.Body)
	}
	if left := srv.BankedResets()[0].RemainingCount; left != 1 {
		t.Errorf("remaining = %d, want 1", left)
	}
}

func TestUseResetSameRequestIDNeverSpendsTwo(t *testing.T) {
	srv := agtest.New(t)
	srv.SetBankedResets(agtest.BankedReset{ID: "full", Claimable: true, RemainingCount: 3})
	access, _ := srv.Grant()
	acct := quotaAccount(srv, access)
	for range 2 {
		if res, e := spend(acct, "full", "req-0001-aaaa"); e != nil || res.Outcome != protocol.ResetUsed {
			t.Fatalf("use_reset = %+v, %+v, want used", res, e)
		}
	}
	if left := srv.BankedResets()[0].RemainingCount; left != 2 {
		t.Errorf("remaining = %d, want 2: the same request id spends once", left)
	}
}

func TestUseResetOutcomes(t *testing.T) {
	srv := agtest.New(t)
	srv.SetBankedResets(agtest.BankedReset{ID: "spent", Claimable: true}, agtest.BankedReset{ID: "low", Claimable: false, RemainingCount: 1})
	access, _ := srv.Grant()
	acct := quotaAccount(srv, access)

	for name, tc := range map[string]struct{ reset, message string }{
		"not found":           {"missing", "cannot be claimed"},
		"failed precondition": {"spent", "cannot be claimed"},
		"not claimable":       {"low", "cannot be claimed"},
	} {
		res, e := spend(acct, tc.reset, "req-"+tc.reset+"-1")
		if e != nil || res.Outcome != protocol.ResetUnavailable || !strings.Contains(res.Message, tc.message) {
			t.Errorf("%s: use_reset = %+v, %+v, want unavailable with the upstream message", name, res, e)
		}
	}

	for name, tc := range map[string]struct {
		status int
		reply  string
		want   string
	}{
		"2xx without a summary":    {200, `{}`, ""},
		"2xx with an empty body":   {200, ``, ""},
		"2xx with a page":          {200, `<html>sign in to the network</html>`, ""},
		"in-band in a list":        {200, `[{"error":{"code":9,"status":"FAILED_PRECONDITION","message":"too early"}}]`, protocol.ResetUnavailable},
		"2xx with a summary":       {200, `{"quotaSummary":{"groups":[]}}`, protocol.ResetUsed},
		"in-band zero code":        {200, `{"error":{"code":0},"quotaSummary":{"groups":[]}}`, protocol.ResetUsed},
		"in-band failed":           {200, `{"error":{"code":9,"message":"no quota to reset"}}`, protocol.ResetUnavailable},
		"in-band status":           {200, `{"error":{"status":"FAILED_PRECONDITION","message":"too early"}}`, protocol.ResetUnavailable},
		"in-band in a response":    {200, `{"response":{"error":{"code":5,"message":"gone"}}}`, protocol.ResetUnavailable},
		"http failed precondition": {400, `{"error":{"code":400,"status":"FAILED_PRECONDITION","message":"too early"}}`, protocol.ResetUnavailable},
		"http not found":           {404, `{"error":{"code":404,"status":"NOT_FOUND","message":"gone"}}`, protocol.ResetUnavailable},
		"http not found by code":   {404, `{"error":{"code":404,"message":"gone"}}`, protocol.ResetUnavailable},
		"message cleaned":          {400, "{\"error\":{\"status\":\"FAILED_PRECONDITION\",\"message\":\"too\\n  early\"}}", protocol.ResetUnavailable},
	} {
		s := agtest.New(t)
		a, _ := s.Grant()
		s.ClaimStatus, s.ClaimReply = tc.status, tc.reply
		res, e := spend(quotaAccount(s, a), "r", "req-0001-aaaa")
		if tc.want == "" {
			if e == nil || res.Outcome != "" {
				t.Errorf("%s: use_reset = %+v, %+v, want an upstream error: the outcome is unknown", name, res, e)
			}
			continue
		}
		if e != nil || res.Outcome != tc.want {
			t.Errorf("%s: use_reset = %+v, %+v, want %s", name, res, e, tc.want)
		}
		if tc.want == protocol.ResetUnavailable && (res.Message == "" || strings.ContainsAny(res.Message, "\n")) {
			t.Errorf("%s: message %q, want the cleaned upstream message", name, res.Message)
		}
	}
}

func TestUseResetFailuresAreErrorsNeverRetried(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		reply  string
		want   string
	}{
		"401":                {401, `{"error":{"code":401,"status":"UNAUTHENTICATED","message":"bad token"}}`, llm.CodeAuth},
		"500":                {500, `{"error":{"code":500,"status":"INTERNAL","message":"boom"}}`, llm.CodeUpstream},
		"429":                {429, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"slow down"}}`, llm.CodeRateLimit},
		"404 without a body": {404, `<html>no such route</html>`, llm.CodeUpstream},
		"in-band unknown":    {200, `{"error":{"code":13,"status":"INTERNAL","message":"boom"}}`, llm.CodeUpstream},
		"in-band odd":        {200, `{"error":"broken"}`, llm.CodeUpstream},
	} {
		srv := agtest.New(t)
		access, _ := srv.Grant()
		srv.ClaimStatus, srv.ClaimReply = tc.status, tc.reply
		res, e := spend(quotaAccount(srv, access), "r", "req-0001-aaaa")
		if e == nil || res.Outcome != "" || e.Code != tc.want || e.Retryable {
			t.Errorf("%s: use_reset = %+v, %+v, want an error with code %s that is not retryable", name, res, e, tc.want)
		}
		if n := len(srv.Claims()); n != 1 {
			t.Errorf("%s: %d claims, want exactly one: it is never retried", name, n)
		}
	}
}

func TestUseResetAfterTheClaimWasSentIsNeverRetriable(t *testing.T) {
	srv := agtest.New(t)
	access, _ := srv.Grant()
	srv.Answer = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1internal:claimBankedQuotaReset" {
			return false
		}
		hj, _ := w.(http.Hijacker)
		conn, _, _ := hj.Hijack()
		conn.Close()
		return true
	}
	res, e := spend(quotaAccount(srv, access), "r", "req-0001-aaaa")
	if e == nil || e.Retryable || res.Outcome != "" {
		t.Errorf("use_reset = %+v, %+v, want a non-retryable error", res, e)
	}
}

func TestUseResetNeverFallsThroughToAnotherHost(t *testing.T) {
	blockExternalHosts(t)
	for name, tc := range map[string]struct {
		status int
		reply  string
	}{
		"server error": {500, `{"error":{"code":500,"status":"INTERNAL","message":"boom"}}`},
		"unavailable":  {400, `{"error":{"code":400,"status":"FAILED_PRECONDITION","message":"too early"}}`},
		"in-band":      {200, `{"error":{"code":13,"message":"boom"}}`},
	} {
		h1, h2, h3 := agtest.New(t), agtest.New(t), agtest.New(t)
		access, _ := h1.Grant()
		h2.Grant()
		h3.Grant()
		h1.ClaimStatus, h1.ClaimReply = tc.status, tc.reply
		for _, h := range []*agtest.Server{h2, h3} {
			h.SetBankedResets(agtest.BankedReset{ID: "r", Claimable: true, RemainingCount: 1})
		}
		spend(quotaHostsAccount(map[string]any{"quota_base_urls": []string{h1.URL, h2.URL, h3.URL}}, access), "r", "req-0001-aaaa")
		if n := len(h1.Claims()); n != 1 {
			t.Errorf("%s: first host got %d claims, want 1", name, n)
		}
		for _, h := range []*agtest.Server{h2, h3} {
			if n := len(h.Requests()); n != 0 {
				t.Errorf("%s: a later host got %d requests, want none: a second claim could spend twice", name, n)
			}
		}
	}
}

func TestUseResetGoesToTheFirstHostTheQuotaReadUses(t *testing.T) {
	blockExternalHosts(t)
	h1, h2 := agtest.New(t), agtest.New(t)
	h1.SetBankedResets(agtest.BankedReset{ID: "r", Claimable: true, RemainingCount: 1})
	access, _ := h1.Grant()
	h2.Grant()
	acct := quotaHostsAccount(map[string]any{"quota_base_urls": []string{h1.URL, h2.URL}}, access)
	if res, e := spend(acct, "r", "req-0001-aaaa"); e != nil || res.Outcome != protocol.ResetUsed {
		t.Fatalf("use_reset = %+v, %+v", res, e)
	}
	if len(h1.Claims()) != 1 || len(h2.Requests()) != 0 {
		t.Errorf("claims on the first host %d, requests on the second %d, want 1 and 0", len(h1.Claims()), len(h2.Requests()))
	}
	acct = quotaHostsAccount(map[string]any{"base_url": h2.URL}, access)
	h2.SetBankedResets(agtest.BankedReset{ID: "r", Claimable: true, RemainingCount: 1})
	if res, e := spend(acct, "r", "req-0002-aaaa"); e != nil || res.Outcome != protocol.ResetUsed || len(h2.Claims()) != 1 {
		t.Errorf("with base_url: use_reset = %+v, %+v, claims %d, want used on base_url", res, e, len(h2.Claims()))
	}
}

func TestUseResetNeedsAnAntigravityLoginWithAProject(t *testing.T) {
	srv := agtest.New(t)
	access, _ := srv.Grant()
	for name, tc := range map[string]struct {
		cred *protocol.Credential
		want string
	}{
		"api key":    {&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}, llm.CodeUnsupported},
		"no login":   {nil, llm.CodeAuth},
		"no project": {&protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access}, llm.CodeAuth},
	} {
		acct := protocol.Account{ID: "ag", Settings: srv.Settings(), Credential: tc.cred}
		if res, e := spend(acct, "r", "req-0001-aaaa"); e == nil || e.Code != tc.want {
			t.Errorf("%s: use_reset = %+v, %+v, want code %s", name, res, e, tc.want)
		}
	}
	if len(srv.Requests()) != 0 {
		t.Errorf("requests = %+v, want none", srv.Requests())
	}
}
