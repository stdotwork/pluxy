package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const grantBlock = `{
  "eligible": true, "at_limit": false,
  "grants": [
    {"id": "g-session", "label": "Session boost", "type": "session", "resets_left": 2, "ends_at": "2030-01-01T00:00:00Z",
     "clears": ["five_hour"], "usable_now": true},
    {"id": "g-weekly", "type": "weekly", "resets_left": 1, "clears": ["seven_day", "iguana_necktie", "seven_day_omelette"], "usable_now": true, "use_requires_limit": true}
  ]
}`

func cedarQuota(t *testing.T, block string) []protocol.QuotaReset {
	t.Helper()
	srv := claudetest.New(t)
	srv.SetCedarEmber(block)
	q, e := readQuota(t, subscriptionAccount(srv))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	return q.Resets
}

func TestQuotaListsGrantsAsResets(t *testing.T) {
	resets := cedarQuota(t, grantBlock)
	if len(resets) != 2 {
		t.Fatalf("resets = %+v, want two", resets)
	}
	first := resets[0]
	if first.ID != "g-session" || first.Label != "Session boost" || first.Left != 2 || first.ExpiresAt != at(t, "2030-01-01T00:00:00Z") ||
		!slices.Equal(first.Clears, []string{"five_hour"}) || !first.Usable || first.Reason != "" {
		t.Errorf("first = %+v, want the session grant, usable", first)
	}
	second := resets[1]
	if second.Label != "Weekly reset" || !slices.Equal(second.Clears, []string{"seven_day", "seven_day_fable", "seven_day_omelette"}) ||
		second.Usable || second.Reason != "only once a limit is reached" {
		t.Errorf("second = %+v, want the weekly grant held back until a limit is reached", second)
	}
}

func TestQuotaAsksForGrantsAndKeepsThemInRaw(t *testing.T) {
	srv := claudetest.New(t)
	srv.SetCedarEmber(grantBlock)
	q, e := readQuota(t, subscriptionAccount(srv))
	if e != nil {
		t.Fatalf("quota failed: %+v", e)
	}
	if reqs := srv.OAuthRequests(); len(reqs) == 0 || reqs[0].Query != "cedar_ember=1" {
		t.Errorf("requests = %+v, want the usage read to carry cedar_ember=1", reqs)
	}
	if !strings.Contains(string(q.Raw), `"cedar_ember"`) {
		t.Errorf("raw = %s, want the cedar_ember block kept", q.Raw)
	}
}

func TestQuotaWithoutGrantsHasNoResets(t *testing.T) {
	for name, block := range map[string]string{
		"no block":        "",
		"no grants":       `{"eligible": true, "grants": []}`,
		"spent":           `{"eligible": true, "grants": [{"id": "a", "resets_left": 0, "usable_now": true}]}`,
		"bad id":          `{"eligible": true, "grants": [{"id": "A B", "resets_left": 1, "usable_now": true}]}`,
		"no count":        `{"eligible": true, "grants": [{"id": "a", "usable_now": true}]}`,
		"block not shape": `{"eligible": "yes", "grants": "none"}`,
	} {
		srv := claudetest.New(t)
		if block != "" {
			srv.SetCedarEmber(block)
		}
		q, e := readQuota(t, subscriptionAccount(srv))
		if e != nil || len(q.Resets) != 0 {
			t.Errorf("%s: resets = %+v, error %+v, want none", name, q.Resets, e)
		}
	}
}

func TestResetUsability(t *testing.T) {
	now := time.Date(2030, 1, 1, 12, 0, 0, 0, time.UTC)
	future, past := "2030-01-02T00:00:00Z", "2029-12-31T00:00:00Z"
	grant := func(extra string) string {
		return `{"id": "g", "resets_left": 1, "usable_now": true` + extra + `}`
	}
	for name, tc := range map[string]struct {
		block  string
		usable bool
		reason string
	}{
		"plain":                 {`{"eligible": true, "grants": [` + grant("") + `]}`, true, ""},
		"not eligible":          {`{"eligible": false, "ineligible_reason": "tier", "grants": [` + grant("") + `]}`, false, "not eligible: tier"},
		"not eligible why":      {`{"eligible": false, "grants": [` + grant("") + `]}`, false, "not eligible"},
		"paused":                {`{"eligible": true, "grants": [` + grant(`, "paused": true`) + `]}`, false, "paused"},
		"not usable now":        {`{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": false}]}`, false, "not available now"},
		"blank reason":          {`{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": false, "unavailable_reason": " "}]}`, false, "not available now"},
		"empty after cleanup":   {`{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": false, "unavailable_reason": "___"}]}`, false, "not available now"},
		"needs a limit":         {`{"eligible": true, "at_limit": false, "grants": [` + grant(`, "use_requires_limit": true`) + `]}`, false, "only once a limit is reached"},
		"needs a limit, unsaid": {`{"eligible": true, "grants": [` + grant(`, "use_requires_limit": true`) + `]}`, true, ""},
		"odd grant beside":      {`{"eligible": true, "grants": [{"id": "x", "paused": "yes"}, ` + grant("") + `]}`, true, ""},
		"needs a limit, at it":  {`{"eligible": true, "at_limit": true, "grants": [` + grant(`, "use_requires_limit": true`) + `]}`, true, ""},
		"needs_limit":           {`{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": false, "unavailable_reason": "needs_limit"}]}`, false, "only once a limit is reached"},
		"blocked":               {`{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": false, "unavailable_reason": "blocked_seven_day"}]}`, false, "blocked by another limit"},
		"grant cooldown":        {`{"eligible": true, "cooldown_until": "` + future + `", "grants": [{"id": "g", "resets_left": 1, "usable_now": false, "unavailable_reason": "cooldown"}]}`, false, "cooling down until " + future},
		"block cooldown":        {`{"eligible": true, "cooldown_until": "` + future + `", "grants": [` + grant("") + `]}`, false, "cooling down until " + future},
		"cooldown over":         {`{"eligible": true, "cooldown_until": "` + past + `", "grants": [` + grant("") + `]}`, true, ""},
		"not started":           {`{"eligible": true, "grants": [` + grant(`, "starts_at": "`+future+`"`) + `]}`, false, "not started yet"},
		"started":               {`{"eligible": true, "grants": [` + grant(`, "starts_at": "`+past+`", "ends_at": "`+future+`"`) + `]}`, true, ""},
		"ended":                 {`{"eligible": true, "grants": [` + grant(`, "ends_at": "`+past+`"`) + `]}`, false, "expired"},
		"other reason":          {`{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": false, "unavailable_reason": "cannot_clear"}]}`, false, "cannot clear"},
	} {
		resets := resetsFrom(json.RawMessage(tc.block), now, false)
		if len(resets) != 1 || resets[0].Usable != tc.usable || resets[0].Reason != tc.reason {
			t.Errorf("%s: resets = %+v, want usable %v with reason %q", name, resets, tc.usable, tc.reason)
		}
	}
}

func TestResetLabelsFallBackByType(t *testing.T) {
	block := `{"eligible": true, "grants": [
	  {"id": "a", "type": "session", "resets_left": 1}, {"id": "b", "type": "weekly", "resets_left": 1},
	  {"id": "c", "type": "full", "resets_left": 1}, {"id": "d", "label": "  ", "resets_left": 1}]}`
	var labels []string
	for _, r := range resetsFrom(json.RawMessage(block), time.Now(), false) {
		labels = append(labels, r.Label)
	}
	if want := []string{"Five-hour reset", "Weekly reset", "Full reset", "Reset"}; !slices.Equal(labels, want) {
		t.Errorf("labels = %v, want %v", labels, want)
	}
}

func TestResetsKeepAtMostTheLimitCoreTakes(t *testing.T) {
	var grants []string
	for i := 0; i < protocol.MaxQuotaResets+5; i++ {
		grants = append(grants, fmt.Sprintf(`{"id":"g%d","resets_left":1,"usable_now":true}`, i))
	}
	block := `{"eligible":true,"grants":[` + strings.Join(grants, ",") + `]}`
	if n := len(resetsFrom(json.RawMessage(block), time.Now(), false)); n != protocol.MaxQuotaResets {
		t.Errorf("resets = %d, want %d", n, protocol.MaxQuotaResets)
	}
}

func spend(t *testing.T, acct protocol.Account, id, requestID string) (protocol.ResetResult, *llm.Error) {
	t.Helper()
	res, err := useReset(context.Background(), sdk.UseResetCall{ID: "u", Account: acct, Reset: protocol.ResetUse{ID: id, RequestID: requestID}})
	var e *llm.Error
	if err != nil && !errors.As(err, &e) {
		t.Fatalf("useReset returned %v, want nil or an *llm.Error", err)
	}
	return res, e
}

func TestUseResetPostsTheGrantToTheOrganization(t *testing.T) {
	srv := claudetest.New(t)
	srv.SetCedarEmber(grantBlock)
	acct := subscriptionAccount(srv)
	res, e := spend(t, acct, "g-session", "req-0001-abcd")
	if e != nil || res.Outcome != protocol.ResetUsed || res.Message != "resets left: 1" {
		t.Fatalf("result = %+v, error %+v, want used with the count left", res, e)
	}
	claims := srv.Claims()
	if len(claims) != 1 || claims[0].Org != claudetest.OrganizationUUID {
		t.Fatalf("claims = %+v, want one for the profile's organization", claims)
	}
	var body map[string]string
	_ = json.Unmarshal(claims[0].Body, &body)
	if body["program"] != "cedar_ember" || body["grant_id"] != "g-session" || body["request_id"] != "req-0001-abcd" || len(body) != 3 {
		t.Errorf("body = %s, want program, grant id and request id", claims[0].Body)
	}
	for name, want := range map[string]string{
		"Authorization":     "Bearer " + acct.Credential.AccessToken,
		"Anthropic-Beta":    oauthBeta,
		"Anthropic-Version": anthropicVersion,
		"Content-Type":      "application/json",
	} {
		if got := claims[0].Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	q, _ := readQuota(t, acct)
	if len(q.Resets) != 2 || q.Resets[0].Left != 1 {
		t.Errorf("resets after = %+v, want the session grant down to one", q.Resets)
	}
}

func TestUseResetSameRequestIDNeverSpendsTwo(t *testing.T) {
	srv := claudetest.New(t)
	srv.SetCedarEmber(grantBlock)
	acct := subscriptionAccount(srv)
	spend(t, acct, "g-session", "req-0002-abcd")
	res, e := spend(t, acct, "g-session", "req-0002-abcd")
	if e != nil || res.Outcome != protocol.ResetAlreadyUsed {
		t.Errorf("result = %+v, error %+v, want already_used", res, e)
	}
	if q, _ := readQuota(t, acct); q.Resets[0].Left != 1 {
		t.Errorf("resets = %+v, want one spent", q.Resets)
	}
}

func TestUseResetMapsEachResult(t *testing.T) {
	for result, want := range map[string]string{
		"already_used": protocol.ResetAlreadyUsed,
		"not_limited":  protocol.ResetNotNeeded,
		"cooldown":     protocol.ResetUnavailable,
		"ineligible":   protocol.ResetUnavailable,
		"unavailable":  protocol.ResetUnavailable,
	} {
		srv := claudetest.New(t)
		srv.SetCedarEmber(grantBlock)
		srv.ClaimResult = result
		res, e := spend(t, subscriptionAccount(srv), "g-session", "req-0003-abcd")
		if e != nil || res.Outcome != want {
			t.Errorf("%s: result = %+v, error %+v, want %s", result, res, e, want)
		}
		if want == protocol.ResetUnavailable && res.Message != "refused by the test server" {
			t.Errorf("%s: message = %q, want the upstream reason", result, res.Message)
		}
	}
}

func TestUseResetUnknownResultIsAnUpstreamError(t *testing.T) {
	srv := claudetest.New(t)
	srv.SetCedarEmber(grantBlock)
	srv.ClaimResult = "mystery"
	if res, e := spend(t, subscriptionAccount(srv), "g-session", "req-0004-abcd"); e == nil || e.Code != llm.CodeUpstream {
		t.Errorf("result = %+v, error %+v, want an upstream error", res, e)
	}
}

func TestUseResetFailuresAreNotRetried(t *testing.T) {
	for status, want := range map[int]string{http.StatusUnauthorized: llm.CodeAuth, http.StatusForbidden: llm.CodePermission} {
		srv := claudetest.New(t)
		srv.SetCedarEmber(grantBlock)
		srv.ClaimStatus = status
		_, e := spend(t, subscriptionAccount(srv), "g-session", "req-0005-abcd")
		if e == nil || e.Code != want || e.Retryable {
			t.Errorf("status %d: error %+v, want code %s and not retryable", status, e, want)
		}
		if n := len(srv.Claims()); n != 1 {
			t.Errorf("status %d: claims = %d, want the one call, never repeated", status, n)
		}
	}
}

func TestUseResetNeedsAnOrganization(t *testing.T) {
	srv := claudetest.New(t)
	srv.SetCedarEmber(grantBlock)
	srv.Profile = `{"account": {"has_claude_max": true}}`
	if _, e := spend(t, subscriptionAccount(srv), "g-session", "req-0006-abcd"); e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("error = %+v, want unsupported", e)
	}
	if n := len(srv.Claims()); n != 0 {
		t.Errorf("claims = %d, want none without an organization", n)
	}
}

func TestUseResetNeedsASubscription(t *testing.T) {
	srv := claudetest.New(t)
	acct := protocol.Account{ID: "claude", Settings: srv.Settings(""), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: srv.IssueKey()}}
	if _, e := spend(t, acct, "g", "req-0007-abcd"); e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("error = %+v, want unsupported", e)
	}
}

func TestSetupTokenResetsAreListedButNotUsable(t *testing.T) {
	block := `{"eligible": true, "grants": [{"id": "g", "resets_left": 1, "usable_now": true}]}`
	got := resetsFrom(json.RawMessage(block), time.Now(), true)
	if len(got) != 1 || got[0].Usable || got[0].Reason != setupTokenReason {
		t.Fatalf("resets for a setup token = %+v, want one listed, not usable, saying why", got)
	}
}

func TestUseResetRefusesASetupTokenBeforeAskingAnything(t *testing.T) {
	srv := claudetest.New(t)
	srv.SetCedarEmber(grantBlock)
	acct := protocol.Account{ID: "claude", Settings: srv.Settings(""), Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-ant-oat01-setup"}}
	if _, e := spend(t, acct, "g-session", "req-0008-abcd"); e == nil || e.Code != llm.CodeUnsupported {
		t.Errorf("error = %+v, want unsupported", e)
	}
	if o, c := len(srv.OAuthRequests()), len(srv.Claims()); o != 0 || c != 0 {
		t.Errorf("profile and usage reads = %d, claims = %d, want none for a setup token", o, c)
	}
}
