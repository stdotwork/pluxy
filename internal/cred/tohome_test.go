package cred

import (
	"errors"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
)

func deviceManager(t *testing.T) (*Manager, *immediateLoginProvider) {
	t.Helper()
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", jane)}
	m := loginManager(t, p)
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	return m, p
}

func TestANewSignInOnADeviceIsMarkedForItsHome(t *testing.T) {
	m, p := deviceManager(t)
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}}); v.State != LoginDone || !v.ToHome {
		t.Fatalf("the sign-in ended %+v, want done and going to the home", v)
	}
	p.grant = grantLabelled("joe@example.test", map[string]string{"email": "joe@example.test"})
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "kept"}, OnlyHere: true}); v.State != LoginDone || v.ToHome {
		t.Fatalf("a sign-in kept here ended %+v, want done and staying", v)
	}
	if got := m.ToHome(); len(got) != 1 || got[0].ID != "mine" || got[0].ToHome != "home-1" {
		t.Fatalf("going to the home: %+v, want only mine", got)
	}
}

func TestASignInWithoutAHomeIsNotMarked(t *testing.T) {
	m := loginManager(t, &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", jane)})
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}}); v.State != LoginDone || v.ToHome {
		t.Fatalf("the sign-in ended %+v, want done with no home named", v)
	}
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	if got := m.ToHome(); len(got) != 0 {
		t.Fatalf("linking sent %+v to the home, want nothing without the person saying so", got)
	}
}

func TestLeavingTheHomeKeepsAnAccountThatHadNotGoneYet(t *testing.T) {
	for _, next := range []string{"", "home-2"} {
		m, _ := deviceManager(t)
		runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
		if err := m.SetLeaseHome(next); err != nil {
			t.Fatal(err)
		}
		if r, ok := m.Record("mine"); !ok || r.ToHome != "" || !m.Refreshable(r) {
			t.Fatalf("after the home changed to %q: %+v; want the account kept and renewed here, going nowhere", next, r)
		}
	}
}

func TestKeepingAnAccountHereIsRefusedOnceTheHomeMayHaveIt(t *testing.T) {
	m, _ := deviceManager(t)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
	if r, err := m.SetOnlyHere("mine", true); err != nil || r.ToHome != "" {
		t.Fatalf("keeping it before it moved: %+v, %v", r, err)
	}
	if r, err := m.SetOnlyHere("mine", false); err != nil || r.ToHome != "home-1" {
		t.Fatalf("sending it to the home: %+v, %v", r, err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetOnlyHere("mine", true); !errors.Is(err, ErrConflict) {
		t.Fatalf("keeping it while it moves: %v, want a conflict", err)
	}
	if r, _ := m.Record("mine"); r.Moving == nil || r.ToHome != "home-1" {
		t.Fatalf("the refusal changed the account: %+v", r)
	}
}

func TestANewSignInToAnAccountOnItsWayStillGoesToTheHome(t *testing.T) {
	m, _ := deviceManager(t)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, Reauth: true}); v.State != LoginDone || v.MoveCancelled {
		t.Fatalf("the new sign-in ended %+v, want done and nothing said about a cancelled move", v)
	}
	if got := m.ToHome(); len(got) != 1 || got[0].Moving != nil {
		t.Fatalf("going to the home: %+v, want mine, to be sent with its new sign-in", got)
	}
}
