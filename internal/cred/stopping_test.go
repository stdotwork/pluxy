package cred

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/llm"
)

func TestStoppingLetsARunningRenewalFinishAndSave(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	dir := filepath.Join(t.TempDir(), "credentials")
	store := seed(t, FileBackend{Dir: dir}, -time.Minute)
	m := NewManager(store, single{p}, Options{})
	go m.Credential(context.Background(), provID, "acct")
	wait(t, p.started)
	finished := make(chan struct{})
	go func() {
		m.FinishRenewals(10 * time.Second)
		close(finished)
	}()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-finished:
		t.Fatal("stopping did not wait for the running renewal")
	default:
	}
	close(p.gate)
	wait(t, finished)
	m.Close()

	rec := onDisk(t, dir, "acct")
	if rec.Credential.RefreshToken != "refresh-1" || rec.Renewing != nil {
		t.Errorf("on disk after stopping: refresh token %q, renewing %v; want the renewed refresh-1 and no renewal out", rec.Credential.RefreshToken, rec.Renewing)
	}
}

func TestStoppingWaitsOnlyAsLongAsItSays(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{gate: make(chan struct{}), started: make(chan struct{}, 1)}
	m, _ := newManager(t, p, -time.Minute)
	go m.Credential(context.Background(), provID, "acct")
	wait(t, p.started)
	start := time.Now()
	m.FinishRenewals(200 * time.Millisecond)
	if took := time.Since(start); took < 200*time.Millisecond || took > 5*time.Second {
		t.Errorf("stopping waited %s for a renewal that never ends, want about 200ms", took)
	}
}

func TestStoppingStartsNoRenewal(t *testing.T) {
	t.Parallel()
	p := &fakeProvider{}
	m, _ := newManager(t, p, -time.Minute)
	m.FinishRenewals(time.Second)
	_, _, e := m.Credential(context.Background(), provID, "acct")
	if e == nil || e.Code != llm.CodeUnavailable {
		t.Errorf("a credential due for renewal while core stops gave %v, want unavailable", e)
	}
	if c := p.refreshCalls(); c != 0 {
		t.Errorf("refresh calls = %d while core stops, want 0", c)
	}
}
