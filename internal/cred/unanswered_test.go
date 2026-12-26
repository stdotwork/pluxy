package cred

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type rotatingProvider struct {
	fakeProvider
	mu       sync.Mutex
	spent    map[string]bool
	lose     int
	unsent   int
	sent     []string
	accessIn time.Duration
	now      func() time.Time
}

func (p *rotatingProvider) Refresh(ctx context.Context, a protocol.Account, _ string) (*protocol.Credential, *llm.Error) {
	if p.fakeProvider.started != nil {
		p.fakeProvider.started <- struct{}{}
	}
	if p.fakeProvider.gate != nil {
		select {
		case <-p.fakeProvider.gate:
		case <-ctx.Done():
			return nil, &llm.Error{Code: llm.CodeCancelled, Message: "cancelled"}
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	old := a.Credential.RefreshToken
	if p.unsent > 0 {
		p.unsent--
		return nil, &llm.Error{Code: llm.CodeUnavailable, Retryable: true, Scope: llm.ScopeEndpoint, Message: "connection refused"}
	}
	p.sent = append(p.sent, old)
	if p.spent[old] {
		return nil, &llm.Error{Code: llm.CodeAuth, Scope: llm.ScopeCredential, Message: "refresh_token_reused"}
	}
	p.spent[old] = true
	if p.lose > 0 {
		p.lose--
		return nil, &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Message: "the connection was reset after the request was sent"}
	}
	n := len(p.sent)
	return &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: fmt.Sprintf("access-%d", n),
		RefreshToken: fmt.Sprintf("refresh-%d", n), ExpiresAt: p.now().Add(p.accessIn).Unix()}, nil
}

func (p *rotatingProvider) sentTokens() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.sent...)
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

func unansweredSetup(t *testing.T, accessLeft time.Duration) (*Manager, *Store, *rotatingProvider, *clock, string) {
	t.Helper()
	c := &clock{t: time.Unix(1_900_000_000, 0)}
	p := &rotatingProvider{spent: map[string]bool{}, accessIn: 10 * time.Hour, now: c.now}
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "access-0", RefreshToken: "refresh-0",
		ExpiresAt: c.now().Add(accessLeft).Unix(), RefreshAt: c.now().Add(-time.Second).Unix()}}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, Options{})
	m.now = c.now
	t.Cleanup(m.Close)
	return m, store, p, c, dir
}

func credentialNow(t *testing.T, m *Manager) string {
	t.Helper()
	cr, _, e := m.Credential(context.Background(), provID, "acct")
	if e != nil {
		t.Fatalf("Credential: %v", e)
	}
	settled(t, m)
	return cr.AccessToken
}

func TestUnansweredRenewalWaitsUntilShortlyBeforeExpiry(t *testing.T) {
	m, store, p, c, _ := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	start := c.now()
	expiry := start.Add(4 * 24 * time.Hour)

	if tok := credentialNow(t, m); tok != "access-0" {
		t.Fatalf("token = %q, want access-0", tok)
	}
	rec, _ := store.Get("acct")
	if rec.Renewing == nil || !rec.Renewing.Since.Equal(start) || rec.State != StateActive {
		t.Fatalf("after the lost reply: renewing %+v, state %q; want the claim from %v and active", rec.Renewing, rec.State, start)
	}
	if e := m.LastRenewalError(rec); e == nil || !strings.Contains(e.Message, "no clear answer") {
		t.Errorf("renewal error = %v, want it to say the renewal got no clear answer", e)
	}

	for _, at := range []time.Time{start.Add(failedBackoff + time.Second), start.Add(24 * time.Hour), expiry.Add(-unansweredLead - time.Second)} {
		c.set(at)
		if tok := credentialNow(t, m); tok != "access-0" {
			t.Fatalf("at %v: token = %q, want the signed-in access-0", at.Sub(start), tok)
		}
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Fatalf("refresh tokens sent = %v, want only the first: the spent token was sent again while the sign-in still worked", sent)
	}

	c.set(expiry.Add(-unansweredLead))
	credentialNow(t, m)
	if sent := p.sentTokens(); len(sent) != 2 || sent[1] != "refresh-0" {
		t.Fatalf("refresh tokens sent = %v, want refresh-0 again shortly before expiry", sent)
	}
	rec, _ = store.Get("acct")
	if rec.State != StateReauth || rec.Renewing != nil || !strings.Contains(rec.Reason, "got no clear answer") {
		t.Errorf("after the provider refused the spent token: state %q, renewing %+v, reason %q; want %q, no claim, and the lost renewal named",
			rec.State, rec.Renewing, rec.Reason, StateReauth)
	}
}

func TestUnansweredRenewalThatNeverRanRenewsBeforeExpiry(t *testing.T) {
	m, store, p, c, _ := unansweredSetup(t, time.Hour)
	p.lose = 1
	credentialNow(t, m)
	p.mu.Lock()
	p.spent = map[string]bool{}
	p.mu.Unlock()

	c.set(c.now().Add(time.Hour - unansweredLead))
	credentialNow(t, m)
	rec, _ := store.Get("acct")
	if rec.Credential.AccessToken != "access-2" || rec.Renewing != nil || rec.State != StateActive {
		t.Errorf("record = %q, renewing %+v, state %q; want the renewed access-2, no claim, active", rec.Credential.AccessToken, rec.Renewing, rec.State)
	}
}

func TestRenewalThatNeverLeftKeepsNoClaim(t *testing.T) {
	m, store, p, _, dir := unansweredSetup(t, time.Hour)
	p.unsent = 1
	credentialNow(t, m)
	rec, _ := store.Get("acct")
	if rec.Renewing != nil {
		t.Errorf("a renewal that never reached the provider left a claim: %+v", rec.Renewing)
	}
	m.Close()
	reopened, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if rec, _ := reopened.Get("acct"); rec.Renewing != nil {
		t.Errorf("the saved record holds a claim: %+v", rec.Renewing)
	}
}

func TestUnansweredRenewalIsKnownAfterARestart(t *testing.T) {
	m, _, p, c, dir := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	credentialNow(t, m)
	m.Close()

	store, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m = NewManager(store, single{p}, Options{})
	m.now = c.now
	t.Cleanup(m.Close)
	c.set(c.now().Add(time.Hour))
	if tok := credentialNow(t, m); tok != "access-0" {
		t.Fatalf("after the restart: token = %q, want access-0", tok)
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Errorf("after the restart the spent refresh token was sent again: %v", sent)
	}
	rec, _ := store.Get("acct")
	if e := m.LastRenewalError(rec); e == nil || !strings.Contains(e.Message, "no clear answer") {
		t.Errorf("after the restart: renewal error = %v, want the unanswered renewal", e)
	}
}

func TestNewSignInClearsTheClaim(t *testing.T) {
	m, _, p, _, _ := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	credentialNow(t, m)
	if _, err := m.SetDisabled("acct", true); err != nil {
		t.Fatal(err)
	}
	rec, err := m.Adopt("acct", protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fresh", RefreshToken: "fresh-refresh"})
	if err != nil {
		t.Fatal(err)
	}
	if rec.Renewing != nil {
		t.Errorf("a new credential kept the old claim: %+v", rec.Renewing)
	}
}

func TestSettingsChangeKeepsTheClaim(t *testing.T) {
	m, store, p, c, _ := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	credentialNow(t, m)
	if _, err := m.SetAccount("acct", func(a *route.Account) error { a.Priority = 3; return nil }, nil, nil); err != nil {
		t.Fatal(err)
	}
	c.set(c.now().Add(failedBackoff + time.Minute))
	if tok := credentialNow(t, m); tok != "access-0" {
		t.Fatalf("token = %q, want access-0", tok)
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Errorf("a settings change let the spent token go out again: %v", sent)
	}
	if rec, _ := store.Get("acct"); rec.Renewing == nil {
		t.Error("a settings change dropped the claim")
	}
}

func TestUnansweredRenewalWithExpiredSignInTriesAgainAfterTheBackoff(t *testing.T) {
	m, _, p, c, _ := unansweredSetup(t, -time.Minute)
	p.lose = 1
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil {
		t.Fatal("an expired sign-in whose renewal got no answer was handed out")
	}
	settled(t, m)
	c.set(c.now().Add(failedBackoff))
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil || e.Code != llm.CodeAuth {
		t.Errorf("Credential = %v, want the refusal of the spent token", e)
	}
	if sent := p.sentTokens(); len(sent) != 2 {
		t.Errorf("refresh tokens sent = %v, want two: with nothing left to protect, pluxy tries again", sent)
	}
}

func TestUpstreamRefusalAfterARestartWaitsForTheBackoff(t *testing.T) {
	m, _, p, c, dir := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	credentialNow(t, m)
	m.Close()
	store, err := Open(FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	m = NewManager(store, single{p}, Options{})
	m.now = c.now
	t.Cleanup(m.Close)
	rec, _ := store.Get("acct")
	c.set(c.now().Add(time.Minute))
	if m.Rejected(context.Background(), "acct", rec.Version) {
		t.Error("an upstream refusal a minute after the lost reply reported a renewal")
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Fatalf("an upstream refusal right after a restart sent the spent token again: %v", sent)
	}
	c.set(c.now().Add(failedBackoff))
	m.Rejected(context.Background(), "acct", rec.Version)
	if sent := p.sentTokens(); len(sent) != 2 {
		t.Errorf("an upstream refusal after the backoff sent %v, want the token once more", sent)
	}
}

func TestRenewalNoteIsKeptInMemoryWhileTheDiskIsFull(t *testing.T) {
	t.Parallel()
	c := &clock{t: time.Unix(1_900_000_000, 0)}
	p := &rotatingProvider{spent: map[string]bool{}, accessIn: time.Hour, now: c.now, lose: 1}
	dir := filepath.Join(t.TempDir(), "credentials")
	b := &failingBackend{Backend: FileBackend{Dir: dir}}
	store, err := Open(b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "access-0", RefreshToken: "refresh-0",
		ExpiresAt: c.now().Add(time.Hour).Unix(), RefreshAt: c.now().Add(-time.Second).Unix()}}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{p}, Options{})
	m.now = c.now
	t.Cleanup(m.Close)
	b.fail.Store(true)
	credentialNow(t, m)
	if sent := p.sentTokens(); len(sent) != 0 {
		t.Fatalf("with the disk full, a renewal that can wait sent %v", sent)
	}
	c.set(c.now().Add(2 * unreachedBackoff))
	rec, _ := store.Get("acct")
	m.Rejected(context.Background(), "acct", rec.Version)
	c.set(c.now().Add(failedBackoff + time.Second))
	if tok := credentialNow(t, m); tok != "access-0" {
		t.Fatalf("token = %q, want access-0", tok)
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Fatalf("with the disk full, the spent token was sent again: %v", sent)
	}
	b.fail.Store(false)
	eventually(t, "the note is on disk", func() bool { return onDisk(t, dir, "acct").Renewing != nil })
}

func TestUnansweredRenewalWithoutExpiryWaits(t *testing.T) {
	m, store, p, c, _ := unansweredSetup(t, time.Hour)
	rec, _ := store.Get("acct")
	if _, err := store.Update("acct", rec.Registration, rec.Version, func(r *Record) { r.Credential.ExpiresAt = 0 }); err != nil {
		t.Fatal(err)
	}
	p.lose = 1
	m.Credential(context.Background(), provID, "acct")
	settled(t, m)
	c.set(c.now().Add(24 * time.Hour))
	if tok := credentialNow(t, m); tok != "access-0" {
		t.Fatalf("token = %q, want access-0", tok)
	}
	if sent := p.sentTokens(); len(sent) != 1 {
		t.Errorf("a sign-in with no expiry sent the spent token again: %v", sent)
	}
}

func TestNeverSentRenewalClearsItsNoteAfterAnAccountChange(t *testing.T) {
	m, store, p, _, _ := unansweredSetup(t, time.Hour)
	p.unsent = 1
	p.fakeProvider.gate = make(chan struct{})
	p.fakeProvider.started = make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		m.Credential(context.Background(), provID, "acct")
	}()
	wait(t, p.fakeProvider.started)
	if _, err := m.SetAccount("acct", func(a *route.Account) error { a.Priority = 5; return nil }, nil, nil); err != nil {
		t.Fatal(err)
	}
	close(p.fakeProvider.gate)
	wait(t, done)
	settled(t, m)
	if rec, _ := store.Get("acct"); rec.Renewing != nil {
		t.Errorf("a renewal that never left kept its note after an account change: %+v", rec.Renewing)
	}
}

func TestRenewalReturningTheSameCredentialClearsTheNote(t *testing.T) {
	m, store, _, _, _ := unansweredSetup(t, time.Hour)
	rec, _ := store.Get("acct")
	same := &sameProvider{cred: rec.Credential}
	m.provs = single{same}
	if _, err := m.Refresh(context.Background(), "acct"); err != nil {
		t.Fatal(err)
	}
	if rec, _ := store.Get("acct"); rec.Renewing != nil {
		t.Errorf("a renewal that returned the same credential kept its note: %+v", rec.Renewing)
	}
}

type sameProvider struct {
	fakeProvider
	cred protocol.Credential
}

func (p *sameProvider) Refresh(context.Context, protocol.Account, string) (*protocol.Credential, *llm.Error) {
	c := p.cred
	return &c, nil
}

func TestRenewalOnItsWayIsNotReportedAsUnanswered(t *testing.T) {
	m, store, p, _, _ := unansweredSetup(t, time.Hour)
	p.fakeProvider.gate = make(chan struct{})
	p.fakeProvider.started = make(chan struct{}, 1)
	m.Credential(context.Background(), provID, "acct")
	wait(t, p.fakeProvider.started)
	rec, _ := store.Get("acct")
	if rec.Renewing == nil {
		t.Fatal("no note on disk while the renewal is on its way")
	}
	if e := m.LastRenewalError(rec); e != nil {
		t.Errorf("renewal error while the renewal is on its way = %v, want none", e)
	}
	close(p.fakeProvider.gate)
	settled(t, m)
}

func TestEarlierUnansweredRenewalIsReportedWhileItsRetryIsOnItsWay(t *testing.T) {
	m, store, p, c, _ := unansweredSetup(t, 4*24*time.Hour)
	p.lose = 1
	start := c.now()
	credentialNow(t, m)

	c.set(start.Add(4*24*time.Hour - unansweredLead))
	p.fakeProvider.gate = make(chan struct{})
	p.fakeProvider.started = make(chan struct{}, 1)
	m.Credential(context.Background(), provID, "acct")
	wait(t, p.fakeProvider.started)
	rec, _ := store.Get("acct")
	if rec.Renewing == nil || !rec.Renewing.Since.Equal(start) {
		t.Fatalf("note while the retry is on its way = %+v, want the one from %v", rec.Renewing, start)
	}
	want := "a renewal sent at " + start.UTC().Format(time.RFC3339) + " got no clear answer"
	if e := m.LastRenewalError(rec); e == nil || !strings.Contains(e.Message, want) {
		t.Errorf("renewal error while the retry is on its way = %v, want it to say %q", e, want)
	}
	close(p.fakeProvider.gate)
	settled(t, m)
}
