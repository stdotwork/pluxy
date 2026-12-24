package cred

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/sdk/protocol"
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

func TestAnAccountGoesHomeByItselfOnlyWhileItIsMarkedForThatHome(t *testing.T) {
	for name, change := range map[string]func(*Manager) error{
		"kept here since":        func(m *Manager) error { _, err := m.SetOnlyHere("mine", true); return err },
		"linked to another home": func(m *Manager) error { return m.SetLeaseHome("home-2") },
		"marked for the other home": func(m *Manager) error {
			return errors.Join(m.SetLeaseHome("home-2"), second(m.SetOnlyHere("mine", false)))
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := deviceManager(t)
			runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
			if err := change(m); err != nil {
				t.Fatal(err)
			}
			if _, err := m.StartHomeBound("mine", "home-1", "move-a"); !errors.Is(err, ErrMoveEnded) || !errors.Is(err, ErrConflict) {
				t.Fatalf("StartHomeBound = %v, want that the account no longer goes to home-1", err)
			}
			if r, _ := m.Record("mine"); r.Moving != nil || !m.Refreshable(r) {
				t.Fatalf("the account is %+v, want it kept and renewed here", r)
			}
		})
	}
	m, _ := deviceManager(t)
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
	if r, err := m.StartHomeBound("mine", "home-1", "move-a"); err != nil || r.Moving == nil {
		t.Fatalf("StartHomeBound while it is marked = %+v, %v; want it moving", r, err)
	}
}

func second[T any](_ T, err error) error { return err }

func TestASignInAgainKeptHereNoLongerGoesHome(t *testing.T) {
	for name, moving := range map[string]bool{"waiting to go": false, "on its way": true} {
		t.Run(name, func(t *testing.T) {
			m, _ := deviceManager(t)
			runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
			if moving {
				if _, err := m.StartHomeBound("mine", "home-1", "move-a"); err != nil {
					t.Fatal(err)
				}
			}
			v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, Reauth: true, OnlyHere: true})
			if v.State != LoginDone || v.ToHome || v.MoveCancelled != moving {
				t.Fatalf("the sign-in ended %+v; want done, staying here, and its move cancelled %v", v, moving)
			}
			if r, _ := m.Record("mine"); r.ToHome != "" || r.Moving != nil {
				t.Fatalf("the account is %+v, want it kept here", r)
			}
		})
	}
}

func signInOver(t *testing.T, m *Manager) {
	t.Helper()
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, Reauth: true}); v.State != LoginDone {
		t.Fatalf("signing in again ended %+v", v)
	}
}

func replaceMine(t *testing.T, m *Manager) {
	t.Helper()
	if err := m.Remove("mine"); err != nil {
		t.Fatal(err)
	}
	runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, OnlyHere: true})
}

func TestAChoiceHoldsOnlyForTheSignInAndTheHomeItWasMadeFor(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Manager){
		"signed in again":         signInOver,
		"removed and added again": replaceMine,
		"linked to another home": func(t *testing.T, m *Manager) {
			if err := m.SetLeaseHome("home-2"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := deviceManager(t)
			runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, OnlyHere: true})
			chosen, _ := m.Record("mine")
			change(t, m)
			if _, err := m.SetOnlyHereIf("mine", false, chosen.SignInID(), "home-1"); !errors.Is(err, ErrChanged) {
				t.Errorf("SetOnlyHereIf = %v, want ErrChanged", err)
			}
			if r, _ := m.Record("mine"); r.ToHome != "" {
				t.Errorf("the account now there goes to %s, want it left alone", r.ToHome)
			}
		})
	}
}

func TestAChoiceIsCheckedAgainWhenTheAccountChangesBeforeTheWrite(t *testing.T) {
	for name, change := range map[string]func(*testing.T, *Manager){"signed in again": signInOver, "removed and added again": replaceMine} {
		t.Run(name, func(t *testing.T) {
			m, _ := deviceManager(t)
			runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, OnlyHere: true})
			chosen, _ := m.Record("mine")
			checks := 0
			_, err := m.setToHome("mine", "home-1", true, func(r Record) error {
				checks++
				if r.SignInID() != chosen.SignInID() {
					return ErrChanged
				}
				change(t, m)
				return nil
			})
			if r, _ := m.Record("mine"); !errors.Is(err, ErrChanged) || checks != 2 || r.ToHome != "" {
				t.Errorf("after %d checks: %v, and the account goes to %q; want a second check that refuses it", checks, err, r.ToHome)
			}
		})
	}
}

func TestAChoiceEndsWhenAnotherSignInMayHaveTakenTheAccount(t *testing.T) {
	for name, tc := range map[string]struct {
		first, second *protocol.Grant
		goes          bool
	}{
		"the same identity":       {grantLabelled("jane@example.test", jane), grantLabelled("jane@example.test", jane), true},
		"the same label":          {grantLabelled("jane@example.test", nil), grantLabelled("jane@example.test", nil), true},
		"nothing says who it is":  {grantLabelled("", nil), grantLabelled("", nil), false},
		"the new one says no one": {grantLabelled("jane@example.test", nil), grantLabelled("", nil), false},
	} {
		t.Run(name, func(t *testing.T) {
			m, p := deviceManager(t)
			p.grant = tc.first
			runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}, OnlyHere: true})
			chosen, _ := m.Record("mine")
			if r, err := m.SetOnlyHereIf("mine", false, chosen.SignInID(), "home-1"); err != nil || r.ToHome != "home-1" {
				t.Fatalf("choosing it: %+v, %v", r, err)
			}
			p.grant = tc.second
			signInOver(t, m)
			_, err := m.StartHomeBound("mine", "home-1", "move-a")
			if goes := err == nil; goes != tc.goes {
				t.Errorf("after the new sign-in it goes to the home: %v (%v), want %v", goes, err, tc.goes)
			}
		})
	}
}

func TestWhatTellsAnAccountApartOutlivesARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	store, err := openStore(t, FileBackend{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	store.now = func() time.Time {
		return time.Date(2026, 12, 24, 15, 12, 27, 331663551, time.FixedZone("here", 11*3600))
	}
	made, err := store.Create(ownSignIn("mine", "refresh-1"))
	if err != nil {
		t.Fatal(err)
	}
	next, err := store.Update("mine", made.Registration, made.Version, func(r *Record) { r.newSignIn(false) })
	if err != nil || next.SignInID() == made.SignInID() {
		t.Fatalf("a new sign-in: %v, told apart %v", err, next.SignInID() != made.SignInID())
	}
	store.Close()
	if store, err = openStore(t, FileBackend{Dir: dir}); err != nil {
		t.Fatal(err)
	}
	kept, _ := store.Get("mine")
	if !kept.CreatedAt.Equal(made.CreatedAt) || kept.CreatedAt.Nanosecond() != 331663551 || kept.SignInID() != next.SignInID() {
		t.Errorf("after a restart the account was made at %s with sign-in %s, want %s and %s", kept.CreatedAt.Format(time.RFC3339Nano), kept.SignInID(), made.CreatedAt.Format(time.RFC3339Nano), next.SignInID())
	}
}

func TestASignInHeldHereGoesHomeOnlyWhenLetGoAndNobodyKeptIt(t *testing.T) {
	keep := func(m *Manager) error { return second(m.SetOnlyHere("mine", true)) }
	for name, c := range map[string]struct {
		meanwhile func(*testing.T, *Manager) error
		home      string
	}{
		"nothing happened":        {func(*testing.T, *Manager) error { return nil }, "home-1"},
		"signed in again":         {func(t *testing.T, m *Manager) error { return signInHeld(t, m, LoginRequest{Reauth: true}) }, "home-1"},
		"sent home by the person": {func(_ *testing.T, m *Manager) error { return second(m.SetOnlyHere("mine", false)) }, "home-1"},
		"kept by the person":      {func(_ *testing.T, m *Manager) error { return keep(m) }, ""},
		"signed in again to keep": {func(t *testing.T, m *Manager) error {
			return signInHeld(t, m, LoginRequest{Reauth: true, OnlyHere: true})
		}, ""},
		"the setup failed":       {func(_ *testing.T, m *Manager) error { m.DropHolds(); return nil }, ""},
		"linked to another home": {func(_ *testing.T, m *Manager) error { return m.SetLeaseHome("home-2") }, ""},
		"unlinked":               {func(_ *testing.T, m *Manager) error { return m.SetLeaseHome("") }, ""},
		"removed and added to keep": {func(t *testing.T, m *Manager) error {
			return errors.Join(m.Remove("mine"), signInHeld(t, m, LoginRequest{OnlyHere: true}))
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := deviceManager(t)
			if err := signInHeld(t, m, LoginRequest{HoldHere: true}); err != nil {
				t.Fatal(err)
			}
			if got := m.ToHome(); len(got) != 0 {
				t.Fatalf("a held sign-in goes to the home already: %+v", got)
			}
			if err := c.meanwhile(t, m); err != nil {
				t.Fatal(err)
			}
			if err := m.LetGo("mine"); err != nil {
				t.Fatal(err)
			}
			if r, ok := m.Record("mine"); !ok || r.ToHome != c.home {
				t.Fatalf("let go, the account goes to home %q, want %q", r.ToHome, c.home)
			}
		})
	}
}

func signInHeld(t *testing.T, m *Manager, req LoginRequest) error {
	t.Helper()
	req.Account.ID = "mine"
	if v := runLoginTo(t, m, req); v.State != LoginDone {
		return v.Error
	}
	return nil
}
