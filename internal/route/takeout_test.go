package route

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const signInCheckFirst = 30 * time.Minute

func keyRefused() script {
	return fail(llm.Error{Code: llm.CodeAuth, Status: 401, Retryable: true, Scope: llm.ScopeCredential, Message: "Authentication failed for this account"})
}

func TestOneRefusalLeavesTheAccountServing(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused(), ok())
	h.runOK("m")
	h.wantAttempts("a", "b")
	got := h.healthOf("a")
	if got.State != HealthOK || got.Until != nil {
		t.Fatalf("a after one refusal = %+v, want ok: one failure does not take it out", got)
	}
	if f := got.Failures; f == nil || f.Count != 1 || f.Code != llm.CodeAuth || f.Status != 401 || f.Said != "Authentication failed for this account" || !f.Since.Equal(h.now) {
		t.Fatalf("a's failures = %+v, want one refusal with the provider's words", got.Failures)
	}
	h.attempts = nil
	h.runOK("m")
	h.wantAttempts("a")
	if got := h.healthOf("a"); got.Failures != nil {
		t.Fatalf("a after a success = %+v, want its failures cleared", got)
	}
}

func TestThreeRefusalsInARowTakeTheAccountOutUntilItsTimer(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	start := h.now
	for i := range 2 {
		h.runOK("m")
		if got := h.healthOf("a"); got.State != HealthOK || got.Failures == nil || got.Failures.Count != i+1 {
			t.Fatalf("a after %d refusals = %+v, want ok with %d failures", i+1, got, i+1)
		}
		h.now = h.now.Add(time.Minute)
	}
	h.runOK("m")
	h.wantAttempts("a", "b", "a", "b", "a", "b")
	got := h.r.state.Health(Account{ID: "a", Managed: true, Kind: protocol.CredentialAPIKey}, h.now, Hold{})
	if got.State != HealthNeedsLogin || got.Why != "Authentication failed for this account" || got.Source != SourceProvider || got.Action != ActionNewKey {
		t.Fatalf("a after three refusals = %+v, want needs_login with the provider's words and a new key as the fix", got)
	}
	if f := got.Failures; f == nil || f.Count != 3 || !f.Since.Equal(start) || !f.Last.Equal(h.now) {
		t.Fatalf("a's failures = %+v, want three since %v, the last at %v", got.Failures, start, h.now)
	}
	if got.NextCheck == nil || !got.NextCheck.Equal(h.now.Add(signInCheckFirst)) {
		t.Fatalf("a's next check = %v, want in 30 minutes", got.NextCheck)
	}
	h.attempts = nil
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("b")

	h.now = h.now.Add(signInCheckFirst)
	h.attempts = nil
	h.runOK("m")
	h.wantAttempts("a")
	if got := h.healthOf("a"); got.State != HealthOK || got.Failures != nil {
		t.Fatalf("a after its timed try worked = %+v, want ok with no failures", got)
	}
}

func TestAParkedAccountWhoseTryFailsWaitsTwiceAsLong(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	h.takeOut("m")
	h.now = h.now.Add(signInCheckFirst)
	h.attempts = nil
	h.runOK("m")
	h.wantAttempts("a", "b")
	got := h.healthOf("a")
	if got.State != HealthNeedsLogin || got.NextCheck == nil || !got.NextCheck.Equal(h.now.Add(2*signInCheckFirst)) || got.Failures.Count != 4 {
		t.Fatalf("a after a failed try = %+v, want needs_login, four failures and the next try in an hour", got)
	}
}

func TestAParkedAccountComesBackAtOnceWhenItsSignInIsRenewed(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	h.takeOut("m")
	if !h.r.state.Renewed("a") {
		t.Fatal("Renewed = false, want the park ended")
	}
	h.attempts = nil
	h.on("a", ok())
	h.runOK("m")
	h.wantAttempts("a")
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after renewal = %+v, want ok", got)
	}
}

func TestARenewalLeavesAProviderRefusal(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", closed())
	h.takeOut("m")
	if h.r.state.Renewed("a") {
		t.Fatal("Renewed = true, want the ban kept: a closed account does not reopen when its token renews")
	}
	got := h.healthOf("a")
	if got.State != HealthBanned || got.Action != ActionCheckProvider || got.Failures == nil || got.Failures.Code != llm.CodeAccountClosed {
		t.Fatalf("a = %+v, want banned with check_provider as the fix", got)
	}
}

func TestASuccessBetweenRefusalsStartsTheCountAgain(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused(), keyRefused(), ok(), keyRefused(), keyRefused(), ok())
	for range 6 {
		h.runOK("m")
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a = %+v, want ok: never three refusals in a row", got)
	}
}

func TestAQuotaReplyBetweenRefusalsStartsTheCountAgain(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused(), keyRefused(), quotaOut(time.Minute), keyRefused())
	for range 3 {
		h.runOK("m")
	}
	h.now = h.now.Add(2 * time.Minute)
	h.runOK("m")
	if got := h.healthOf("a"); got.State != HealthOK || got.Failures == nil || got.Failures.Count != 1 {
		t.Fatalf("a = %+v, want ok with one failure: the quota reply showed the key works", got)
	}
}

func TestAnOlderSuccessDoesNotClearNewerRefusals(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", ok(), keyRefused())
	s := h.r.Generate(context.Background(), h.req("m"))
	if ev := s.Next(); ev.Type != llm.EventResponseStart {
		t.Fatalf("first event = %+v", ev)
	}
	h.takeOut("m")
	for ev := s.Next(); !ev.Terminal(); ev = s.Next() {
	}
	s.Close()
	if got := h.healthOf("a"); got.State != HealthNeedsLogin {
		t.Fatalf("a = %+v, want needs_login: the success began before the refusals", got)
	}
}

func TestARequestCausedErrorTakesNothingOut(t *testing.T) {
	for _, e := range []llm.Error{
		{Code: llm.CodeInvalidRequest, Status: 400, Scope: llm.ScopeRequest, Message: "max_tokens: too large"},
		{Code: llm.CodeAuth, Status: 401, Retryable: true, Scope: llm.ScopeRequest, Message: "tool not allowed"},
		{Code: llm.CodePermission, Status: 403, Retryable: true, Scope: llm.ScopeRequest, Message: "blocked content"},
	} {
		t.Run(e.Message, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
			h.on("a", fail(e))
			for range 4 {
				h.run(h.req("m"))
			}
			got := h.healthOf("a")
			if got.State != HealthOK || got.Failures != nil {
				t.Fatalf("a = %+v, want ok with no failures counted", got)
			}
			if rt := h.r.state.Runtime(Account{ID: "a"}, h.now); len(rt.Cooldowns) != 0 {
				t.Fatalf("a's cooldowns = %+v, want none", rt.Cooldowns)
			}
			if !slices.Equal(h.attempts, []string{"a", "a", "a", "a"}) {
				t.Fatalf("attempts = %v, want a every time and never b", h.attempts)
			}
		})
	}
}

func TestAModelRefusalRestsTheModelAndCountsNothing(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", fail(llm.Error{Code: llm.CodePermission, Status: 403, Retryable: true, Scope: llm.ScopeModel, Message: "not on your plan"}))
	for range 4 {
		h.runOK("m")
	}
	got := h.healthOf("a")
	if got.State != HealthOK || got.Model != "m" || got.Failures != nil || h.r.state.IsBanned("a") {
		t.Fatalf("a = %+v, want the model resting and no failures counted against the account", got)
	}
}

func TestTheFixFollowsHowTheAccountSignsIn(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	h.takeOut("m")
	for _, c := range []struct {
		a    Account
		want string
	}{
		{Account{ID: "a", Managed: true, Kind: protocol.CredentialOAuth}, ActionSignIn},
		{Account{ID: "a", Managed: true, Kind: protocol.CredentialAPIKey}, ActionNewKey},
		{Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey}}, ActionEditConfig},
	} {
		if got := h.r.state.Health(c.a, h.now, Hold{}); got.Action != c.want {
			t.Errorf("%+v: action %q, want %q", c.a, got.Action, c.want)
		}
	}
	if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{Disabled: true}); got.State != HealthDisabled || got.Action != ActionTurnOn {
		t.Errorf("turned off = %+v, want disabled with turn_on", got)
	}
	if got := h.r.state.Health(Account{ID: "b", Managed: true, Kind: protocol.CredentialOAuth}, h.now, Hold{NeedsLogin: true, Why: "invalid_grant"}); got.State != HealthNeedsLogin || got.Action != ActionSignIn {
		t.Errorf("waiting for a sign-in = %+v, want needs_login with sign_in", got)
	}
}

func TestAPersonTurningAnAccountOffOutlastsItsReturn(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	h.takeOut("m")
	h.r.state.Renewed("a")
	if got := h.r.state.Health(Account{ID: "a"}, h.now, Hold{Disabled: true}); got.State != HealthDisabled {
		t.Fatalf("a = %+v, want disabled: core brought back only what it took out", got)
	}
}

func TestEveryAccountParkedAnswersWithTheFix(t *testing.T) {
	h := newHarness(t, Config{}, accts("a")...)
	h.on("a", keyRefused())
	h.takeOut("m")
	h.attempts = nil
	e := lastError(t, h.run(h.req("m")))
	if e.Code != llm.CodeUnavailable || e.Status != 503 || e.ProviderCode != "account_signed_out" ||
		e.Message != `no account can serve model "m": its provider refused the sign-in or key of every account that serves it; sign in again or enter a new key (pluxy tries again in 30m0s)` {
		t.Fatalf("error = %+v, want a 503 that names the fix and the next try", e)
	}
	e = lastError(t, h.run(Request{AnyModel: true}))
	if e.Message != `no account can take the request: its provider refused the sign-in or key of every account that serves it; sign in again or enter a new key (pluxy tries again in 30m0s)` {
		t.Errorf("a request that names no model: message = %q", e.Message)
	}
	h.wantAttempts()
}

func TestEveryAccountRefusedByItsProviderAnswersWithTheWayBack(t *testing.T) {
	refusedFor := func(words string) script {
		return fail(llm.Error{Code: llm.CodePermission, Status: 402, Retryable: true, Scope: llm.ScopeCredential, Message: words})
	}
	for _, c := range []struct {
		name   string
		a, b   script
		pin    string
		any    bool
		later  time.Duration
		status int
		code   string
		want   string
	}{
		{name: "every account", a: closed(), b: refusedFor("Payment overdue."), status: 403, code: llm.CodeAccountClosed,
			want: `no account can serve model "m": pluxy took out every account that serves it, because the provider kept refusing them; fix it with the provider, then run pluxy account enable (pluxy checks again in 1h0m0s). The provider said: Your account has been suspended.`},
		{name: "the account the request asked for", a: closed(), b: ok(), pin: "a", later: 20 * time.Minute, status: 403, code: llm.CodeAccountClosed,
			want: `account "a" cannot serve model "m": pluxy took it out, because its provider kept refusing it; fix it with the provider, then run pluxy account enable (pluxy checks again in 40m0s). The provider said: Your account has been suspended.`},
		{name: "a refusal beside a refused sign-in", a: keyRefused(), b: refusedFor("Payment overdue."), status: 402, code: llm.CodePermission,
			want: `no account can serve model "m": pluxy took out every account that serves it, because the provider kept refusing them; fix it with the provider, then run pluxy account enable (pluxy checks again in 30m0s). The provider said: Payment overdue.`},
		{name: "a refusal without words", a: refusedFor(""), b: refusedFor(""), status: 402, code: llm.CodePermission,
			want: `no account can serve model "m": pluxy took out every account that serves it, because the provider kept refusing them; fix it with the provider, then run pluxy account enable (pluxy checks again in 1h0m0s)`},
		{name: "a request that names no model", a: closed(), b: closed(), any: true, status: 403, code: llm.CodeAccountClosed,
			want: `no account can take the request: pluxy took out every account that serves it, because the provider kept refusing them; fix it with the provider, then run pluxy account enable (pluxy checks again in 1h0m0s). The provider said: Your account has been suspended.`},
		{name: "no model, and the account it asked for", a: closed(), b: ok(), pin: "a", any: true, status: 403, code: llm.CodeAccountClosed,
			want: `account "a" cannot take the request: pluxy took it out, because its provider kept refusing it; fix it with the provider, then run pluxy account enable (pluxy checks again in 1h0m0s). The provider said: Your account has been suspended.`},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
			h.on("a", c.a)
			h.on("b", c.b)
			h.takeOut("m")
			h.now = h.now.Add(c.later)
			h.attempts = nil
			req := Request{LLM: llm.Request{Model: "m"}, Pin: c.pin}
			if c.any {
				req.LLM.Model, req.AnyModel = "", true
			}
			e := lastError(t, h.run(req))
			if e.Message != c.want || e.Status != c.status || e.Code != c.code {
				t.Errorf("reply %d %s %q\nwant %d %s %q", e.Status, e.Code, e.Message, c.status, c.code, c.want)
			}
			h.wantAttempts()
		})
	}
}

func TestAParkKeepsItsClassAndEvidenceAcrossARestart(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	start := h.now
	h.takeOut("m")
	b, err := json.Marshal(h.r.state.SavedBans())
	if err != nil {
		t.Fatal(err)
	}
	var saved []SavedBan
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	h2 := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h2.now = h.now.Add(time.Minute)
	h2.r.state.LoadBans(saved, h2.now, nil)
	got := h2.healthOf("a")
	if got.State != HealthNeedsLogin || got.Why != "Authentication failed for this account" || got.NextCheck == nil || !got.NextCheck.Equal(h.now.Add(signInCheckFirst)) {
		t.Fatalf("a after a restart = %+v, want needs_login with its words and its next try", got)
	}
	if f := got.Failures; f == nil || f.Count != 3 || f.Code != llm.CodeAuth || f.Status != 401 || !f.Since.Equal(start) || f.Said != "Authentication failed for this account" {
		t.Fatalf("a's failures after a restart = %+v", got.Failures)
	}
	if !h2.r.state.Renewed("a") {
		t.Fatal("Renewed after a restart = false, want the park ended")
	}
}

func TestARenewalThatDoesNotHelpKeepsCounting(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	for range 2 {
		h.runOK("m")
		h.r.state.Renewed("a")
		h.now = h.now.Add(time.Hour)
	}
	if got := h.healthOf("a"); got.State != HealthOK || got.Failures == nil || got.Failures.Count != 2 {
		t.Fatalf("a = %+v, want ok with two failures: renewing the token did not make the key work", got)
	}
	h.runOK("m")
	if got := h.healthOf("a"); got.State != HealthNeedsLogin {
		t.Fatalf("a = %+v, want needs_login after the third refusal", got)
	}
}

func TestATakeOutKeepsNoKeyTheRefusalEchoed(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	const key = "sk-live-abcdef1234567890"
	h.on("a", fail(llm.Error{Code: llm.CodeAuth, Status: 401, Retryable: true, Scope: llm.ScopeCredential, Message: strings.Repeat("x", maxSavedMessage-9) + " " + key}))
	h.takeOut("m")
	got := h.healthOf("a")
	if got.State != HealthNeedsLogin {
		t.Fatalf("a = %+v, want needs_login", got)
	}
	saved, err := json.Marshal(h.r.state.SavedBans())
	if err != nil {
		t.Fatal(err)
	}
	for where, text := range map[string]string{"why": got.Why, "failures": got.Failures.Said, "saved": string(saved)} {
		if strings.Contains(text, key[:6]) {
			t.Errorf("%s = %q, want the key redacted", where, text)
		}
	}
}

func TestChangedSettingsEndAnAccountsBan(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	for range 3 {
		h.runOK("m")
	}
	if got := h.healthOf("a"); got.State != HealthNeedsLogin {
		t.Fatalf("a after three refusals = %+v, want needs_login", got)
	}
	same := func(old, cur *Account) bool { return string(old.Settings) == string(cur.Settings) }
	if err := h.r.SetAccounts([]Account{{ID: "a"}, {ID: "b"}}, same); err != nil {
		t.Fatal(err)
	}
	if got := h.healthOf("a"); got.State != HealthNeedsLogin {
		t.Fatalf("a after accounts set with its settings as they were = %+v, want it still out", got)
	}
	if err := h.r.SetAccounts([]Account{{ID: "a", Settings: json.RawMessage(`{"base_url":"https://gateway.example"}`)}, {ID: "b"}}, same); err != nil {
		t.Fatal(err)
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after its settings changed = %+v, want ok", got)
	}
	h.attempts = nil
	h.runOK("m")
	h.wantAttempts("a", "b")
}

func TestAReloadWithChangedSettingsEndsASignInRefusalButNotAClosure(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "c", "b")...)
	h.on("a", keyRefused())
	h.on("c", closed())
	h.takeOut("m")
	if got := h.healthOf("a"); got.State != HealthNeedsLogin {
		t.Fatalf("a = %+v, want needs_login", got)
	}
	if got := h.healthOf("c"); got.State != HealthBanned {
		t.Fatalf("c = %+v, want banned", got)
	}
	same := func(old, cur *Account) bool { return string(old.Settings) == string(cur.Settings) }
	changed := []Account{withSettings(Account{ID: "a"}, `{"base_url":"https://gateway.example"}`), withSettings(Account{ID: "c"}, `{"base_url":"https://gateway.example"}`), {ID: "b"}}
	r2, err := New(Config{Strategy: StrategyFillFirst}, changed, h.r.attempt, h.r.state)
	if err != nil {
		t.Fatal(err)
	}
	h.r.state.Retain(h.r, r2, same)
	if h.r.state.IsBanned("a") {
		t.Errorf("a after a reload that changed its settings: still banned, want its refusal ended")
	}
	if !h.r.state.IsBanned("c") {
		t.Errorf("c after a reload that changed its settings: not banned, want the closure to stay")
	}
}

func TestAnAnsweredTestEndsASignInRefusalAndLeavesAProviderRefusal(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, accts("a", "b")...)
	h.on("a", keyRefused())
	h.takeOut("m")
	if !h.r.state.Answered(Account{ID: "a"}, "m") {
		t.Fatal("Answered = false for an account out for a refused sign-in, want its refusal ended")
	}
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after an answered test = %+v, want ok", got)
	}
	h.on("b", closed())
	h.takeOut("m")
	if h.r.state.Answered(Account{ID: "b"}, "m") {
		t.Fatal("Answered = true for an account the provider closed, want its refusal to stay")
	}
}
