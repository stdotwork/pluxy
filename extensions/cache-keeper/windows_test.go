package main

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/cache-keeper/windowstart"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type fakeCore struct {
	mu        sync.Mutex
	accounts  []protocol.HostAccount
	quota     map[string]*protocol.Quota
	quotaErr  map[string]error
	models    []protocol.AccountModel
	genErr    error
	listed    int
	refreshed []string
	calls     []protocol.GenerateCall
}

func (f *fakeCore) Accounts(context.Context, string) ([]protocol.HostAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.listed++
	return f.accounts, nil
}

func (f *fakeCore) RefreshQuota(_ context.Context, account string) (protocol.QuotaReading, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.refreshed = append(f.refreshed, account)
	if err := f.quotaErr[account]; err != nil {
		return protocol.QuotaReading{}, err
	}
	return protocol.QuotaReading{Account: account, Quota: f.quota[account]}, nil
}

func (f *fakeCore) AccountModels(context.Context, string) ([]protocol.AccountModel, error) {
	return f.models, nil
}

func (f *fakeCore) Generate(_ context.Context, c protocol.GenerateCall) (protocol.Generated, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, c)
	if f.genErr != nil {
		return protocol.Generated{}, f.genErr
	}
	return protocol.Generated{Account: c.Account, Model: c.Request.Model, Text: "Hello"}, nil
}

func fiveHourQuota(resetsAt int64, used float64) *protocol.Quota {
	return &protocol.Quota{Limits: []protocol.QuotaLimit{{ID: "five_hour", Label: "5-hour limit", UsedPercent: &used, ResetsAt: resetsAt, WindowSeconds: windowstart.FiveHours}}}
}

func noonStarter(t *testing.T, settings string) (*starter, *time.Time) {
	t.Helper()
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.Local)
	s := newStarter(func() time.Time { return now })
	set, err := parseSettings([]byte(settings))
	if err != nil {
		t.Fatal(err)
	}
	s.configure(set.windows)
	return s, &now
}

func TestAWindowThatResetIsStartedWithAOneWordRequestPinnedToTheAccount(t *testing.T) {
	s, now := noonStarter(t, `{"start_windows":true}`)
	core := &fakeCore{
		accounts: []protocol.HostAccount{{ID: "c1", Provider: "pluxy/claude", State: "ok"}, {ID: "off", Provider: "pluxy/claude", State: "disabled", Disabled: true}},
		quota:    map[string]*protocol.Quota{"c1": fiveHourQuota(0, 0), "off": fiveHourQuota(0, 0)},
		models: []protocol.AccountModel{
			{Model: protocol.Model{ID: "claude-sonnet-5"}, Names: []string{"claude-sonnet-5"}},
			{Model: protocol.Model{ID: "claude-haiku-5-5"}, Names: []string{"cc/claude-haiku-5-5"}},
			{Model: protocol.Model{ID: "claude-haiku-6"}, Names: []string{"claude-haiku-6"}, Excluded: true},
		},
	}
	s.round(context.Background(), core)
	if len(core.calls) != 1 {
		t.Fatalf("generate calls %+v, want one", core.calls)
	}
	c := core.calls[0]
	if c.Account != "c1" || c.Request.Model != "cc/claude-haiku-5-5" || c.Request.Options.MaxOutputTokens == nil || *c.Request.Options.MaxOutputTokens != 16 ||
		len(c.Request.Items) != 1 || c.Request.Items[0].Role != llm.RoleUser || c.Request.Items[0].Content[0].Text != "Hi" {
		t.Fatalf("the request is %+v", c)
	}
	if strings.Join(core.refreshed, ",") != "c1" {
		t.Fatalf("quota read for %v, want only the account that is turned on", core.refreshed)
	}
	items := s.piece("c1").Items
	if len(items) != 1 || items[0].Title != "5-hour limit" || items[0].Badge != "Starting" {
		t.Fatalf("the piece shows %+v", items)
	}
	if items := s.piece("off").Items; len(items) != 1 || items[0].Title != "The account is turned off" {
		t.Fatalf("the piece for a turned-off account shows %+v", items)
	}

	*now = now.Add(time.Minute)
	core.quota["c1"] = fiveHourQuota(now.Add(5*time.Hour-time.Minute).Unix(), 1)
	s.round(context.Background(), core)
	items = s.piece("c1").Items
	if len(core.calls) != 1 || len(items) != 1 || items[0].Badge != "Running" || items[0].Tone != protocol.ToneGood ||
		!strings.Contains(items[0].Detail, "Next start ") || !strings.Contains(items[0].Detail, "last start ") || !strings.Contains(items[0].Detail, "with cc/claude-haiku-5-5") {
		t.Fatalf("once started: calls %d, piece %+v", len(core.calls), items)
	}
}

func TestStartFailuresMapToThePlannersFailures(t *testing.T) {
	for _, tc := range []struct {
		err   error
		badge string
	}{
		{&llm.Error{Code: llm.CodeNotFound, Message: `account "c1" does not exist or does not serve model "m"`}, "Paused"},
		{&llm.Error{Code: llm.CodeAuth, Message: "the key was refused"}, "Paused"},
		{&llm.Error{Code: protocol.CodePermissionDenied, Message: "no generate permission"}, "Paused"},
		{&llm.Error{Code: llm.CodeUpstream, Message: "overloaded"}, "Waiting"},
		{&llm.Error{Code: llm.CodeRateLimit, Message: "slow down"}, "Waiting"},
	} {
		s, _ := noonStarter(t, `{"start_windows":true,"window_choices":"{\"extensions\":{\"pluxy/claude\":{\"model\":\"m\"}}}"}`)
		core := &fakeCore{accounts: []protocol.HostAccount{{ID: "c1", Provider: "pluxy/claude", State: "ok"}},
			quota: map[string]*protocol.Quota{"c1": fiveHourQuota(0, 0)}, genErr: tc.err}
		s.round(context.Background(), core)
		items := s.piece("c1").Items
		if len(core.calls) != 1 || core.calls[0].Request.Model != "m" || len(items) != 1 || items[0].Badge != tc.badge || !strings.Contains(items[0].Detail, tc.err.(*llm.Error).Message) {
			t.Errorf("%v: calls %+v, piece %+v; want badge %s", tc.err, core.calls, items, tc.badge)
		}
	}
}

func TestReadingsThatCannotBeTaken(t *testing.T) {
	s, now := noonStarter(t, `{"start_windows":true}`)
	core := &fakeCore{
		accounts: []protocol.HostAccount{{ID: "key", Provider: "pluxy/openai-compatible", State: "ok"}, {ID: "down", Provider: "pluxy/claude", State: "ok"}, {ID: "busy", Provider: "pluxy/claude", State: "ok"}},
		quota:    map[string]*protocol.Quota{"busy": fiveHourQuota(0, 0)},
		quotaErr: map[string]error{
			"key":  &llm.Error{Code: llm.CodeUnsupported, Message: "extension pluxy/openai-compatible has no usage reading"},
			"down": &llm.Error{Code: llm.CodeUpstream, Message: "the usage endpoint answered 502"},
		},
		models: []protocol.AccountModel{{Model: protocol.Model{ID: "claude-haiku-5-5"}}},
	}
	s.round(context.Background(), core)
	if items := s.piece("key").Items; len(items) != 1 || items[0].Title != "No usage reading" || !strings.Contains(items[0].Detail, "has no usage reading") {
		t.Fatalf("an account with no reading: %+v", items)
	}
	*now = now.Add(4 * time.Minute)
	core.refreshed = nil
	core.quota["busy"] = fiveHourQuota(now.Add(4*time.Hour).Unix(), 1)
	s.round(context.Background(), core)
	if slices.Contains(core.refreshed, "down") || slices.Contains(core.refreshed, "key") {
		t.Fatalf("read again before the retry: %v", core.refreshed)
	}
	core.refreshed = nil
	*now = now.Add(time.Minute)
	s.round(context.Background(), core)
	if strings.Join(core.refreshed, ",") != "down" {
		t.Fatalf("after the retry wait, read %v; want only the account whose reading failed", core.refreshed)
	}

}

func TestThePieceSaysWhyAnAccountHasNoWindows(t *testing.T) {
	s, _ := noonStarter(t, `{"start_windows":false}`)
	if items := s.piece("c1").Items; len(items) != 1 || items[0].Title != "Starting usage windows is off" {
		t.Fatalf("off: %+v", items)
	}
	s, _ = noonStarter(t, `{"start_windows":true,"window_choices":"{\"extensions\":{\"pluxy/codex\":{}}}"}`)
	core := &fakeCore{accounts: []protocol.HostAccount{{ID: "c1", Provider: "pluxy/claude", State: "ok"}}}
	s.round(context.Background(), core)
	if items := s.piece("c1").Items; len(items) != 1 || items[0].Title != "Not in scope" || len(core.refreshed) != 0 {
		t.Fatalf("out of scope: %+v, read %v", items, core.refreshed)
	}
	s, _ = noonStarter(t, `{"start_windows":true,"window_choices":"{\"extensions\":{\"pluxy/claude\":{},\"pluxy/codex\":{\"enabled\":false}},\"accounts\":{\"c1\":{\"enabled\":false}}}"}`)
	core.accounts = append(core.accounts, protocol.HostAccount{ID: "c2", Provider: "pluxy/codex", State: "ok"})
	s.round(t.Context(), core)
	for id, scope := range map[string]string{"c1": "account", "c2": "provider"} {
		if items := s.piece(id).Items; len(items) != 1 || items[0].Title != "Not in scope" || !strings.Contains(items[0].Detail, "turns off early starts for this "+scope) || len(core.refreshed) != 0 {
			t.Errorf("%s opted out: %+v, read %v", scope, items, core.refreshed)
		}
	}
	s, _ = noonStarter(t, `{"start_windows":true}`)
	core = &fakeCore{accounts: []protocol.HostAccount{{ID: "k1", PublicID: "acc_k1", Provider: "pluxy/kimi", State: "ok"}},
		quota: map[string]*protocol.Quota{"k1": {Limits: []protocol.QuotaLimit{{ID: "weekly", WindowSeconds: 7 * 86400}}}}}
	if items := s.piece("k1").Items; len(items) != 1 || items[0].Title != "Waiting for the account list" {
		t.Fatalf("before the first round: %+v", items)
	}
	s.round(context.Background(), core)
	if items := s.piece("acc_k1").Items; len(items) != 1 || items[0].Title != "No 5-hour usage window" || len(core.calls) != 0 {
		t.Fatalf("no 5-hour window: %+v, calls %d", items, len(core.calls))
	}
}

func TestWindowsAreNotStartedUnlessTurnedOn(t *testing.T) {
	s, _ := noonStarter(t, `{}`)
	core := &fakeCore{accounts: []protocol.HostAccount{{ID: "c1", Provider: "pluxy/claude", State: "ok"}},
		quota: map[string]*protocol.Quota{"c1": fiveHourQuota(0, 0)}, models: []protocol.AccountModel{{Model: protocol.Model{ID: "claude-haiku-5-5"}}}}
	s.round(context.Background(), core)
	if len(core.refreshed) != 0 || len(core.calls) != 0 {
		t.Fatalf("with the default settings, read %v and sent %+v; want nothing", core.refreshed, core.calls)
	}
	if items := s.piece("c1").Items; len(items) != 1 || items[0].Title != "Starting usage windows is off" {
		t.Fatalf("with the default settings, the piece shows %+v", items)
	}
}

func TestAnExplicitModelGivenAsTheUpstreamIDIsSentAsTheNameCoreServes(t *testing.T) {
	for model, want := range map[string]string{"up-a": "pub-a", "pub-a": "pub-a", "up-b": "up-b", "elsewhere": "elsewhere"} {
		s, _ := noonStarter(t, `{"start_windows":true,"window_choices":"{\"extensions\":{\"pluxy/claude\":{\"model\":\"`+model+`\"}}}"}`)
		core := &fakeCore{accounts: []protocol.HostAccount{{ID: "c1", Provider: "pluxy/claude", State: "ok"}},
			quota: map[string]*protocol.Quota{"c1": fiveHourQuota(0, 0)},
			models: []protocol.AccountModel{
				{Model: protocol.Model{ID: "up-a"}, Names: []string{"pub-a"}},
				{Model: protocol.Model{ID: "up-b"}, Names: []string{"up-b", "alias-b"}},
			}}
		s.round(context.Background(), core)
		if len(core.calls) != 1 || core.calls[0].Request.Model != want {
			t.Errorf("model %s: calls %+v; want one with %s", model, core.calls, want)
		}
	}
}

func TestAccountsCoreDoesNotRouteToAreLeftOut(t *testing.T) {
	s, now := noonStarter(t, `{"start_windows":true}`)
	core := &fakeCore{
		accounts: []protocol.HostAccount{{ID: "c1", Provider: "pluxy/claude", State: "ok"},
			{ID: "out", Provider: "pluxy/claude", State: "needs_login", Reason: "the provider refused the sign-in"},
			{ID: "bad", Provider: "pluxy/claude", State: "broken", Reason: "its credential file cannot be read"},
			{ID: "watched", Provider: "pluxy/claude", State: "ok", QuotaOnly: true}},
		quota:  map[string]*protocol.Quota{"c1": fiveHourQuota(0, 0), "out": fiveHourQuota(0, 0), "bad": fiveHourQuota(0, 0), "watched": fiveHourQuota(0, 0)},
		models: []protocol.AccountModel{{Model: protocol.Model{ID: "claude-haiku-5-5"}}},
	}
	for range 3 {
		s.round(context.Background(), core)
		*now = now.Add(10 * time.Minute)
	}
	if slices.Contains(core.refreshed, "out") || slices.Contains(core.refreshed, "bad") || slices.Contains(core.refreshed, "watched") || len(core.calls) == 0 ||
		slices.ContainsFunc(core.calls, func(c protocol.GenerateCall) bool { return c.Account != "c1" }) {
		t.Fatalf("read %v, sent %+v; want only c1", core.refreshed, core.calls)
	}
	if items := s.piece("out").Items; len(items) != 1 || items[0].Title != "Not started: the account needs a new sign-in" || !strings.Contains(items[0].Detail, "the provider refused the sign-in") {
		t.Fatalf("the piece for a signed-out account shows %+v", items)
	}
	if items := s.piece("bad").Items; len(items) != 1 || items[0].Title != "Not started: the account cannot be used" || !strings.Contains(items[0].Detail, "its credential file cannot be read") {
		t.Fatalf("the piece for a broken account shows %+v", items)
	}
	if items := s.piece("watched").Items; len(items) != 1 || items[0].Title != "The account only shows its quota" {
		t.Fatalf("the piece for a quota-only account shows %+v", items)
	}
}

func TestARateLimitedReadingWaitsItsRetryAfterAndTheOtherAccountsGoOn(t *testing.T) {
	s, now := noonStarter(t, `{"start_windows":true}`)
	core := &fakeCore{
		accounts: []protocol.HostAccount{{ID: "a-limited", Provider: "pluxy/claude", State: "ok"}, {ID: "b-free", Provider: "pluxy/claude", State: "ok"}},
		quota:    map[string]*protocol.Quota{"a-limited": fiveHourQuota(0, 0), "b-free": fiveHourQuota(0, 0)},
		quotaErr: map[string]error{"a-limited": &llm.Error{Code: llm.CodeRateLimit, Message: "pluxy/cache-keeper may call quota.refresh 60 times a minute", RetryAfterMS: 30000}},
		models:   []protocol.AccountModel{{Model: protocol.Model{ID: "claude-haiku-5-5"}}},
	}
	s.round(context.Background(), core)
	if strings.Join(core.refreshed, ",") != "a-limited,b-free" || len(core.calls) != 1 || core.calls[0].Account != "b-free" {
		t.Fatalf("read %v, sent %+v; want both read and b-free started", core.refreshed, core.calls)
	}
	for range 29 {
		*now = now.Add(time.Second)
		s.round(context.Background(), core)
	}
	if slices.Contains(core.refreshed[2:], "a-limited") {
		t.Fatalf("read again before its retry_after_ms: %v", core.refreshed)
	}
	*now = now.Add(time.Second)
	core.refreshed = nil
	s.round(context.Background(), core)
	if !slices.Contains(core.refreshed, "a-limited") {
		t.Fatalf("not read again once its retry_after_ms passed: %v", core.refreshed)
	}
}

type delayedStart struct {
	*fakeCore
	started, release chan struct{}
	quotaWait        bool
}

func (h *delayedStart) RefreshQuota(ctx context.Context, account string) (protocol.QuotaReading, error) {
	if h.quotaWait {
		close(h.started)
		<-h.release
	}
	return h.fakeCore.RefreshQuota(ctx, account)
}

func (h *delayedStart) AccountModels(ctx context.Context, account string) ([]protocol.AccountModel, error) {
	if !h.quotaWait {
		close(h.started)
		<-h.release
	}
	return h.fakeCore.AccountModels(ctx, account)
}

func TestWindowStartsRecheckEligibilityAfterSlowLookups(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change windowstart.Config
	}{
		{"disabled", windowstart.Config{}},
		{"disabled during quota", windowstart.Config{}},
		{"enabled again", windowstart.Config{}},
		{"account opted out", windowstart.Config{Enabled: true, Chosen: true, Extensions: map[string]windowstart.Extension{"test/ext": {}}, Accounts: map[string]windowstart.Account{"c1": {Enabled: new(false)}}}},
		{"provider opted out", windowstart.Config{Enabled: true, Chosen: true, Extensions: map[string]windowstart.Extension{"test/ext": {Enabled: new(false)}}}},
		{"window removed", windowstart.Config{Enabled: true, Chosen: true, Extensions: map[string]windowstart.Extension{"test/ext": {Windows: map[string]string{"weekly": ""}}}}},
		{"account changed", windowstart.Config{Enabled: true}},
		{"hours ended", windowstart.Config{Enabled: true}},
		{"unchanged", windowstart.Config{Enabled: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, now := noonStarter(t, `{"start_windows":true}`)
			host := &fakeCore{
				accounts: []protocol.HostAccount{{ID: "c1", Provider: "test/ext", State: "ok"}},
				quota:    map[string]*protocol.Quota{"c1": fiveHourQuota(0, 0)},
				models:   []protocol.AccountModel{{Model: protocol.Model{ID: "starter"}}},
			}
			h := &delayedStart{fakeCore: host, started: make(chan struct{}), release: make(chan struct{}), quotaWait: tc.name == "disabled during quota"}
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.round(t.Context(), h)
			}()
			select {
			case <-h.started:
			case <-done:
				t.Fatal("lookup did not run")
			}
			s.configure(tc.change)
			switch tc.name {
			case "enabled again":
				s.configure(windowstart.Config{Enabled: true})
			case "account changed":
				s.accountsChanged()
			case "hours ended":
				*now = now.Add(11 * time.Hour)
			}
			close(h.release)
			<-done
			if tc.name == "unchanged" {
				if len(host.calls) != 1 {
					t.Fatal("an unchanged window should start")
				}
				return
			}
			if len(host.calls) != 0 {
				t.Fatal("dispatched a stale window start")
			}
			if tc.name == "enabled again" {
				host.models[0].ID = "fresh"
				s.round(t.Context(), host)
				if len(host.refreshed) != 2 || len(host.calls) != 1 || host.calls[0].Request.Model != "fresh" {
					t.Fatal("expected a fresh quota and model check before starting again")
				}
			}
		})
	}
}
