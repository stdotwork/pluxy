package cred

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/sdk/protocol"
)

var joe = map[string]string{"email": "joe@example.test"}

type clashRig struct {
	m   *Manager
	dir string
	now time.Time
}

func (c *clashRig) start(t *testing.T, opts Options) {
	t.Helper()
	store, err := Open(FileBackend{Dir: c.dir})
	if err != nil {
		t.Fatal(err)
	}
	c.m = NewManager(store, single{&fakeProvider{}}, opts)
	c.m.now = func() time.Time { return c.now }
	t.Cleanup(c.m.Close)
	if err := c.m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
}

func (c *clashRig) moveMineAsWork(t *testing.T, lease *protocol.Credential) {
	t.Helper()
	if _, err := c.m.Create(signInOf("mine", "refresh-mine", c.now)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if err := c.m.HandOver("mine", "move-a", "work", lease); err != nil {
		t.Fatal(err)
	}
}

func (c *clashRig) keepOwnWork(t *testing.T) {
	t.Helper()
	own := ownSignIn("work", "refresh-joe")
	own.Identity = joe
	if _, err := c.m.Create(own); err != nil {
		t.Fatal(err)
	}
}

func (c *clashRig) homeLends(t *testing.T, refused int, keep []string, leases ...Record) {
	t.Helper()
	if errs := c.m.SetLeased("home-1", leases, keep); len(errs) != refused {
		t.Fatalf("SetLeased refused %v, want %d", errs, refused)
	}
}

func (c *clashRig) has(t *testing.T, when string, want map[string]string) {
	t.Helper()
	got := map[string]string{}
	for _, r := range c.m.Records() {
		got[r.ID] = r.Credential.AccessToken
	}
	if len(got) != len(want) {
		t.Fatalf("%s the device has %v, want %v", when, got, want)
	}
	for id, token := range want {
		if got[id] != token {
			t.Fatalf("%s the device has %v, want %v", when, got, want)
		}
	}
}

func leaseOf(id, token string, identity map[string]string) Record {
	r := lent(id)
	r.Identity, r.Credential.AccessToken = identity, token
	return r
}

func newClashRig(t *testing.T, opts Options) *clashRig {
	t.Helper()
	c := &clashRig{dir: filepath.Join(t.TempDir(), "credentials"), now: time.Now()}
	c.start(t, opts)
	return c
}

func TestAMovedAccountWhoseHomeIDIsAnotherAccountHereGoesOnUnderItsOwn(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	own, _ := c.m.Record("work")
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)

	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.has(t, "after the home's first lease", map[string]string{"mine": "home-1st", "work": "access-work"})
	c.now = c.now.Add(HandoverWait + time.Second)
	c.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane))
	c.has(t, "after the wait for the home's lease", map[string]string{"mine": "home-2nd", "work": "access-work"})

	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, []string{"work"})
	c.has(t, "after a restart while the home cannot make a lease", map[string]string{"mine": "home-2nd", "work": "access-work"})
	c.homeLends(t, 0, nil, leaseOf("work", "home-3rd", jane))
	c.has(t, "after the home's next lease", map[string]string{"mine": "home-3rd", "work": "access-work"})

	var asked []string
	c.m.OnLeaseRefused(func(id string) bool { asked = append(asked, id); return false })
	mine, _ := c.m.Record("mine")
	c.m.Rejected(context.Background(), "mine", mine.Version)
	c.m.AskAgain()
	if !slices.Equal(asked, []string{"work", "work"}) {
		t.Errorf("the device asked its home for new leases of %v, want of work, once refused and again on reconnecting", asked)
	}

	if now, _ := c.m.Record("work"); now.Version != own.Version || now.Home != "" || now.Credential.RefreshToken != "refresh-joe" {
		t.Fatalf("the device's own work was changed: %+v, was %+v", now, own)
	}
	c.homeLends(t, 0, nil)
	c.has(t, "after the home stopped lending it", map[string]string{"work": "access-work"})
}

func TestAMovedAccountTakesTheHomesIDOnceThatIsFreeAndStaysTurnedOff(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.homeLends(t, 1, nil, leaseOf("mine", "home-joe", joe), leaseOf("work", "home-jane", jane))
	c.has(t, "while its own work stays", map[string]string{"mine": "home-jane", "work": "access-work"})
	if _, err := c.m.SetDisabled("mine", true); err != nil {
		t.Fatal(err)
	}
	if err := c.m.Remove("work"); err != nil {
		t.Fatal(err)
	}
	c.homeLends(t, 0, nil, leaseOf("mine", "home-joe", joe), leaseOf("work", "home-jane", jane))
	c.has(t, "once its own work went", map[string]string{"mine": "home-joe", "work": "home-jane"})
	work, _ := c.m.Record("work")
	mine, _ := c.m.Record("mine")
	if !work.Disabled || mine.Disabled || work.HomeID != "" || mine.HomeID != "" {
		t.Fatalf("work: off %v, home ID %q; mine: off %v, home ID %q; want only the account turned off here off, both under the home's IDs", work.Disabled, work.HomeID, mine.Disabled, mine.HomeID)
	}
}

func TestAMovedAccountGoesOnWhereTheConfigHasTheHomesID(t *testing.T) {
	c := newClashRig(t, Options{Reserved: func(id string) bool { return id == "work" }})
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.now = c.now.Add(HandoverWait + time.Second)
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.has(t, "after the home's lease", map[string]string{"mine": "home-1st"})
}

func TestAMovedAccountTheDeviceCannotLeaseWaitsForItsHomeUnderItsOwnID(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	c.moveMineAsWork(t, nil)
	mine, ok := c.m.Record("mine")
	if waiting, _ := c.m.WaitingForHome(mine, c.now); !ok || !waiting || mine.Credential.RefreshToken != "" {
		t.Fatalf("mine: %+v, kept %v; want it waiting for the home, without its refresh token", mine, ok)
	}
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.has(t, "after the home's lease", map[string]string{"mine": "home-1st", "work": "access-work"})
}

func TestAMovedAccountComesBackUnderItsOwnIDWhenTheHomeLendsItAgain(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.homeLends(t, 0, nil)
	c.has(t, "while the home does not lend it", map[string]string{"work": "access-work"})
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 1, nil, leaseOf("work", "home-other", map[string]string{"email": "ann@example.test"}))
	c.has(t, "after the home lent another user's account of that ID", map[string]string{"work": "access-work"})
	c.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane))
	c.has(t, "after the home lent it again", map[string]string{"mine": "home-2nd", "work": "access-work"})
	c.homeLends(t, 0, nil)

	c.homeLends(t, 0, nil, leaseOf("mine", "home-joe", joe))
	c.homeLends(t, 1, nil, leaseOf("mine", "home-joe", joe), leaseOf("work", "home-3rd", jane))
	c.has(t, "after the home gave its old ID here to another account", map[string]string{"mine": "home-joe", "work": "access-work"})

	if err := c.m.SetLeaseHome(""); err != nil {
		t.Fatal(err)
	}
	if ids, err := (FileBackend{Dir: c.dir}).LoadKeptIDs(); err != nil || len(ids) != 0 {
		t.Fatalf("after the link ended the store keeps %+v, %v; want none", ids, err)
	}
}

func TestTwoAccountsMovedIntoOneOfTheHomesEndAsOne(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	if _, err := c.m.Create(signInOf("second", "refresh-second", c.now)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.StartMove("second", "home-1", "move-b"); err != nil {
		t.Fatal(err)
	}
	if err := c.m.HandOver("second", "move-b", "work", &lease); err != nil {
		t.Fatal(err)
	}
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.has(t, "after the home's lease", map[string]string{"mine": "home-1st", "work": "access-work"})
}

func TestTheHomesAccountOfTheMovedOnesIDArrivesOnceTheMovedOneEnds(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.homeLends(t, 0, nil, leaseOf("work", "home-jane", jane))
	c.homeLends(t, 0, nil, leaseOf("mine", "home-joe", joe))
	c.has(t, "after the home removed work and lent its own mine", map[string]string{"mine": "home-joe", "work": "access-work"})
}
