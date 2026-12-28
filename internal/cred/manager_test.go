package cred

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/nostart"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const provID = "test/oauth"

type fakeProvider struct {
	mu      sync.Mutex
	calls   int
	used    map[string]bool
	gate    chan struct{}
	started chan struct{}
	fail    *llm.Error
	ttl     time.Duration
	noKey   bool
	lends   bool
	noStart []bool
	stopped bool
	refused int
	reasons []string
}

func (p *fakeProvider) Info() protocol.Info {
	info := protocol.Info{ID: provID, Operations: []string{protocol.OpGenerate, protocol.OpLogin, protocol.OpRefresh},
		LoginMethods: []protocol.LoginMethod{{Method: "device", Kind: protocol.LoginDevice}}}
	if p.lends {
		info.ProtocolMinor, info.Operations = protocol.LeaseMinor, append(info.Operations, protocol.OpLease)
	}
	return info
}

func (p *fakeProvider) Login(context.Context, protocol.Account, protocol.Login) LoginCall {
	panic("not used")
}

func (p *fakeProvider) Refresh(ctx context.Context, a protocol.Account, reason string) (*protocol.Credential, *llm.Error) {
	if p.started != nil {
		p.started <- struct{}{}
	}
	if p.gate != nil {
		select {
		case <-p.gate:
		case <-ctx.Done():
			return nil, &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped && nostart.In(ctx) {
		p.refused++
		return nil, nostart.Refusal("extension test/oauth is not running, and background work does not start it")
	}
	p.calls++
	p.noStart = append(p.noStart, nostart.In(ctx))
	p.reasons = append(p.reasons, reason)
	if p.fail != nil {
		return nil, p.fail
	}
	if p.noKey {
		return &protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "refresh-nokey"}, nil
	}
	if p.used == nil {
		p.used = map[string]bool{}
	}
	old := a.Credential.RefreshToken
	if p.used[old] {
		return nil, &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "refresh token reused"}
	}
	p.used[old] = true
	ttl := p.ttl
	if ttl == 0 {
		ttl = time.Hour
	}
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: fmt.Sprintf("access-%d", p.calls),
		RefreshToken: fmt.Sprintf("refresh-%d", p.calls), ExpiresAt: time.Now().Add(ttl).Unix()}, nil
}

type single struct{ p Provider }

func (s single) Provider(id string) Provider {
	if id == provID {
		return s.p
	}
	return nil
}

func (s single) Running() []string { return []string{provID} }

func (p *fakeProvider) refreshCalls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls
}

func newManager(t *testing.T, p *fakeProvider, expiresIn time.Duration) (*Manager, *Store) {
	t.Helper()
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "access-0", RefreshToken: "refresh-0", ExpiresAt: time.Now().Add(expiresIn).Unix()}})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	return m, store
}

func openStore(t *testing.T, b Backend) (*Store, error) {
	t.Helper()
	s, err := Open(b)
	if err == nil {
		t.Cleanup(func() { s.Close() })
	}
	return s, err
}

func settled(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		n := len(m.flights)
		m.mu.Unlock()
		if n == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("a renewal did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func wait(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
	}
}

func TestConcurrentRequestsShareOneRenewal(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 100)}
	m, _ := newManager(t, p, -time.Minute)
	const n = 20
	var wg sync.WaitGroup
	got := make([]string, n)
	errs := make([]*llm.Error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c, _, e := m.Credential(context.Background(), provID, "acct")
			errs[i] = e
			if c != nil {
				got[i] = c.AccessToken
			}
		}()
	}
	wait(t, p.started)
	time.Sleep(100 * time.Millisecond)
	close(p.gate)
	wg.Wait()
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
	for i := range n {
		if errs[i] != nil || got[i] != "access-1" {
			t.Errorf("caller %d got %q, %v; want access-1", i, got[i], errs[i])
		}
	}
	if c, v, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-1" || v != 2 {
		t.Errorf("after the renewal: %v version %d %v, want access-1 at version 2", c, v, e)
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d after the renewal, want 1", c)
	}
}

func TestRenewalOfReplacedCredentialIsRefused(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, store := newManager(t, p, -time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c == nil || c.AccessToken != "access-login" {
			t.Errorf("Credential after the change = %+v, %+v", c, e)
		}
	}()
	wait(t, p.started)
	cur, _ := store.Get("acct")
	if _, err := store.Update("acct", cur.Registration, cur.Version, func(r *Record) {
		r.Credential = protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-login", RefreshToken: "refresh-login", ExpiresAt: time.Now().Add(time.Hour).Unix()}
	}); err != nil {
		t.Fatal(err)
	}
	close(p.gate)
	wait(t, done)
	rec, _ := store.Get("acct")
	if rec.Credential.AccessToken != "access-login" || rec.Version != 2 {
		t.Errorf("record holds %q at version %d; want the login's access-login at version 2", rec.Credential.AccessToken, rec.Version)
	}
	store.Close()
	reloaded, err := openStore(t, store.b)
	if err != nil {
		t.Fatal(err)
	}
	if r, _ := reloaded.Get("acct"); r.Credential.AccessToken != "access-login" {
		t.Errorf("stored file holds %q, want access-login", r.Credential.AccessToken)
	}
}

func TestRenewalOfRemovedAccountIsRefused(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, store := newManager(t, p, -time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if c, _, e := m.Credential(context.Background(), provID, "acct"); c != nil || e == nil {
			t.Errorf("Credential after the change = %+v, %+v", c, e)
		}
	}()
	wait(t, p.started)
	if err := m.Remove("acct"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "access-new", RefreshToken: "refresh-new", ExpiresAt: time.Now().Add(time.Hour).Unix()}}); err != nil {
		t.Fatal(err)
	}
	close(p.gate)
	wait(t, done)
	rec, _ := store.Get("acct")
	if rec.Credential.AccessToken != "access-new" || rec.Version != 1 {
		t.Errorf("record holds %q at version %d; want the new account's access-new at version 1", rec.Credential.AccessToken, rec.Version)
	}
}

func TestCallerWithOldVersionDoesNotRenewAgain(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, time.Minute)
	before, _ := store.Get("acct")
	if _, err := m.Refresh(context.Background(), "acct"); err != nil {
		t.Fatal(err)
	}
	if !m.Rejected(context.Background(), "acct", before.Version) {
		t.Error("Rejected with the old version reported no newer credential")
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
}

func TestConcurrentRejectionsShareOneRenewal(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 100)}
	m, store := newManager(t, p, time.Hour)
	rec, _ := store.Get("acct")
	var wg sync.WaitGroup
	var fresh atomic.Int32
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if m.Rejected(context.Background(), "acct", rec.Version) {
				fresh.Add(1)
			}
		}()
	}
	wait(t, p.started)
	time.Sleep(100 * time.Millisecond)
	close(p.gate)
	wg.Wait()
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
	if fresh.Load() != 10 {
		t.Errorf("%d of 10 callers got a renewed credential", fresh.Load())
	}
}

func TestRejectedGrantNeedsLogin(t *testing.T) {
	p := &fakeProvider{fail: &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "invalid_grant"}}
	m, store := newManager(t, p, -time.Minute)
	changed := 0
	m.OnChange(func() { changed++ })
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil || e.Code != llm.CodeAuth {
		t.Fatalf("Credential = %v, want code auth", e)
	}
	rec, _ := store.Get("acct")
	if rec.State != StateReauth || rec.Disabled || rec.Reason != "invalid_grant" {
		t.Errorf("state %q disabled %v reason %q, want %q, not disabled, reason invalid_grant", rec.State, rec.Disabled, rec.Reason, StateReauth)
	}
	if len(m.Accounts()) != 0 || changed != 1 {
		t.Errorf("routable accounts %v, change notices %d; want none and 1", m.Accounts(), changed)
	}
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil || e.Code != llm.CodeAuth {
		t.Errorf("Credential after the refusal = %v, want code auth", e)
	}
	if rec, _ := m.SetDisabled("acct", false); rec.State != StateReauth {
		t.Errorf("enabling cleared the refusal: state %q", rec.State)
	}
}

func TestFailedRenewalBacksOff(t *testing.T) {
	p := &fakeProvider{fail: &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "token endpoint down"}}
	m, store := newManager(t, p, -time.Minute)
	start := time.Now()
	m.now = func() time.Time { return start }
	for range 3 {
		_, _, e := m.Credential(context.Background(), provID, "acct")
		if e == nil || e.Code != llm.CodeUnavailable || !e.Retryable || e.Scope != llm.ScopeCredential || e.RetryAfterMS <= 0 {
			t.Errorf("Credential = %+v, want a retryable credential-scoped unavailable with retry_after_ms", e)
		}
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
	if rec, _ := store.Get("acct"); rec.State != StateActive || rec.Version != 1 {
		t.Errorf("a passing failure changed the record: state %q version %d", rec.State, rec.Version)
	}
	p.mu.Lock()
	p.fail = nil
	p.mu.Unlock()
	if rec, err := m.Refresh(context.Background(), "acct"); err != nil || rec.Credential.AccessToken != "access-2" {
		t.Errorf("Refresh = %q, %v; want access-2", rec.Credential.AccessToken, err)
	}
}

func TestKeylessCredentialIsNeverHandedOut(t *testing.T) {
	for _, tc := range []struct {
		name      string
		refreshAt int64
		expiresIn int64
	}{
		{"refresh due", -1, 0},
		{"no refresh time", 0, 0},
		{"future expiry", 0, 3600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{fail: &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "mint failed"}}
			m, store := newManager(t, p, time.Hour)
			makeKeyless(t, store, func(c *protocol.Credential) {
				c.AccessToken, c.ExpiresAt = "", 0
				if tc.refreshAt != 0 {
					c.RefreshAt = time.Now().Add(time.Duration(tc.refreshAt) * time.Second).Unix()
				}
				if tc.expiresIn != 0 {
					c.ExpiresAt = time.Now().Add(time.Duration(tc.expiresIn) * time.Second).Unix()
				}
			})
			for i := range 3 {
				c, _, e := m.Credential(context.Background(), provID, "acct")
				if c != nil || e == nil || e.Code != llm.CodeUnavailable || !e.Retryable || e.Scope != llm.ScopeCredential || e.RetryAfterMS <= 0 {
					t.Errorf("request %d: Credential = %+v, %+v; want no credential and a retryable credential-scoped unavailable with retry_after_ms", i+1, c, e)
				}
				if e != nil && !strings.Contains(e.Message, "mint failed") {
					t.Errorf("request %d: error %q does not carry the renewal failure", i+1, e.Message)
				}
			}
			if c := p.refreshCalls(); c != 1 {
				t.Errorf("refresh calls = %d, want 1 (the later requests wait out the backoff)", c)
			}
			p.mu.Lock()
			p.fail = nil
			p.mu.Unlock()
			if _, err := m.Refresh(context.Background(), "acct"); err != nil {
				t.Fatal(err)
			}
			if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken == "" {
				t.Errorf("Credential after a renewal = %+v, %v; want the minted key", c, e)
			}
		})
	}
}

func makeKeyless(t *testing.T, store *Store, change func(*protocol.Credential)) {
	t.Helper()
	rec, _ := store.Get("acct")
	if _, err := store.Update("acct", rec.Registration, rec.Version, func(r *Record) { change(&r.Credential) }); err != nil {
		t.Fatal(err)
	}
}

func TestRenewalWithoutKeyIsIneffective(t *testing.T) {
	p := &fakeProvider{noKey: true}
	m, _ := newManager(t, p, -time.Minute)
	var offset atomic.Int64
	start := time.Now()
	m.now = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	for i := range 20 {
		c, _, e := m.Credential(context.Background(), provID, "acct")
		if c != nil || e == nil || e.Code != llm.CodeUnavailable || !e.Retryable || e.Scope != llm.ScopeCredential || e.RetryAfterMS <= 0 {
			t.Fatalf("request %d: Credential = %+v, %+v; want no credential and a retryable credential-scoped unavailable with retry_after_ms", i+1, c, e)
		}
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls after 20 requests = %d, want 1", c)
	}
	offset.Store(int64(ineffectiveBackoff + time.Second))
	for range 20 {
		if c, _, _ := m.Credential(context.Background(), provID, "acct"); c != nil {
			t.Fatalf("Credential = %+v after the backoff, want none", c)
		}
	}
	if c := p.refreshCalls(); c != 2 {
		t.Errorf("refresh calls after the backoff = %d, want 2 (one more)", c)
	}
}

func TestOwnKindCredentialIsNotKeyless(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, time.Hour)
	makeKeyless(t, store, func(c *protocol.Credential) {
		*c = protocol.Credential{Kind: "session", Data: json.RawMessage(`{"cookie":"c"}`)}
	})
	for i := range 3 {
		c, _, e := m.Credential(context.Background(), provID, "acct")
		if e != nil || c == nil || c.Kind != "session" || string(c.Data) != `{"cookie":"c"}` {
			t.Fatalf("request %d: Credential = %+v, %+v; want the stored credential", i+1, c, e)
		}
	}
	if c := p.refreshCalls(); c != 0 {
		t.Errorf("refresh calls = %d, want 0", c)
	}
}

type noRefresh struct{ *fakeProvider }

func (noRefresh) Info() protocol.Info {
	return protocol.Info{ID: provID, Operations: []string{protocol.OpGenerate}}
}

func TestKeylessCredentialWithoutRefreshIsHandedOut(t *testing.T) {
	p := &fakeProvider{}
	store, err := openStore(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, RefreshToken: "r"}}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{noRefresh{p}}, Options{})
	t.Cleanup(m.Close)
	c, _, e := m.Credential(context.Background(), provID, "acct")
	if e != nil || c == nil || c.RefreshToken != "r" {
		t.Fatalf("Credential = %+v, %+v; want the stored credential", c, e)
	}
	if n := p.refreshCalls(); n != 0 {
		t.Errorf("refresh calls = %d, want 0", n)
	}
}

func TestCredentialWaitsWhenAnotherRenewalFailsMeanwhile(t *testing.T) {
	for _, kind := range []string{"keyless", "expired"} {
		for _, landsAt := range []int{2, 3} {
			t.Run(fmt.Sprintf("%s at clock read %d", kind, landsAt), func(t *testing.T) {
				p := &fakeProvider{fail: &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "mint failed"}}
				m, store := newManager(t, p, -time.Minute)
				now := time.Now()
				if kind == "keyless" {
					makeKeyless(t, store, func(c *protocol.Credential) {
						c.AccessToken, c.ExpiresAt = "", now.Add(time.Hour).Unix()
					})
				}
				reads := 0
				m.now = func() time.Time {
					reads++
					if reads == landsAt {
						if _, err := m.Refresh(context.Background(), "acct"); err == nil {
							t.Error("the other request's renewal worked, want it to fail")
						}
					}
					return now
				}
				c, _, e := m.Credential(context.Background(), provID, "acct")
				if reads < landsAt {
					t.Fatal("the other renewal never landed")
				}
				if c != nil || e == nil || e.Code != llm.CodeUnavailable || !e.Retryable || e.Scope != llm.ScopeCredential || e.RetryAfterMS <= 0 {
					t.Errorf("Credential = %+v, %+v; want no credential and a retryable credential-scoped wait", c, e)
				}
				if n := p.refreshCalls(); n != 1 {
					t.Errorf("refresh calls = %d, want 1", n)
				}
			})
		}
	}
}

type editBeforeRenewal func()

func (edit editBeforeRenewal) BeginRenewal(string) (func(), string) {
	edit()
	return func() {}, ""
}

func (editBeforeRenewal) RenewalPause(string) string { return "" }

func TestAnAccountEditDoesNotCountAsARenewal(t *testing.T) {
	for _, edits := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d edits", edits), func(t *testing.T) {
			p := &fakeProvider{}
			m, _ := newManager(t, p, -time.Minute)
			attempts := 0
			m.guard = editBeforeRenewal(func() {
				attempts++
				if attempts <= edits {
					label := fmt.Sprintf("Work %d", attempts)
					if _, err := m.SetAccount("acct", nil, nil, &label); err != nil {
						t.Error(err)
					}
				}
			})
			c, v, e := m.Credential(t.Context(), provID, "acct")
			r, _ := m.Record("acct")
			if attempts != 2 || r.Label != fmt.Sprintf("Work %d", edits) {
				t.Fatalf("renewal attempts = %d, label %q; want two attempts and the latest edit", attempts, r.Label)
			}
			if edits == 2 {
				if c != nil || e == nil || !e.Retryable || p.refreshCalls() != 0 {
					t.Errorf("Credential = %+v, %+v, %d refreshes; want a retryable error without refreshing", c, e, p.refreshCalls())
				}
			} else if e != nil || c == nil || c.AccessToken != "access-1" || v != r.Version || p.refreshCalls() != 1 {
				t.Errorf("Credential = %+v, version %d, %v, %d refreshes; want access-1 at version %d after one renewal", c, v, e, p.refreshCalls(), r.Version)
			}
		})
	}
}

func TestRenewalReturningAnExpiredTokenBacksOff(t *testing.T) {
	p := &fakeProvider{ttl: -time.Minute}
	m, _ := newManager(t, p, -time.Minute)
	for range 2 {
		c, _, e := m.Credential(t.Context(), provID, "acct")
		if c != nil || e == nil || e.Code != llm.CodeUnavailable || !e.Retryable || e.RetryAfterMS <= 0 {
			t.Errorf("Credential = %+v, %+v; want no credential and a retry delay", c, e)
		}
	}
	if n := p.refreshCalls(); n != 1 {
		t.Errorf("refresh calls = %d, want 1", n)
	}
}

func TestIneffectiveRenewalBacksOff(t *testing.T) {
	p := &fakeProvider{ttl: time.Minute}
	m, _ := newManager(t, p, -time.Minute)
	for range 3 {
		if _, _, e := m.Credential(context.Background(), provID, "acct"); e != nil {
			t.Fatal(e)
		}
	}
	if c := p.refreshCalls(); c != 1 {
		t.Errorf("refresh calls = %d, want 1", c)
	}
}

func TestRenewalOutlivesItsCaller(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, store := newManager(t, p, -time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *llm.Error, 1)
	go func() {
		_, _, e := m.Credential(ctx, provID, "acct")
		done <- e
	}()
	wait(t, p.started)
	cancel()
	if e := <-done; e == nil || e.Code != llm.CodeCancelled {
		t.Errorf("cancelled caller got %v, want cancelled", e)
	}
	close(p.gate)
	deadline := time.Now().Add(10 * time.Second)
	for {
		if rec, _ := store.Get("acct"); rec.Credential.RefreshToken == "refresh-1" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the renewal's rotated refresh token was not stored")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestOnlyOwnCredentials(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, time.Minute)
	if _, err := store.Create(Record{ID: "other", Extension: "someone/else", State: StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "theirs", RefreshToken: "theirs-r", ExpiresAt: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "key", Extension: provID, State: StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k", ExpiresAt: 1}}); err != nil {
		t.Fatal(err)
	}
	if c, _, e := m.Credential(context.Background(), provID, "other"); e == nil || c != nil {
		t.Errorf("another extension's credential was handed out: %v %v", c, e)
	}
	if c, _, e := m.Credential(context.Background(), provID, "key"); e != nil || c.APIKey != "k" {
		t.Errorf("api key: %v %v", c, e)
	}
	if c := p.refreshCalls(); c != 0 {
		t.Errorf("refresh calls = %d, want 0", c)
	}
	var ids []string
	for _, a := range m.Accounts() {
		ids = append(ids, a.ID+"@"+a.Extension)
		if !a.Managed || a.Credential != nil {
			t.Errorf("routable account %+v must be managed and carry no credential", a)
		}
	}
	if fmt.Sprint(ids) != "[acct@test/oauth key@test/oauth other@someone/else]" {
		t.Errorf("routable accounts = %v", ids)
	}
}

func TestFileBackendPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Account: route.Account{Models: []route.ModelEntry{{Name: "m"}}},
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Update("acct", rec.Registration, rec.Version, func(r *Record) { r.Label = "x" }); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
			t.Errorf("folder mode %v, want 0700", st.Mode().Perm())
		}
		st, _ := os.Stat(filepath.Join(dir, "acct.json"))
		if st.Mode().Perm() != 0o600 {
			t.Errorf("file mode %v, want 0600", st.Mode().Perm())
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 || entries[0].Name() != ".lock" || entries[1].Name() != "acct.json" {
		t.Fatalf("folder holds %v, want only .lock and acct.json", entries)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "acct.json"))
	var onDisk Record
	if err := json.Unmarshal(b, &onDisk); err != nil || onDisk.Version != 2 || onDisk.Label != "x" || onDisk.Account.ID != "acct" {
		t.Errorf("file holds %s", b)
	}
	if _, err := store.Create(Record{ID: "../escape", Extension: provID}); err == nil {
		t.Error("an ID that leaves the folder was accepted")
	}
}

func TestRefreshAtSetsRenewalTime(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, 24*time.Hour)
	rec, _ := store.Get("acct")
	if _, err := store.Update("acct", rec.Registration, rec.Version, func(r *Record) {
		r.Credential.RefreshAt = time.Now().Add(-time.Second).Unix()
	}); err != nil {
		t.Fatal(err)
	}
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-0" {
		t.Errorf("Credential = %v, %v; want access-0, still valid while it renews", c, e)
	}
	settled(t, m)
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-1" {
		t.Errorf("Credential = %v, %v; want the renewed access-1", c, e)
	}
}

func TestRenewalSaysWhyItRuns(t *testing.T) {
	cases := []struct {
		name      string
		expiresIn time.Duration
		refreshAt time.Duration
		start     func(m *Manager, version uint64)
		want      string
	}{
		{"refresh_at came", 24 * time.Hour, -time.Second, func(m *Manager, _ uint64) { m.Credential(context.Background(), provID, "acct") }, protocol.RefreshScheduled},
		{"access token about to expire", 2 * time.Minute, 0, func(m *Manager, _ uint64) { m.Credential(context.Background(), provID, "acct") }, protocol.RefreshExpiry},
		{"access token expired", -time.Minute, 0, func(m *Manager, _ uint64) { m.Credential(context.Background(), provID, "acct") }, protocol.RefreshExpiry},
		{"upstream refused it", time.Hour, 0, func(m *Manager, v uint64) { m.Rejected(context.Background(), "acct", v) }, protocol.RefreshRejected},
		{"asked for", time.Hour, 0, func(m *Manager, _ uint64) { _, _ = m.Refresh(context.Background(), "acct") }, protocol.RefreshManual},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{}
			m, store := newManager(t, p, tc.expiresIn)
			rec, _ := store.Get("acct")
			if tc.refreshAt != 0 {
				var err error
				if rec, err = store.Update("acct", rec.Registration, rec.Version, func(r *Record) {
					r.Credential.RefreshAt = time.Now().Add(tc.refreshAt).Unix()
				}); err != nil {
					t.Fatal(err)
				}
			}
			tc.start(m, rec.Version)
			settled(t, m)
			p.mu.Lock()
			defer p.mu.Unlock()
			if len(p.reasons) != 1 || p.reasons[0] != tc.want {
				t.Errorf("refresh reasons %q, want [%s]", p.reasons, tc.want)
			}
		})
	}
}

func TestDisableDuringRenewalKeepsRotatedToken(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 2)}
	m, store := newManager(t, p, -time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if c, _, e := m.Credential(context.Background(), provID, "acct"); c != nil || e == nil || e.Code != llm.CodeAuth {
			t.Errorf("Credential after the change = %+v, %+v", c, e)
		}
	}()
	wait(t, p.started)
	paused, err := m.SetDisabled("acct", true)
	if err != nil {
		t.Fatal(err)
	}
	p.gate <- struct{}{}
	wait(t, done)
	rec, _ := store.Get("acct")
	if rec.PauseVersion != paused.PauseVersion || rec.SignInID() != paused.SignInID() {
		t.Error("renewal invalidated the pause")
	}
	if rec.Credential.RefreshToken != "refresh-1" || !rec.Disabled || rec.State != StateActive {
		t.Fatalf("record: refresh %q disabled %v state %q; want refresh-1, disabled, active", rec.Credential.RefreshToken, rec.Disabled, rec.State)
	}
	if _, err := m.SetDisabled("acct", false); err != nil {
		t.Fatal(err)
	}
	close(p.gate)
	if rec, err := m.Refresh(context.Background(), "acct"); err != nil || rec.Credential.RefreshToken != "refresh-2" {
		t.Errorf("renewing after enabling: %q, %v; want refresh-2", rec.Credential.RefreshToken, err)
	}
}

func TestStaleFailureLeavesNewCredentialAlone(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 2),
		fail: &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Message: "old grant failed"}}
	m, store := newManager(t, p, -time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if c, _, e := m.Credential(context.Background(), provID, "acct"); c != nil || e == nil || !e.Retryable {
			t.Errorf("Credential after the change = %+v, %+v", c, e)
		}
	}()
	wait(t, p.started)
	cur, _ := store.Get("acct")
	if _, err := store.Update("acct", cur.Registration, cur.Version, func(r *Record) {
		r.Credential = protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-login", RefreshToken: "refresh-login", ExpiresAt: time.Now().Add(-time.Minute).Unix()}
	}); err != nil {
		t.Fatal(err)
	}
	p.gate <- struct{}{}
	wait(t, done)
	p.mu.Lock()
	p.fail = nil
	p.mu.Unlock()
	close(p.gate)
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-2" {
		t.Errorf("Credential = %v, %v; want the renewed access-2", c, e)
	}
}

type failingBackend struct {
	Backend
	fail atomic.Bool
}

func (b *failingBackend) Save(r Record) error {
	if b.fail.Load() {
		return fmt.Errorf("disk full")
	}
	return b.Backend.Save(r)
}

func TestRejectedGrantThatCannotBeSavedServesAndIsSavedLater(t *testing.T) {
	t.Parallel()
	b := &failingBackend{Backend: FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}}
	store, err := openStore(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r", ExpiresAt: time.Now().Add(time.Hour).Unix()}}); err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{fail: &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "invalid_grant"},
		gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	refreshed := make(chan error, 1)
	go func() {
		_, err := m.Refresh(context.Background(), "acct")
		refreshed <- err
	}()
	wait(t, p.started)
	b.fail.Store(true)
	close(p.gate)
	if err := <-refreshed; err == nil {
		t.Error("Refresh succeeded although the provider refused the grant")
	}
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "a" {
		t.Errorf("Credential after the unsaved refusal = %v, %v; want the unexpired a", c, e)
	}
	rec, _ := store.Get("acct")
	if rec.State != StateReauth {
		t.Errorf("state in memory %q, want %q", rec.State, StateReauth)
	}
	if m.Rejected(context.Background(), "acct", rec.Version) || p.refreshCalls() != 1 {
		t.Errorf("refresh calls = %d, want 1: no renewal after the refusal", p.refreshCalls())
	}
	b.fail.Store(false)
	deadline := time.Now().Add(10 * time.Second)
	for len(store.Unsaved()) > 0 {
		if time.Now().After(deadline) {
			t.Fatal("the refusal was not saved once the disk worked again")
		}
		time.Sleep(10 * time.Millisecond)
	}
	recs, _, err := b.Load()
	if err != nil || len(recs) != 1 || recs[0].State != StateReauth {
		t.Errorf("saved records %+v, %v; want acct in state %q", recs, err, StateReauth)
	}
}

func TestAnEarlyRenewalWaitsWhileItsResultCannotBeSaved(t *testing.T) {
	for name, tc := range map[string]struct {
		left    time.Duration
		renewed bool
	}{"the sign-in lasts another hour": {time.Hour, false}, "the sign-in runs out": {time.Minute, true}} {
		t.Run(name, func(t *testing.T) {
			b := &failingBackend{Backend: FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}}
			store, err := openStore(t, b)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
				Kind: protocol.CredentialOAuth, AccessToken: "a", RefreshToken: "r", ExpiresAt: time.Now().Add(tc.left).Unix()}}); err != nil {
				t.Fatal(err)
			}
			p := &fakeProvider{}
			m := NewManager(store, single{p}, Options{})
			t.Cleanup(m.Close)
			b.fail.Store(true)
			_, err = m.Refresh(context.Background(), "acct")
			if spent := p.refreshCalls() == 1; spent != tc.renewed || (err == nil) != tc.renewed {
				t.Fatalf("on a full disk the provider was asked %d times (%v), want it asked: %v", p.refreshCalls(), err, tc.renewed)
			}
			if !tc.renewed && !strings.Contains(err.Error(), "could not be saved (disk full) and the current one still works") {
				t.Errorf("the reason given is %q", err)
			}
			rec, _ := store.Get("acct")
			if !tc.renewed && (rec.State != StateActive || rec.Renewing != nil || rec.Credential.AccessToken != "a") {
				t.Errorf("the account is left as %+v, want it as it was", rec)
			}
		})
	}
}

func TestFailureBacksOffOnlyItsCredential(t *testing.T) {
	p := &fakeProvider{fail: &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Message: "old grant failed"}}
	m, store := newManager(t, p, time.Minute)
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e != nil {
		t.Fatalf("Credential = %v; the old credential still works", e)
	}
	settled(t, m)
	if c := p.refreshCalls(); c != 1 {
		t.Fatalf("refresh calls = %d, want 1", c)
	}
	cur, _ := store.Get("acct")
	if _, err := store.Update("acct", cur.Registration, cur.Version, func(r *Record) {
		r.Credential = protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-login", RefreshToken: "refresh-login", ExpiresAt: time.Now().Add(-time.Minute).Unix()}
	}); err != nil {
		t.Fatal(err)
	}
	p.mu.Lock()
	p.fail = nil
	p.mu.Unlock()
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-2" {
		t.Errorf("Credential = %v, %v; want the replacement renewed (access-2)", c, e)
	}
}

func TestIDsDifferingInCaseAreOneAccount(t *testing.T) {
	store, err := openStore(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "Work", Extension: provID, State: StateActive}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "work", Extension: provID, State: StateActive}); err != ErrExists {
		t.Errorf("creating \"work\" beside \"Work\": %v, want ErrExists", err)
	}
}

type slowLoginProvider struct {
	fakeProvider
	start   chan struct{}
	calling chan struct{}
}

type waitingLogin struct {
	ctx    context.Context
	n      int
	inputs chan map[string]string
}

func (l *waitingLogin) Next() protocol.Reply {
	l.n++
	if l.n == 1 {
		return protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginPrompt}, Prompt: &protocol.Prompt{Kind: protocol.PromptInput}}
	}
	<-l.ctx.Done()
	return protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}}}
}
func (l *waitingLogin) Send(in map[string]string) error { l.inputs <- in; return nil }
func (l *waitingLogin) Close()                          {}

func (p *slowLoginProvider) Login(ctx context.Context, _ protocol.Account, _ protocol.Login) LoginCall {
	close(p.calling)
	<-p.start
	return &waitingLogin{ctx: ctx, inputs: make(chan map[string]string, 1)}
}

func TestInputWhileLoginStarts(t *testing.T) {
	p := &slowLoginProvider{start: make(chan struct{}), calling: make(chan struct{})}
	store, err := openStore(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	started := make(chan error, 1)
	go func() {
		_, err := m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "new"}, Method: "device"})
		started <- err
	}()
	wait(t, p.calling)
	if err := m.LoginInput("login-1", map[string]string{"x": "y"}); !errors.Is(err, ErrConflict) {
		t.Errorf("input while starting: %v, want ErrConflict", err)
	}
	close(p.start)
	if err := <-started; err != nil {
		t.Fatal(err)
	}
	if err := m.LoginInput("login-1", map[string]string{"x": "y"}); err != nil {
		t.Errorf("input once started: %v", err)
	}
	m.CancelLogin("login-1")
}

type endedLoginProvider struct {
	fakeProvider
	sendErr error
}

func (p *endedLoginProvider) Login(ctx context.Context, _ protocol.Account, _ protocol.Login) LoginCall {
	return &endedLogin{ctx: ctx, sendErr: p.sendErr}
}

type endedLogin struct {
	ctx     context.Context
	sendErr error
	n       int
}

func (l *endedLogin) Next() protocol.Reply {
	l.n++
	if l.n == 1 {
		return protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginPrompt}, Prompt: &protocol.Prompt{Kind: protocol.PromptInput}}
	}
	<-l.ctx.Done()
	return protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}}}
}
func (l *endedLogin) Send(map[string]string) error { return l.sendErr }
func (l *endedLogin) Close()                       {}

func TestInputAfterLoginEnds(t *testing.T) {
	for _, tc := range []struct {
		name string
		send error
		want error
	}{
		{"closed connection", fmt.Errorf("write unix @->@test: %w", net.ErrClosed), ErrConflict},
		{"broken connection", errors.New("write unix @->@test: broken pipe"), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := openStore(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
			if err != nil {
				t.Fatal(err)
			}
			m := NewManager(store, single{&endedLoginProvider{sendErr: tc.send}}, Options{})
			t.Cleanup(m.Close)
			if _, err := m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "new"}, Method: "device"}); err != nil {
				t.Fatal(err)
			}
			err = m.LoginInput("login-1", map[string]string{"x": "y"})
			if tc.want != nil {
				if !errors.Is(err, tc.want) {
					t.Errorf("input to an ended login: %v, want %v", err, tc.want)
				}
			} else if err == nil || errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "broken pipe") {
				t.Errorf("input to a login with a broken connection: %v, want the send's own error", err)
			}
			m.CancelLogin("login-1")
		})
	}
}

func TestRenewalNeverReturnsAnotherExtensionsCredential(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, store := newManager(t, p, -time.Minute)
	type result struct {
		c *protocol.Credential
		e *llm.Error
	}
	done := make(chan result, 1)
	go func() {
		c, _, e := m.Credential(context.Background(), provID, "acct")
		done <- result{c, e}
	}()
	wait(t, p.started)
	if err := m.Remove("acct"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: "someone/else", State: StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "theirs"}}); err != nil {
		t.Fatal(err)
	}
	close(p.gate)
	r := <-done
	if r.c != nil {
		t.Fatalf("%s was handed %+v, the credential of another extension's account", provID, r.c)
	}
	if r.e == nil {
		t.Error("no error for an account that was removed")
	}
}

func TestReauthOfAnotherRegistrationIsRefused(t *testing.T) {
	m, store := newManager(t, &fakeProvider{}, time.Hour)
	rec, _ := store.Get("acct")
	if err := store.Delete("acct"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, err := m.StartLogin(ctx, LoginRequest{Account: route.Account{ID: "acct"}, Method: "device", Reauth: true, Registration: rec.Registration})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("StartLogin = %v, want ErrConflict", err)
	}
}

func TestStoredCredentialDoesNotRenew(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, -time.Hour)
	rec := store.List()[0]
	c, e := m.StoredCredential(provID, rec.ID)
	if e != nil || c == nil || c.AccessToken != "access-0" || p.refreshCalls() != 0 {
		t.Fatalf("stored credential=%+v error=%v refreshes=%d", c, e, p.refreshCalls())
	}
	if c, e := m.StoredCredential("another-extension", rec.ID); e == nil || c != nil {
		t.Fatal("stored credential crossed extension boundary")
	}
	c.AccessToken = "changed copy"
	if rec, _ := store.Get(rec.ID); rec.Credential.AccessToken != "access-0" {
		t.Fatal("stored credential was changed by caller")
	}
}

func TestRenewalUnderOldSettingsIsDropped(t *testing.T) {
	newSettings := func(m *Manager, s string) {
		t.Helper()
		if _, err := m.SetAccount("acct", func(a *route.Account) error { a.Settings = json.RawMessage(s); return nil }, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		fail *llm.Error
	}{
		{"refused grant", &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "invalid_grant"}},
		{"account on hold", onHold()},
		{"passing failure", &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "token endpoint down"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 4), fail: tc.fail}
			m, store := newManager(t, p, -time.Minute)
			done := make(chan struct{})
			go func() {
				defer close(done)
				if c, _, e := m.Credential(context.Background(), provID, "acct"); c != nil || e == nil || !e.Retryable {
					t.Errorf("Credential after the change = %+v, %+v", c, e)
				}
			}()
			wait(t, p.started)
			newSettings(m, `{"base_url":"https://elsewhere.example"}`)
			p.gate <- struct{}{}
			wait(t, done)
			if rec, _ := store.Get("acct"); rec.State != StateActive {
				t.Errorf("state %q after a refusal under the old settings, want %q", rec.State, StateActive)
			}
			if e := m.LastRenewalError(func() Record { r, _ := store.Get("acct"); return r }()); e != nil {
				t.Errorf("renewal error %v kept for the new settings", e)
			}
			p.mu.Lock()
			p.fail = nil
			p.mu.Unlock()
			close(p.gate)
			if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-2" || p.refreshCalls() != 2 {
				t.Errorf("Credential = %v, %v after %d refresh calls; want access-2 from a second call", c, e, p.refreshCalls())
			}
		})
	}
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 2)}
	m, store := newManager(t, p, -time.Minute)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Credential(context.Background(), provID, "acct")
	}()
	wait(t, p.started)
	newSettings(m, `{"base_url":"https://elsewhere.example"}`)
	p.gate <- struct{}{}
	wait(t, done)
	if rec, _ := store.Get("acct"); rec.Credential.RefreshToken != "refresh-1" || string(rec.Account.Settings) != `{"base_url":"https://elsewhere.example"}` {
		t.Errorf("record: refresh %q settings %s; want refresh-1 and the new settings", rec.Credential.RefreshToken, rec.Account.Settings)
	}
}

func TestRemoveCallsOnRemove(t *testing.T) {
	store, err := openStore(t, FileBackend{Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var removed []string
	m := NewManager(store, single{&fakeProvider{}}, Options{OnRemove: func(id string) { removed = append(removed, id) }})
	defer m.Close()
	if _, err := m.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "sk-1"}}); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("acct"); err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || removed[0] != "acct" {
		t.Errorf("OnRemove = %v, want [acct]", removed)
	}
}

type immediateLoginProvider struct {
	*fakeProvider
	grant   *protocol.Grant
	onLogin func()
}

type immediateLoginCall struct {
	grant *protocol.Grant
	once  bool
}

func (c *immediateLoginCall) Next() protocol.Reply {
	if !c.once {
		c.once = true
		return protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginDone}, Grant: c.grant}
	}
	return protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled}}}
}
func (c *immediateLoginCall) Send(map[string]string) error { return nil }
func (c *immediateLoginCall) Close()                       {}

func (p *immediateLoginProvider) Login(context.Context, protocol.Account, protocol.Login) LoginCall {
	if p.onLogin != nil {
		p.onLogin()
	}
	return &immediateLoginCall{grant: p.grant}
}

func TestOnCredentialChangeOnRenewalAndRelogin(t *testing.T) {
	p := &immediateLoginProvider{
		fakeProvider: &fakeProvider{},
		grant: &protocol.Grant{
			Credential: &protocol.Credential{
				Kind:         protocol.CredentialOAuth,
				AccessToken:  "access-reauth",
				RefreshToken: "refresh-reauth",
				ExpiresAt:    time.Now().Add(time.Hour).Unix(),
			},
		},
	}
	store, err := openStore(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Create(Record{
		ID:        "acct",
		Extension: provID,
		State:     StateActive,
		Credential: protocol.Credential{
			Kind:         protocol.CredentialOAuth,
			AccessToken:  "access-0",
			RefreshToken: "refresh-0",
			ExpiresAt:    time.Now().Add(time.Hour).Unix(),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)

	changed := make(chan string, 4)
	m.OnCredentialChange(func(id string) { changed <- id })

	if _, err := m.Refresh(context.Background(), "acct"); err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	select {
	case id := <-changed:
		if id != "acct" {
			t.Fatalf("renewal changed id = %q, want acct", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnCredentialChange did not fire on renewal")
	}

	view, err := m.StartLogin(context.Background(), LoginRequest{
		Account: route.Account{ID: "acct"},
		Method:  "device",
		Reauth:  true,
	})
	if err != nil || view.State != LoginDone {
		t.Fatalf("StartLogin reauth = %+v, %v", view, err)
	}
	select {
	case id := <-changed:
		if id != "acct" {
			t.Fatalf("reauth changed id = %q, want acct", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("OnCredentialChange did not fire on reauth")
	}
}

func TestTokenOnlySignInIsNotRenewed(t *testing.T) {
	p := &fakeProvider{}
	m, store := newManager(t, p, time.Hour)
	r, err := store.Create(Record{ID: "token", Extension: provID, State: StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "token-only"}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Refreshable(r) {
		t.Error("a sign-in with only an access token is refreshable; nothing can renew it")
	}
	if rec, _ := store.Get("acct"); !m.Refreshable(rec) {
		t.Error("a sign-in with a refresh token is not refreshable")
	}
	if m.Rejected(context.Background(), "token", r.Version) {
		t.Error("a refused token-only sign-in was reported renewed")
	}
	if _, err := m.Refresh(context.Background(), "token"); !errors.Is(err, ErrConflict) {
		t.Errorf("refresh = %v, want a conflict: the credential cannot be refreshed", err)
	}
	if n := p.refreshCalls(); n != 0 {
		t.Errorf("the provider was asked to refresh %d times, want none", n)
	}
}
