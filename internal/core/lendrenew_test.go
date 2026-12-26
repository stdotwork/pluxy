package core

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/cred"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func startLendingCore(t *testing.T, records ...cred.Record) *rulesCore {
	t.Helper()
	devices := `{"devices":[{"id":"` + laptopID + `","name":"laptop","token_sha256":"00","match":"amber-otter-maple","linked_at":"2026-12-09T00:00:00Z"}]}`
	return startEchoCoreAfter(t, nil, func(configPath string) {
		stateDir := StateDir(configPath)
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stateDir, devicesFile), []byte(devices), 0o600); err != nil {
			t.Fatal(err)
		}
		seedLeaseStore(t, filepath.Dir(configPath), records...)
	})
}

func signIn(id string) cred.Record {
	return cred.Record{ID: id, Extension: echoFakeID, State: cred.StateActive, Credential: protocol.Credential{Kind: protocol.CredentialOAuth,
		AccessToken: "access-" + id, RefreshToken: "refresh-" + id, ExpiresAt: time.Now().Add(8 * time.Hour).Unix()}}
}

func (l *lender) lends(id string) bool {
	return slices.Contains(l.accounts(), management.LentAccount{ID: id, Lent: true})
}

func eventually(t *testing.T, most time.Duration, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(most); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("after %s, not yet: %s", most, what)
		}
	}
}

func (r *rulesCore) renewals() []string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, renewalsLog))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func (r *rulesCore) askAgain(id string) {
	r.t.Helper()
	l := r.core.lender
	l.ask(laptopID, id)
	eventually(r.t, 10*time.Second, "the home takes up what the device asked", func() bool {
		l.mu.Lock()
		defer l.mu.Unlock()
		return len(l.pending) == 0
	})
}

func TestTheHomeLendsAChangeWhileAnotherSignInIsBeingRenewedOnce(t *testing.T) {
	every := askedEvery
	askedEvery = 0
	t.Cleanup(func() { askedEvery = every })
	r := startLendingCore(t, signIn("work"), signIn("other"))
	c := r.core
	if err := c.home.Keep(); err != nil {
		t.Fatal(err)
	}
	eventually(t, 10*time.Second, "the home lends both accounts", func() bool { return c.lender.lends("work") && c.lender.lends("other") })
	hold := filepath.Join(r.dir, holdRenewals)
	if err := os.WriteFile(hold, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(hold) })
	refused, _ := c.creds.Record("work")

	c.lender.ask(laptopID, "work")
	eventually(t, 10*time.Second, "the renewal starts", func() bool { return len(r.renewals()) == 1 })
	if _, err := c.creds.SetDisabled("other", true); err != nil {
		t.Fatal(err)
	}
	eventually(t, 5*time.Second, "the account turned off is taken off the devices while the renewal of the other one runs",
		func() bool { return !c.lender.lends("other") })
	if !c.lender.lends("work") {
		t.Error("the account being renewed was taken off the devices")
	}

	var refusals sync.WaitGroup
	for range 8 {
		r.askAgain("work")
		refusals.Go(func() { c.creds.Rejected(context.Background(), "work", refused.Version) })
	}
	if err := os.Remove(hold); err != nil {
		t.Fatal(err)
	}
	refusals.Wait()
	r.askAgain("work")
	if got, _ := c.creds.Record("work"); got.Credential.AccessToken != "after access-work" || !got.Usable() {
		t.Errorf("the sign-in after the renewal: %+v, want it renewed once and usable", got)
	}
	if got, want := r.renewals(), []string{"started refresh-work", "ended"}; !slices.Equal(got, want) {
		t.Errorf("renewals at the provider = %q, want %q", got, want)
	}
}

func TestAReturningHomeWaitsBeforeAScheduledRenewal(t *testing.T) {
	due := signIn("work")
	due.Credential.RefreshAt = time.Now().Add(-time.Minute).Unix()
	r := startLendingCore(t, due)
	eventually(t, 10*time.Second, "the home lends the current access token", func() bool { return r.core.lender.lends("work") })
	time.Sleep(500 * time.Millisecond)
	if len(r.renewals()) != 0 {
		t.Fatal("the returning home renewed in the background without checking whether it was replaced")
	}
	if err := r.core.home.Keep(); err != nil {
		t.Fatal(err)
	}
	r.core.creds.RenewSharedNow()
	eventually(t, 10*time.Second, "the scheduled renewal resumes", func() bool { return len(r.renewals()) == 2 })
}
