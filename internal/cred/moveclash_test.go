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
	c.handOver(t, "mine", "move-a", "work", lease)
}

func (c *clashRig) handOver(t *testing.T, id, move, as string, lease *protocol.Credential) string {
	t.Helper()
	here, err := c.m.HandOver(id, move, as, lease)
	if err != nil {
		t.Fatal(err)
	}
	return here
}

func (c *clashRig) pauses(t *testing.T, r Record, move string) {
	t.Helper()
	if _, err := c.m.Create(r); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.StartMove(r.ID, "home-1", move); err != nil {
		t.Fatal(err)
	}
}

func (c *clashRig) turn(t *testing.T, id string, off bool) {
	t.Helper()
	if _, err := c.m.SetDisabled(id, off); err != nil {
		t.Fatal(err)
	}
}

func (c *clashRig) isOff(t *testing.T, when, id string, want bool) {
	t.Helper()
	if r, ok := c.m.Record(id); !ok || r.Disabled != want {
		t.Fatalf("%s %s is off %v (here %v), want %v", when, id, r.Disabled, ok, want)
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
	c.has(t, "after your home's first lease", map[string]string{"mine": "home-1st", "work": "access-work"})
	c.now = c.now.Add(HandoverWait + time.Second)
	c.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane))
	c.has(t, "after the wait for your home's lease", map[string]string{"mine": "home-2nd", "work": "access-work"})

	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, []string{"work"})
	c.has(t, "after a restart while your home cannot make a lease", map[string]string{"mine": "home-2nd", "work": "access-work"})
	c.homeLends(t, 0, nil, leaseOf("work", "home-3rd", jane))
	c.has(t, "after your home's next lease", map[string]string{"mine": "home-3rd", "work": "access-work"})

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
	c.has(t, "after your home stopped lending it", map[string]string{"work": "access-work"})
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
	c.has(t, "after your home's lease", map[string]string{"mine": "home-1st"})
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
	c.has(t, "after your home's lease", map[string]string{"mine": "home-1st", "work": "access-work"})
}

func TestAMovedAccountComesBackUnderItsOwnIDWhenTheHomeLendsItAgain(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.turn(t, "mine", true)
	c.homeLends(t, 0, nil)
	c.has(t, "while your home does not lend it", map[string]string{"work": "access-work"})
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 1, nil, leaseOf("work", "home-other", map[string]string{"email": "ann@example.test"}))
	c.has(t, "after your home lent another user's account of that ID", map[string]string{"work": "access-work"})
	c.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane))
	c.has(t, "after your home lent it again", map[string]string{"mine": "home-2nd", "work": "access-work"})
	c.isOff(t, "after your home lent it again", "mine", true)
	c.homeLends(t, 1, nil, leaseOf("work", "home-other", map[string]string{"email": "ann@example.test"}))
	c.has(t, "another user cannot take the moved account's ID", map[string]string{"work": "access-work"})
	c.homeLends(t, 0, nil)

	c.homeLends(t, 0, nil, leaseOf("mine", "home-joe", joe))
	c.homeLends(t, 1, nil, leaseOf("mine", "home-joe", joe), leaseOf("work", "home-3rd", jane))
	c.has(t, "after your home gave its old ID here to another account", map[string]string{"mine": "home-joe", "work": "access-work"})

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
	if _, err := c.m.HandOver("second", "move-b", "work", &lease); err != nil {
		t.Fatal(err)
	}
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.has(t, "after your home's lease", map[string]string{"mine": "home-1st", "work": "access-work"})
}

func TestTheHomesAccountOfTheMovedOnesIDArrivesOnceTheMovedOneEnds(t *testing.T) {
	c := newClashRig(t, Options{})
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.homeLends(t, 0, nil, leaseOf("work", "home-jane", jane))
	c.homeLends(t, 0, nil, leaseOf("mine", "home-joe", joe))
	c.has(t, "after your home removed work and lent its own mine", map[string]string{"mine": "home-joe", "work": "access-work"})
}

func TestAMoveIntoAnAccountLentHereKeepsItOnWhenEitherWasOn(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ lentOff, movedOff, want bool }{
		"the lent one was turned off as the duplicate":  {lentOff: true},
		"the moved one was turned off as the duplicate": {movedOff: true},
		"both were on":  {},
		"both were off": {lentOff: true, movedOff: true, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newClashRig(t, Options{})
			r.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane), leaseOf("other", "home-joe", joe))
			r.turn(t, "other", true)
			r.turn(t, "work", c.lentOff)
			r.pauses(t, signInOf("mine", "refresh-mine", r.now), "move-a")
			r.turn(t, "mine", c.movedOff)
			lease := lent("mine").Credential
			if here := r.handOver(t, "mine", "move-a", "work", &lease); here != "work" {
				t.Fatalf("the moved account is here as %q, want the lent work", here)
			}
			r.has(t, "after the move", map[string]string{"work": "home-1st", "other": "home-joe"})
			r.isOff(t, "after the move", "work", c.want)
			r.turn(t, "work", !c.want)
			r.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane), leaseOf("other", "home-joe", joe))
			r.isOff(t, "after a later choice here and your home's next lease", "work", !c.want)
			r.isOff(t, "after all of it", "other", true)
		})
	}
}

func deleteFailingRig(t *testing.T) (c *clashRig, failNext func()) {
	t.Helper()
	failed := true
	store, err := Open(deleteFailsOnce{FileBackend: FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}, failed: &failed})
	if err != nil {
		t.Fatal(err)
	}
	c = &clashRig{m: NewManager(store, single{&fakeProvider{}}, Options{}), now: time.Now()}
	t.Cleanup(c.m.Close)
	if err := c.m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	return c, func() { failed = false }
}

func TestAMoveFinishedLateDoesNotUndoAChoiceMadeSince(t *testing.T) {
	c, failNext := deleteFailingRig(t)
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.turn(t, "work", true)
	c.pauses(t, signInOf("mine", "refresh-mine", c.now), "move-a")
	lease := lent("mine").Credential
	failNext()
	if _, err := c.m.HandOver("mine", "move-a", "work", &lease); err == nil {
		t.Fatal("HandOver hid that the device's copy could not be deleted")
	}
	c.isOff(t, "after the first try", "work", false)
	c.turn(t, "work", true)
	c.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane))
	c.handOver(t, "mine", "move-a", "work", &lease)
	c.has(t, "after the second try", map[string]string{"work": "home-2nd"})
	c.isOff(t, "after the second try", "work", true)
}

func TestAMoveFinishedAfterTheLentAccountGotTheHomesIDDoesNotUndoAChoiceMadeSince(t *testing.T) {
	c, failNext := deleteFailingRig(t)
	c.keepOwnWork(t)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.pauses(t, signInOf("other", "refresh-other", c.now), "move-b")
	failNext()
	if _, err := c.m.HandOver("other", "move-b", "work", &lease); err == nil {
		t.Fatal("HandOver hid that the device's copy could not be deleted")
	}
	if err := c.m.Remove("work"); err != nil {
		t.Fatal(err)
	}
	c.turn(t, "mine", true)
	c.homeLends(t, 0, nil, leaseOf("work", "home-2nd", jane))
	c.handOver(t, "other", "move-b", "work", &lease)
	c.has(t, "after the second try", map[string]string{"work": "home-2nd"})
	c.isOff(t, "after the second try", "work", true)
}

func TestAMoveIntoALentAccountWhoseLeaseRanOutBringsItsOwn(t *testing.T) {
	c := newClashRig(t, Options{})
	c.homeLends(t, 0, nil, leaseOf("work", "home-1st", jane))
	c.now = c.now.Add(2 * time.Hour)
	c.pauses(t, signInOf("mine", "refresh-mine", c.now), "move-a")
	lease := lent("mine").Credential
	lease.ExpiresAt = c.now.Add(time.Hour).Unix()
	c.handOver(t, "mine", "move-a", "work", &lease)
	c.has(t, "after the move", map[string]string{"work": "lease-mine"})
}

func TestAMoveSaysWhichIDTheAccountHasHere(t *testing.T) {
	lease := lent("mine").Credential
	c := newClashRig(t, Options{Reserved: func(id string) bool { return id == "set" }})
	c.keepOwnWork(t)
	for id, ids := range map[string][2]string{"one": {"work", "one"}, "two": {"WORK", "two"}, "three": {"set", "three"}, "four": {"free", "free"}} {
		c.pauses(t, ownSignIn(id, "refresh-"+id), "move-"+id)
		if here := c.handOver(t, id, "move-"+id, ids[0], &lease); here != ids[1] {
			t.Errorf("moved to the home as %s, the account is here as %q, want %q", ids[0], here, ids[1])
		}
	}
	if _, err := c.m.StartMove("work", "home-1", "move-b"); err != nil {
		t.Fatal(err)
	}
	if here := c.handOver(t, "work", "move-b", "one", &lease); here != "work" {
		t.Errorf("moved to an ID that another moved account keeps here, the account is here as %q, want work", here)
	}
}

func TestMovingAnActiveAccountOverridesAnEarlierPause(t *testing.T) {
	c := newClashRig(t, Options{})
	work := leaseRecord("work")
	work.Identity = jane
	c.homeLends(t, 0, nil, work)
	c.turn(t, "work", true)
	c.homeLends(t, 0, nil)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.homeLends(t, 0, nil, work)
	c.isOff(t, "after moving the active account here", "work", false)
	c.homeLends(t, 0, nil)
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, nil, work)
	c.isOff(t, "after the home lends the moved account again", "work", false)
}

func TestAMoveOverridesAPauseEvenWhenTheFirstLeaseNeverComes(t *testing.T) {
	c := newClashRig(t, Options{})
	work := leaseRecord("work")
	work.Identity = jane
	c.homeLends(t, 0, nil, work)
	c.turn(t, "work", true)
	c.homeLends(t, 0, nil)
	lease := lent("mine").Credential
	c.moveMineAsWork(t, &lease)
	c.now = c.now.Add(HandoverWait + time.Second)
	c.homeLends(t, 0, nil)
	c.has(t, "after the move stopped waiting for a lease", nil)
	c.m.Close()
	c.start(t, Options{})
	c.homeLends(t, 0, nil, work)
	c.isOff(t, "after the home lends the account for the first time since the move", "work", false)
}

func TestADeviceKeepsItsChoiceWhenItCannotLeaseTheAccountItMoved(t *testing.T) {
	for _, tc := range []struct {
		name               string
		wasOff, off, timed bool
	}{
		{name: "active again", wasOff: true},
		{name: "paused while moving", off: true},
		{name: "new deadline", wasOff: true, off: true, timed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClashRig(t, Options{})
			work := leaseRecord("work")
			work.Identity = jane
			c.homeLends(t, 0, nil, work)
			if tc.wasOff {
				c.turn(t, "work", true)
			}
			c.homeLends(t, 0, nil)
			c.pauses(t, signInOf("work", "refresh-mine", c.now), "move-a")
			choice := Switch{Off: tc.off}
			if tc.timed {
				until := c.now.Add(time.Hour)
				choice.Until = &until
			}
			if tc.off {
				if _, _, err := c.m.UpdateAccount("work", nil, nil, &choice, nil); err != nil {
					t.Fatal(err)
				}
			}
			c.handOver(t, "work", "move-a", "work", nil)
			c.has(t, "before the home's first lease", nil)
			c.m.Close()
			c.start(t, Options{})
			c.has(t, "after restart without a lease", nil)
			c.homeLends(t, 0, nil, work)
			if r, ok := c.m.Record("work"); !ok || !r.Pause().SamePause(choice) {
				t.Fatalf("after the home lent it again: present %v, pause %+v, want %+v", ok, r.Pause(), choice)
			}
		})
	}
}

func TestAMovedAccountKeepsItsPauseWhenTheProviderAddsIdentityFields(t *testing.T) {
	first := map[string]string{"account_id": "workplace"}
	more := map[string]string{"account_id": "WORKPLACE", "email": "jane@example.test"}
	for _, tc := range []struct {
		name          string
		before, after map[string]string
		released      bool
		wantID        string
	}{
		{"keeps its own ID", first, more, false, "mine"},
		{"takes the home's ID", first, more, true, "work"},
		{"no prior identity", nil, more, false, ""},
		{"missing field", more, first, false, ""},
		{"replaced field", first, map[string]string{"name": "Jane", "email": "jane@example.test"}, false, ""},
		{"changed field", first, map[string]string{"account_id": "other", "email": "jane@example.test"}, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newClashRig(t, Options{})
			c.keepOwnWork(t)
			sign := signInOf("mine", "refresh-mine", c.now)
			sign.Identity = tc.before
			c.pauses(t, sign, "move-a")
			lease := lent("mine").Credential
			c.handOver(t, "mine", "move-a", "work", &lease)
			c.homeLends(t, 0, nil, leaseOf("work", "first", tc.before))
			c.turn(t, "mine", true)
			if tc.released {
				if err := c.m.Remove("work"); err != nil {
					t.Fatal(err)
				}
			}
			next := leaseOf("work", "next", tc.after)
			if tc.wantID == "" {
				c.homeLends(t, 1, nil, next)
				c.has(t, "a different account cannot take the moved one's ID", map[string]string{"work": "access-work"})
				return
			}
			c.homeLends(t, 0, nil, next)
			c.isOff(t, "after the provider added an identity field", tc.wantID, true)
			if got, _ := c.m.Record(tc.wantID); got.Identity["email"] != more["email"] || got.Credential.AccessToken != "next" {
				t.Error("the device did not apply the new lease")
			}
		})
	}
}
