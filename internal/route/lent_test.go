package route

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type homeCredentials struct {
	err      *llm.Error
	rejected []uint64
	wanted   []string
}

func (c *homeCredentials) LeaseWanted(id string) { c.wanted = append(c.wanted, id) }

func (c *homeCredentials) Credential(context.Context, string, string) (*protocol.Credential, uint64, *llm.Error) {
	if c.err != nil {
		return nil, 0, c.err
	}
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "lent"}, 7, nil
}

func (c *homeCredentials) Rejected(_ context.Context, _ string, version uint64) bool {
	c.rejected = append(c.rejected, version)
	return false
}

func TestALentAccountThatIsRefusedIsNeverTakenOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		lent bool
		want string
	}{
		{"lent", true, HealthOK},
		{"own", false, HealthNeedsLogin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Managed: true, Lent: tc.lent}, Account{ID: "b"})
			creds := &homeCredentials{}
			h.r.UseCredentials(creds)
			h.on("a", keyRefused())
			for range 2 * h.r.state.takeOutAfter {
				h.runOK("m")
				h.now = h.now.Add(time.Minute)
			}
			if len(creds.rejected) == 0 {
				t.Fatal("the account's refusal was never reported to its credentials")
			}
			got := h.r.state.Health(Account{ID: "a", Managed: true, Lent: tc.lent, Kind: protocol.CredentialOAuth}, h.now, Hold{})
			if got.State != tc.want {
				t.Fatalf("a after %d refusals = %+v, want %s", len(creds.rejected), got, tc.want)
			}
			if tc.lent && (got.Until != nil || got.Failures != nil) {
				t.Fatalf("a lent account's refusals were counted: %+v", got)
			}
		})
	}
}

func TestALentAccountWithoutACredentialDoesNotCool(t *testing.T) {
	for _, tc := range []struct {
		name string
		lent bool
		want string
	}{
		{"lent", true, HealthOK},
		{"own", false, HealthCooling},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Managed: true, Lent: tc.lent}, Account{ID: "b"})
			h.r.UseCredentials(&homeCredentials{err: &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeCredential, Retryable: true, Message: "its home has not sent a new sign-in"}})
			h.runOK("m")
			h.wantAttempts("b")
			got := h.healthOf("a")
			if got.State != tc.want {
				t.Fatalf("a after a credential error = %+v, want %s", got, tc.want)
			}
			if tc.lent && (got.Until != nil || got.Failures != nil) {
				t.Fatalf("a lent account's credential error was counted: %+v", got)
			}
		})
	}
}

func TestALentAccountTakenOutEarlierPointsAtItsHome(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Managed: true}, Account{ID: "b"})
	h.r.UseCredentials(&homeCredentials{})
	h.on("a", keyRefused())
	for range h.r.state.takeOutAfter {
		h.runOK("m")
		h.now = h.now.Add(time.Minute)
	}
	lent := Account{ID: "a", Managed: true, Lent: true, Kind: protocol.CredentialOAuth}
	got := h.r.state.Health(lent, h.now, Hold{WaitingForHome: true})
	if got.State != HealthNeedsLogin || got.Action != ActionCheckHome {
		t.Fatalf("a lent account taken out before = %+v, want needs_login with action %s", got, ActionCheckHome)
	}
}

func TestAnAccountWaitingForItsHomeKeepsWhatRoutingKnowsOfIt(t *testing.T) {
	for _, tc := range []struct {
		held string
		want string
	}{
		{HealthWaitingForHome, HealthCooling},
		{HealthNeedsLogin, HealthOK},
	} {
		t.Run(tc.held, func(t *testing.T) {
			a := Account{ID: "a", Managed: true, Lent: true}
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, a, Account{ID: "b"})
			h.r.UseCredentials(&homeCredentials{})
			h.on("a", rateLimited(time.Hour))
			h.runOK("m")
			if got := h.healthOf("a"); got.State != HealthCooling {
				t.Fatalf("a after a rate limit = %+v, want cooling", got)
			}
			held := a
			held.Held = tc.held
			h.setAccounts(held, Account{ID: "b"})
			h.setAccounts(a, Account{ID: "b"})
			if got := h.healthOf("a"); got.State != tc.want {
				t.Fatalf("a after being held as %s and back = %+v, want %s", tc.held, got, tc.want)
			}
		})
	}
}

func TestAnAccountThatChangesOrGoesWhileWaitingForItsHomeStartsAfresh(t *testing.T) {
	waiting := func(a Account) Account { a.Held = HealthWaitingForHome; return a }
	a := Account{ID: "a", Managed: true, Lent: true}
	moved := a
	moved.Settings = []byte(`{"base_url":"https://elsewhere.example"}`)
	needsLogin := a
	needsLogin.Held = HealthNeedsLogin
	for name, steps := range map[string][][]Account{
		"settings changed": {{waiting(a)}, {waiting(moved)}, {moved}},
		"removed":          {{waiting(a)}, {}, {a}},
		"held otherwise":   {{waiting(a)}, {needsLogin}, {a}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, a, Account{ID: "b"})
			h.r.UseCredentials(&homeCredentials{})
			h.on("a", rateLimited(time.Hour))
			h.runOK("m")
			for _, step := range steps {
				h.setAccounts(append(step, Account{ID: "b"})...)
			}
			if got := h.healthOf("a"); got.State != HealthOK {
				t.Fatalf("a after %s = %+v, want a fresh start", name, got)
			}
		})
	}
}

func TestAReloadKeepsWhatRoutingKnowsOfAnAccountWaitingForItsHome(t *testing.T) {
	a := Account{ID: "a", Managed: true, Lent: true}
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, a, Account{ID: "b"})
	h.r.UseCredentials(&homeCredentials{})
	h.on("a", rateLimited(time.Hour))
	h.runOK("m")
	held := a
	held.Held = HealthWaitingForHome
	h.setAccounts(held, Account{ID: "b"})
	next, err := New(Config{Strategy: StrategyFillFirst}, []Account{held, {ID: "b"}}, h.r.attempt, h.r.state)
	if err != nil {
		t.Fatal(err)
	}
	h.r.state.Retain(h.r, next, func(old, cur *Account) bool { return string(old.Settings) == string(cur.Settings) })
	if got := h.healthOf("a"); got.State != HealthCooling {
		t.Fatalf("a after a reload while waiting = %+v, want still cooling", got)
	}
}

func TestAnAccountThatOnlyShowsItsQuotaForAWhileStartsAfresh(t *testing.T) {
	a := Account{ID: "a"}
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, a, Account{ID: "b"})
	h.on("a", rateLimited(time.Hour))
	h.runOK("m")
	quota := a
	quota.QuotaOnly = true
	h.setAccounts(quota, Account{ID: "b"})
	h.setAccounts(a, Account{ID: "b"})
	if got := h.healthOf("a"); got.State != HealthOK {
		t.Fatalf("a after a spell as quota only = %+v, want a fresh start", got)
	}
}

func wantWaitingForHome(t *testing.T, e *llm.Error) {
	t.Helper()
	if e.Code != llm.CodeUnavailable || e.Status != 503 || e.ProviderCode != "waiting_for_home" || e.RetryAfterMS <= 0 {
		t.Fatalf("error = %+v, want a 503 waiting_for_home with a retry wait", e)
	}
}

func TestARefusedLentTokenTheHomeDoesNotReplaceAnswers503NotTheProvidersAuthError(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a", Managed: true, Lent: true})
	h.r.UseCredentials(&homeCredentials{})
	h.on("a", keyRefused())
	wantWaitingForHome(t, lastError(t, h.run(h.req("m"))))
}

func TestARefusedLentTokenStillMovesOnToAnotherAccount(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Managed: true, Lent: true}, Account{ID: "b"})
	h.r.UseCredentials(&homeCredentials{})
	h.on("a", keyRefused())
	h.runOK("m")
	h.wantAttempts("a", "b")
}

func TestAccountsWaitingForTheirHomeAnswer503AndOtherHeldStatesKeepTheirReply(t *testing.T) {
	for _, tc := range []struct {
		name    string
		held    []string
		waiting bool
	}{
		{"waiting", []string{HealthWaitingForHome}, true},
		{"waiting beside a turned-off one", []string{HealthWaitingForHome, HealthDisabled}, true},
		{"turned off", []string{HealthDisabled}, false},
		{"needs a sign-in", []string{HealthNeedsLogin}, false},
		{"on hold", []string{HealthBanned, HealthDisabled}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var accounts []Account
			for i, state := range tc.held {
				accounts = append(accounts, Account{ID: string(rune('a' + i)), Models: []ModelEntry{{Name: "m"}}, Held: state})
			}
			h := newHarness(t, Config{}, accounts...)
			e := lastError(t, h.run(h.req("m")))
			if !tc.waiting {
				if e.Code != llm.CodeNotFound || e.ProviderCode != "model_not_found" {
					t.Fatalf("error = %+v, want the 404 model_not_found a held account has always got", e)
				}
				return
			}
			wantWaitingForHome(t, e)
			if !strings.Contains(e.Message, "waiting for your home") {
				t.Fatalf("message = %q, want it to say the account waits for the home", e.Message)
			}
		})
	}
}

func TestAWaitingForHomeAnswerKeepsItsRetryWaitAndIsNotMarkedExhausted(t *testing.T) {
	h := newHarness(t, Config{}, Account{ID: "a", Models: []ModelEntry{{Name: "m"}}, Held: HealthWaitingForHome})
	e := lastError(t, h.run(h.req("m")))
	if e.Exhausted != nil {
		t.Fatalf("exhausted = %+v, want none: the home can send a token at any moment, so a client must not stop for good", e.Exhausted)
	}
}

func TestOnceGoesOnPastALentAccountWaitingForItsHome(t *testing.T) {
	for _, tc := range []struct {
		name  string
		creds *homeCredentials
		want  []string
	}{
		{"token refused", &homeCredentials{}, []string{"x", "a", "b"}},
		{"lease ran out", &homeCredentials{err: WaitingForHomeError("the lease ran out")}, []string{"x", "b"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "x"}, Account{ID: "a", Managed: true, Lent: true}, Account{ID: "b"})
			h.r.UseCredentials(tc.creds)
			h.on("x", fail(llm.Error{Code: llm.CodeRateLimit, Status: http.StatusTooManyRequests, Retryable: true, Scope: llm.ScopeCredential}))
			h.on("a", keyRefused())
			req := h.req("m")
			req.Once = true
			if last := lastEvent(h.run(req)); last.Type != llm.EventFinish {
				t.Errorf("got %+v, want b's reply", last)
			}
			h.wantAttempts(tc.want...)
		})
	}
}

func waitingFor(accounts ...WaitingAccount) func() []WaitingAccount {
	return func() []WaitingAccount { return accounts }
}

func TestALentAccountWaitingForItsProviderIsNamedWhenNothingServesTheModel(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "b", QuotaOnly: true})
	h.r.UseWaiting(waitingFor(WaitingAccount{ID: "work", Why: "this device does not have the acme/x extension yet", Fix: "pluxy ext install acme/x"}))
	e := lastError(t, h.run(h.req("m")))
	if e.Code != llm.CodeNotFound || e.ProviderCode != "model_not_found" {
		t.Fatalf("error %+v, want not_found with model_not_found", e)
	}
	want := `no account serves model "m" (account work waits for its provider: this device does not have the acme/x extension yet; pluxy ext install acme/x).`
	if e.Message != want {
		t.Fatalf("message %q, want %q", e.Message, want)
	}
}

func TestAPinnedLentAccountWaitingForItsProviderSaysSo(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "b"})
	h.r.UseWaiting(waitingFor(WaitingAccount{ID: "work", Why: "it is turned off on this device", Fix: "pluxy ext enable acme/x"}))
	req := h.req("m")
	req.Pin = "work"
	e := lastError(t, h.run(req))
	if e.PinnedAccount != h.public("work") {
		t.Errorf("missing pin in history: %q", e.PinnedAccount)
	}
	want := `account "` + h.public("work") + `" cannot serve model "m": it waits for its provider: it is turned off on this device; pluxy ext enable acme/x`
	if e.Code != llm.CodeNotFound || e.ProviderCode != "model_not_found" || e.Message != want {
		t.Fatalf("error %+v, want not_found with %q", e, want)
	}
}

func TestWaitingLentAccountsAreNamedUpToACap(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "b", QuotaOnly: true})
	var waiting []WaitingAccount
	for i := range maxLeftOutNamed + 2 {
		waiting = append(waiting, WaitingAccount{ID: fmt.Sprintf("w%d", i), Why: "why", Fix: "fix"})
	}
	h.r.UseWaiting(waitingFor(waiting...))
	e := lastError(t, h.run(h.req("m")))
	if n := strings.Count(e.Message, "waits for its provider"); n != maxLeftOutNamed {
		t.Fatalf("message names %d waiting accounts, want %d: %q", n, maxLeftOutNamed, e.Message)
	}
	if !strings.Contains(e.Message, "2 more accounts wait for their providers") {
		t.Fatalf("message %q does not count the accounts it leaves out", e.Message)
	}
}

func TestARequestThatMeetsAnAccountWaitingForItsHomeAsksForItsLease(t *testing.T) {
	serves := func(id, held string) Account {
		return Account{ID: id, Models: []ModelEntry{{Name: "m"}}, Held: held}
	}
	for _, tc := range []struct {
		name     string
		accounts []Account
		want     []string
	}{
		{"alone", []Account{serves("a", HealthWaitingForHome)}, []string{"a"}},
		{"beside one that serves", []Account{serves("a", HealthWaitingForHome), serves("b", "")}, []string{"a"}},
		{"for another model", []Account{{ID: "a", Models: []ModelEntry{{Name: "other"}}, Held: HealthWaitingForHome}, serves("b", "")}, nil},
		{"turned off", []Account{serves("a", HealthDisabled)}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{}, tc.accounts...)
			creds := &homeCredentials{}
			h.r.UseCredentials(creds)
			h.run(h.req("m"))
			if !slices.Equal(creds.wanted, tc.want) {
				t.Fatalf("leases asked for: %q, want %q", creds.wanted, tc.want)
			}
		})
	}
}

type awaitedCredentials struct {
	homeCredentials
	arrives func() bool
	awaited [][]string
}

func (c *awaitedCredentials) AwaitLease(_ context.Context, ids []string) bool {
	c.awaited = append(c.awaited, ids)
	return c.arrives()
}

func TestARequestThatWaitedForItsHomeRunsOnTheNewLease(t *testing.T) {
	held := Account{ID: "a", Managed: true, Lent: true, Held: HealthWaitingForHome}
	free := held
	free.Held = ""
	for _, tc := range []struct {
		name    string
		before  Account
		err     *llm.Error
		arrives bool
		want    []string
	}{
		{"held before the request", held, nil, true, []string{"a"}},
		{"found out by the request", free, WaitingForHomeError("ran out"), true, []string{"a"}},
		{"no lease comes", held, nil, false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{Strategy: StrategyFillFirst}, tc.before)
			creds := &awaitedCredentials{homeCredentials: homeCredentials{err: tc.err}}
			creds.arrives = func() bool {
				if tc.arrives {
					creds.err = nil
					h.setAccounts(free)
				}
				return tc.arrives
			}
			h.r.UseCredentials(creds)
			evs := h.run(h.req("m"))
			if len(creds.awaited) != 1 || !slices.Equal(creds.awaited[0], []string{"a"}) {
				t.Fatalf("waited for %v, want once for [a]", creds.awaited)
			}
			if e := evs[len(evs)-1].Error; (e == nil) != tc.arrives || e != nil && e.ProviderCode != providerWaitingForHome {
				t.Fatalf("the request ended with %+v, want an answer: %v", e, tc.arrives)
			}
			h.wantAttempts(tc.want...)
		})
	}
}

func TestARequestDoesNotWaitForItsHomeWhileAnotherAccountCanTakeIt(t *testing.T) {
	h := newHarness(t, Config{Strategy: StrategyFillFirst}, Account{ID: "a", Managed: true, Lent: true, Held: HealthWaitingForHome}, Account{ID: "b"})
	creds := &awaitedCredentials{arrives: func() bool { return false }}
	h.r.UseCredentials(creds)
	h.runOK("m")
	h.wantAttempts("b")
	if len(creds.awaited) != 0 {
		t.Fatalf("waited for %v with another account free", creds.awaited)
	}
}

func TestWaitingForHomeKeepsTheRequestAttemptLimit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		limit  int
		before *llm.Error
		want   []string
	}{
		{"last try refused", 1, nil, []string{"a"}},
		{"one more try", 2, nil, []string{"a", "a"}},
		{"no send before the lease", 1, WaitingForHomeError("expired"), []string{"a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, Config{MaxAttempts: tc.limit}, Account{ID: "a", Managed: true, Lent: true})
			creds := &awaitedCredentials{homeCredentials: homeCredentials{err: tc.before}}
			creds.arrives = func() bool { creds.err = nil; return true }
			h.r.UseCredentials(creds)
			if tc.before == nil {
				h.on("a", keyRefused(), ok())
			}
			ev := h.ask("m")
			h.wantAttempts(tc.want...)
			if tc.limit == 1 && tc.before == nil {
				if ev.Error == nil || ev.Error.ProviderCode != providerWaitingForHome || len(creds.awaited) != 0 {
					t.Fatalf("spent request waited for home: %+v, %v", ev.Error, creds.awaited)
				}
			} else if ev.Error != nil {
				t.Fatal(ev.Error)
			}
		})
	}
}

func TestNewLeaseDoesNotReplayAnEarlierFallbackStep(t *testing.T) {
	cfg := Config{DisableCooling: true, MaxAttempts: 3, Chains: map[string][]Step{"m": {{Model: "first"}, {Model: "second"}}}}
	h := newHarness(t, cfg,
		Account{ID: "a", Models: []ModelEntry{{Name: "first"}}},
		Account{ID: "b", Managed: true, Lent: true, Models: []ModelEntry{{Name: "second"}}})
	h.r.UseCredentials(&awaitedCredentials{arrives: func() bool { return true }})
	h.on("a", rateLimited(time.Minute), ok())
	h.on("b", keyRefused(), ok())
	h.runOK("m")
	h.wantAttempts("a", "b", "b")
}

type immediateLease struct{ awaitedCredentials }

func (*immediateLease) Rejected(context.Context, string, uint64) bool { return true }

func TestARefusedReplacementLeaseDoesNotSendTheRequestAgain(t *testing.T) {
	h := newHarness(t, Config{RequestRetry: rounds(3)}, Account{ID: "a", Managed: true, Lent: true})
	creds := &immediateLease{}
	creds.arrives = func() bool { return true }
	h.r.UseCredentials(creds)
	h.on("a", keyRefused(), keyRefused(), ok())
	ev := h.ask("m")
	h.wantAttempts("a", "a")
	if ev.Error == nil || ev.Error.ProviderCode != providerWaitingForHome {
		t.Fatalf("after the replacement was refused: %+v", ev)
	}
}
