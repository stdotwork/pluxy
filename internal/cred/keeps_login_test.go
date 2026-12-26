package cred

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func seed(t *testing.T, b Backend, expiresIn time.Duration) *Store {
	t.Helper()
	store, err := openStore(t, b)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{ID: "acct", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "a0", RefreshToken: "refresh-0", ExpiresAt: time.Now().Add(expiresIn).Unix()}}); err != nil {
		t.Fatal(err)
	}
	return store
}

func onDisk(t *testing.T, dir, id string) Record {
	t.Helper()
	recs, _, err := FileBackend{Dir: dir}.Load()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("%s holds no record %q", dir, id)
	return Record{}
}

func savedRefreshToken(dir, id string) string {
	b, err := os.ReadFile(filepath.Join(dir, id+ext))
	if err != nil {
		return ""
	}
	var r Record
	if json.Unmarshal(b, &r) != nil {
		return ""
	}
	return r.Credential.RefreshToken
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestRotatedTokenIsKeptWhenSavingItFails(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "credentials")
	b := &failingBackend{Backend: FileBackend{Dir: dir}}
	store := seed(t, b, time.Minute)
	p := &fakeProvider{ttl: time.Minute}
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	b.fail.Store(true)
	if _, err := m.Refresh(context.Background(), "acct"); err != nil {
		t.Fatalf("Refresh with the disk full = %v; the renewal worked, only its save failed", err)
	}
	if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-1" {
		t.Fatalf("Credential = %v, %v; want the renewed access-1 while its save is pending", c, e)
	}
	p.mu.Lock()
	p.ttl = 0
	p.mu.Unlock()
	if rec, err := m.Refresh(context.Background(), "acct"); err != nil || rec.Credential.RefreshToken != "refresh-2" {
		t.Fatalf("a second renewal while the save is pending = %q, %v; want refresh-2, renewed from refresh-1, never refresh-0 again", rec.Credential.RefreshToken, err)
	}
	if r := onDisk(t, dir, "acct"); r.Credential.RefreshToken != "refresh-0" {
		t.Fatalf("disk holds %q while it is full, want the old refresh-0", r.Credential.RefreshToken)
	}
	b.fail.Store(false)
	eventually(t, "the renewed credential is on disk", func() bool { return savedRefreshToken(dir, "acct") == "refresh-2" })
	for range 3 {
		if c, _, e := m.Credential(context.Background(), provID, "acct"); e != nil || c.AccessToken != "access-2" {
			t.Errorf("Credential = %v, %v; want access-2", c, e)
		}
	}
	if rec, _ := store.Get("acct"); rec.State != StateActive || p.refreshCalls() != 2 {
		t.Errorf("account %q (%s) after %d refresh calls; want active after 2", rec.State, rec.Reason, p.refreshCalls())
	}
	if len(store.Unsaved()) != 0 {
		t.Errorf("unsaved accounts %v after the disk came back", store.Unsaved())
	}
}

func TestStoppingCoreSavesAPendingCredential(t *testing.T) {
	t.Cleanup(func(was time.Duration) func() { return func() { saveRetry = was } }(saveRetry))
	saveRetry = time.Hour
	dir := filepath.Join(t.TempDir(), "credentials")
	b := &failingBackend{Backend: FileBackend{Dir: dir}}
	store := seed(t, b, time.Minute)
	m := NewManager(store, single{&fakeProvider{}}, Options{})
	b.fail.Store(true)
	if _, err := m.Refresh(context.Background(), "acct"); err != nil {
		t.Fatal(err)
	}
	b.fail.Store(false)
	m.Close()
	if r := onDisk(t, dir, "acct"); r.Credential.RefreshToken != "refresh-1" || r.State != StateActive {
		t.Errorf("after core stopped, disk holds %q in state %q; want refresh-1, active", r.Credential.RefreshToken, r.State)
	}
}

func TestSecondCoreOnOneFolderIsRefused(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	p := &fakeProvider{}
	sa := seed(t, FileBackend{Dir: dir}, time.Minute)
	ma := NewManager(sa, single{p}, Options{})
	t.Cleanup(ma.Close)
	_, err := Open(FileBackend{Dir: dir})
	want := fmt.Sprintf("credential store: %s is in use by another pluxy core (process %d)", dir, os.Getpid())
	if err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("opening a folder another core holds: %v, want an error starting %q", err, want)
	}
	if _, err := ma.Refresh(context.Background(), "acct"); err != nil {
		t.Fatal(err)
	}
	ma.Close()
	again, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatalf("opening the folder once the first core stopped: %v", err)
	}
	if rec, _ := again.Get("acct"); rec.State != StateActive || rec.Credential.RefreshToken != "refresh-1" {
		t.Errorf("after restart the account is %q with refresh token %q; the first core had saved refresh-1 and an active login", rec.State, rec.Credential.RefreshToken)
	}
}

func TestOpenLeavesAnotherCoresTempFileAlone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	first := seed(t, FileBackend{Dir: dir}, time.Minute)
	tmp := filepath.Join(dir, ".tmp-inflight")
	if err := os.WriteFile(tmp, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(FileBackend{Dir: dir}); err == nil {
		t.Fatal("a second store opened a folder another one holds")
	}
	if _, _, err := (FileBackend{Dir: dir}).Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); err != nil {
		t.Fatalf("the holder's in-flight temp file was deleted: %v", err)
	}
	first.Close()
	if _, err := openStore(t, FileBackend{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Errorf("a temp file the last holder left behind is still there once a new one holds the folder: %v", err)
	}
}

func TestHungRefreshDoesNotBlockAValidToken(t *testing.T) {
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, _ := newManager(t, p, time.Minute)
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			if c, _, e := m.Credential(ctx, provID, "acct"); e != nil || c.AccessToken != "access-0" {
				t.Errorf("Credential = %v, %v; the access token is valid for another minute, so it is handed out while the renewal runs", c, e)
			}
		})
	}
	wg.Wait()
	wait(t, p.started)
	select {
	case <-p.started:
		t.Error("a second renewal started while the first one runs")
	default:
	}
}

func TestRefreshHasADeadline(t *testing.T) {
	t.Cleanup(func(was time.Duration) func() { return func() { refreshTimeout = was } }(refreshTimeout))
	refreshTimeout = 200 * time.Millisecond
	p := &fakeProvider{gate: make(chan struct{})}
	m, store := newManager(t, p, -time.Minute)
	start := time.Now()
	c, _, e := m.Credential(context.Background(), provID, "acct")
	if c != nil || e == nil || e.Code != llm.CodeUnavailable || e.RetryAfterMS <= 0 || !strings.Contains(e.Message, "did not finish the refresh within") {
		t.Fatalf("Credential = %v, %+v; want unavailable with retry_after_ms, saying the refresh ran out of time", c, e)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("a request waited %s on a refresh that never answers", took)
	}
	rec, _ := store.Get("acct")
	if last := m.LastRenewalError(rec); last == nil || last.Code != llm.CodeExtensionTimeout {
		t.Errorf("last renewal error %+v, want %s", last, llm.CodeExtensionTimeout)
	}
	if rec.State != StateActive || rec.Credential.RefreshToken != "refresh-0" {
		t.Errorf("a refresh that ran out of time changed the record: state %q, refresh %q", rec.State, rec.Credential.RefreshToken)
	}
}

type unknownOutcome struct {
	fakeProvider
	sent []string
}

func (p *unknownOutcome) Refresh(_ context.Context, a protocol.Account, _ string) (*protocol.Credential, *llm.Error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, a.Credential.RefreshToken)
	return nil, &llm.Error{Code: llm.CodeUnavailable, Scope: llm.ScopeEndpoint, Message: "the connection was reset after the request was sent"}
}

func TestRenewalAfterAnUnknownOutcomeSendsTheSameRefreshToken(t *testing.T) {
	p := &unknownOutcome{}
	store := seed(t, FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}, -time.Minute)
	m := NewManager(store, single{p}, Options{})
	t.Cleanup(m.Close)
	start := time.Now()
	m.now = func() time.Time { return start }
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil {
		t.Fatal("Credential worked although the refresh failed")
	}
	if _, _, e := m.Credential(context.Background(), provID, "acct"); e == nil || e.RetryAfterMS <= 0 {
		t.Fatalf("Credential during the backoff = %+v, want a wait", e)
	}
	m.now = func() time.Time { return start.Add(failedBackoff + time.Second) }
	m.Credential(context.Background(), provID, "acct")
	p.mu.Lock()
	defer p.mu.Unlock()
	if fmt.Sprint(p.sent) != "[refresh-0 refresh-0]" {
		t.Errorf("refresh tokens sent: %v; want refresh-0 once, then again after the backoff", p.sent)
	}
	if rec, _ := store.Get("acct"); rec.State != StateActive {
		t.Errorf("an unknown outcome changed the account to %q", rec.State)
	}
}
