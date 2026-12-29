package cred

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

func shortAsk(t *testing.T, wait, refused time.Duration) {
	t.Helper()
	oldWait, oldRefused := askWait, refusedFor
	askWait, refusedFor = wait, refused
	t.Cleanup(func() { askWait, refusedFor = oldWait, oldRefused })
}

func fixedClock(m *Manager) time.Time {
	now := time.Now().Truncate(time.Second)
	m.now = func() time.Time { return now }
	return now
}

func lease(id, token string, expiresAt time.Time) Record {
	return Record{ID: id, Extension: provID, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: token, ExpiresAt: expiresAt.Unix(),
	}}
}

type askLog struct {
	mu  sync.Mutex
	ids []string
}

func (a *askLog) add(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ids = append(a.ids, id)
	return true
}

func (a *askLog) got() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.ids...)
}

func TestRejectedAsksTheHomeAndRetriesOnTheLeaseItSends(t *testing.T) {
	shortAsk(t, 10*time.Second, 5*time.Minute)
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	now := fixedClock(m)
	first, err := m.PutLeased("home-1", lease("work", "token-1", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}

	var asked askLog
	delivered := make(chan error, 1)
	m.OnLeaseRefused(func(id string) bool {
		asked.add(id)
		go func() {
			_, err := m.PutLeased("home-1", lease(id, "token-2", now.Add(time.Hour)))
			delivered <- err
		}()
		return true
	})

	if !m.Rejected(context.Background(), "work", first.Version) {
		t.Fatal("Rejected = false although the home sent a new lease while it waited")
	}
	if err := <-delivered; err != nil {
		t.Fatal(err)
	}
	if ids := asked.got(); len(ids) != 1 || ids[0] != "work" {
		t.Fatalf("the home was asked about %v, want [work]", ids)
	}
	cred, version, e := m.Credential(context.Background(), provID, "work")
	if e != nil || cred == nil || cred.AccessToken != "token-2" || version == first.Version {
		t.Fatalf("after the new lease: cred=%+v version=%d (was %d) err=%v, want token-2 on a new version", cred, version, first.Version, e)
	}
}

func TestRejectedWithoutANewLeaseHoldsTheAccountUntilOneArrivesOrItLapses(t *testing.T) {
	shortAsk(t, 50*time.Millisecond, 3*time.Minute)
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	now := fixedClock(m)
	first, err := m.PutLeased("home-1", lease("work", "token-1", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	var asked askLog
	m.OnLeaseRefused(asked.add)

	if waiting, _ := m.WaitingForHome(first, now); waiting {
		t.Fatal("WaitingForHome before any refusal")
	}
	if m.Rejected(context.Background(), "work", first.Version) {
		t.Fatal("Rejected = true although no new lease came")
	}
	if ids := asked.got(); len(ids) != 1 || ids[0] != "work" {
		t.Fatalf("the home was asked about %v, want [work]", ids)
	}
	refused, ok := m.Record("work")
	if !ok {
		t.Fatal("the lent record is gone")
	}
	waiting, until := m.WaitingForHome(refused, now)
	if !waiting || !until.Equal(now.Add(3*time.Minute)) {
		t.Fatalf("after the refusal: waiting=%v until=%v, want true until %v", waiting, until, now.Add(3*time.Minute))
	}
	if waiting, _ := m.WaitingForHome(refused, now.Add(3*time.Minute-time.Second)); !waiting {
		t.Error("the hold ended before refusedFor passed")
	}
	if waiting, _ := m.WaitingForHome(refused, now.Add(3*time.Minute+time.Second)); waiting {
		t.Error("the hold outlasted refusedFor")
	}

	renewed, err := m.PutLeased("home-1", lease("work", "token-2", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if waiting, _ := m.WaitingForHome(renewed, now); waiting {
		t.Error("the account is still held after the home sent a new lease")
	}
}

func TestWaitingForHomeWhenALeaseRunsOut(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	now := fixedClock(m)

	expiry := now.Add(10 * time.Minute)
	live, err := m.PutLeased("home-1", lease("live", "t", expiry))
	if err != nil {
		t.Fatal(err)
	}
	waiting, wake := m.WaitingForHome(live, now)
	if waiting || !wake.Equal(expiry.Add(-2*time.Minute)) {
		t.Fatalf("a lease with 10 min left: waiting=%v wake=%v, want false and a wake at %v", waiting, wake, expiry.Add(-2*time.Minute))
	}
	if waiting, _ := m.WaitingForHome(live, expiry.Add(-2*time.Minute-time.Second)); waiting {
		t.Error("a lease with more than 2 min left is held")
	}
	if waiting, _ := m.WaitingForHome(live, expiry.Add(-2*time.Minute)); !waiting {
		t.Error("a lease with 2 min left is not held")
	}

	soon, err := m.PutLeased("home-1", lease("soon", "t", now.Add(90*time.Second)))
	if err != nil {
		t.Fatal(err)
	}
	if waiting, _ := m.WaitingForHome(soon, now); !waiting {
		t.Error("a lease with 90 s left is not held")
	}

	own, err := m.Create(Record{ID: "own", Extension: provID, State: StateActive, Credential: protocol.Credential{
		Kind: protocol.CredentialOAuth, AccessToken: "t", ExpiresAt: now.Add(30 * time.Second).Unix(),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if waiting, wake := m.WaitingForHome(own, now); waiting || !wake.IsZero() {
		t.Errorf("a device's own account: waiting=%v wake=%v, want false and no wake", waiting, wake)
	}
}

func TestRejectedDoesNotWaitWhenTheHomeCannotBeAsked(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	rec, err := m.PutLeased("home-1", leaseRecord("work"))
	if err != nil {
		t.Fatal(err)
	}
	m.OnLeaseRefused(func(string) bool { return false })
	start := time.Now()
	if m.Rejected(context.Background(), "work", rec.Version) {
		t.Fatal("Rejected = true with no home to ask")
	}
	if took := time.Since(start); took >= askWait {
		t.Errorf("Rejected waited %s for a home it could not ask", took)
	}
	if waiting, _ := m.WaitingForHome(rec, time.Now()); !waiting {
		t.Error("the refused account is not waiting for its home")
	}
}

func TestAskAgainAsksAboutLeasesStillRefused(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	rec, err := m.PutLeased("home-1", leaseRecord("work"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutLeased("home-1", leaseRecord("other")); err != nil {
		t.Fatal(err)
	}
	m.OnLeaseRefused(func(string) bool { return false })
	m.Rejected(context.Background(), "work", rec.Version)
	var asked askLog
	m.OnLeaseRefused(asked.add)
	m.AskAgain()
	if got := asked.got(); len(got) != 1 || got[0] != "work" {
		t.Fatalf("asked again about %q, want [work]", got)
	}
}

func TestOnlyALeaseThatRanOutNudgesTheHome(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	now := fixedClock(m)
	for id, expires := range map[string]time.Time{"fresh": now.Add(time.Hour), "lapsed": now.Add(time.Minute)} {
		if _, err := m.PutLeased("home-1", lease(id, "token-"+id, expires)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, e := m.Credential(context.Background(), provID, "lapsed"); e == nil {
		t.Fatal("a lease that ran out gave its token before anything listens for it")
	}
	nudges := 0
	m.OnLeaseRanOut(func() { nudges++ })
	for _, tc := range []struct {
		name string
		meet func()
		want int
	}{
		{"a request reads a fresh lease", func() { _, _, _ = m.Credential(context.Background(), provID, "fresh") }, 0},
		{"routing holds a fresh lease", func() { m.LeaseWanted("fresh") }, 0},
		{"routing holds an account that is gone", func() { m.LeaseWanted("gone") }, 0},
		{"a request reads a lease that ran out", func() { _, _, _ = m.Credential(context.Background(), provID, "lapsed") }, 1},
		{"routing holds a lease that ran out", func() { m.LeaseWanted("lapsed") }, 1},
	} {
		nudges = 0
		if tc.meet(); nudges != tc.want {
			t.Errorf("%s: %d nudges, want %d", tc.name, nudges, tc.want)
		}
	}
}

func TestARequestWaitsForTheLeaseItsHomeIsAboutToSend(t *testing.T) {
	t.Parallel()
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	now := fixedClock(m)
	if _, err := m.PutLeased("home-1", lease("work", "token-1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	m.OnLeaseAwaited(func() bool { return true })
	sent := make(chan error, 1)
	time.AfterFunc(300*time.Millisecond, func() {
		_, err := m.PutLeased("home-1", lease("work", "token-2", now.Add(time.Hour)))
		sent <- err
	})
	start := time.Now()
	if !m.AwaitLease(t.Context(), []string{"work"}) {
		t.Fatal("the wait ended without the lease the home sent")
	}
	if took := time.Since(start); took < 200*time.Millisecond || took > leaseWait/2 {
		t.Fatalf("waited %s for a lease sent after 300ms", took)
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
}

func TestARequestStopsWaitingOnceTheHomeCannotAnswer(t *testing.T) {
	t.Parallel()
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	now := fixedClock(m)
	if _, err := m.PutLeased("home-1", lease("work", "token-1", now.Add(time.Minute))); err != nil {
		t.Fatal(err)
	}
	asked := 0
	m.OnLeaseAwaited(func() bool { asked++; return asked < 3 })
	start := time.Now()
	if m.AwaitLease(t.Context(), []string{"work"}) {
		t.Fatal("a lease that ran out counted as a new one")
	}
	if took := time.Since(start); took > leaseWait/2 {
		t.Fatalf("waited %s for a home known to be away", took)
	}
}

func TestALateRefusalDoesNotHoldTheNextHomesAccount(t *testing.T) {
	changed := false
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{LinkChanged: func(context.Context) bool { return changed }})
	now := fixedClock(m)
	old, err := m.PutLeased("home-1", lease("work", "first", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	changed = true
	if err := m.SetLeaseLink("home-2", "next"); err != nil {
		t.Fatal(err)
	}
	current, err := m.PutLeased("home-2", lease("work", "second", now.Add(time.Hour)))
	if err != nil {
		t.Fatal(err)
	}
	if current.Version != old.Version {
		t.Fatal("expected overlapping lease versions")
	}
	asked := 0
	m.OnLeaseRefused(func(string) bool { asked++; return false })
	m.Rejected(t.Context(), old.ID, old.Version)
	if waiting, _ := m.WaitingForHome(current, now); waiting || asked != 0 {
		t.Error("the new home was asked to replace a lease refused on the previous link")
	}
	changed = false
	m.Rejected(t.Context(), current.ID, current.Version)
	if waiting, _ := m.WaitingForHome(current, now); !waiting || asked != 1 {
		t.Error("the new home was not asked to replace its own refused lease")
	}
}
