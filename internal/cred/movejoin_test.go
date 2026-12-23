package cred

import (
	"errors"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/route"
)

var jane = map[string]string{"email": "jane@example.test"}

func signInOf(id, refresh string, issued time.Time) Record {
	r := ownSignIn(id, refresh)
	r.Identity, r.IssuedAt = jane, issued
	return r
}

func homeWithJane(t *testing.T) *Manager {
	t.Helper()
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(signInOf("work", "refresh-home", time.Time{})); err != nil {
		t.Fatal(err)
	}
	return m
}

func change(t *testing.T, m *Manager, id string, f func(*Record)) {
	t.Helper()
	r, _ := m.Record(id)
	if _, err := m.store.Update(id, r.Registration, r.Version, f); err != nil {
		t.Fatal(err)
	}
}

func TestAMoveOfAnAccountTheHomeHasKeepsTheNewerSignIn(t *testing.T) {
	for name, c := range map[string]struct {
		state  string
		issued time.Duration
		want   string
	}{
		"the device signed in after the home":                {StateActive, time.Hour, "refresh-device"},
		"the home's was renewed since":                       {StateActive, -time.Hour, "refresh-home"},
		"the home's needs a new sign-in, whatever their age": {StateReauth, -time.Hour, "refresh-device"},
		"the home's is on hold":                              {StateHeld, -time.Hour, "refresh-device"},
	} {
		t.Run(name, func(t *testing.T) {
			m := homeWithJane(t)
			change(t, m, "work", func(r *Record) { r.State = c.state })
			moved := signInOf("mine", "refresh-device", time.Now().Add(c.issued))
			for range 2 {
				if id, err := m.AcceptMove("device-1", "move-a", moved); err != nil || id != "work" {
					t.Fatalf("AcceptMove = %q, %v; want the home's own work", id, err)
				}
			}
			rec, _ := m.Record("work")
			if len(m.Records()) != 1 || rec.Credential.RefreshToken != c.want || !m.Refreshable(rec) || !rec.Usable() {
				t.Fatalf("%d accounts, work holds %q, usable %v; want one, usable with %q", len(m.Records()), rec.Credential.RefreshToken, rec.Usable(), c.want)
			}
		})
	}
}

func TestAMoveJoinedToAnAccountIsNotTakenAgainAfterThatAccountIsRemoved(t *testing.T) {
	m := homeWithJane(t)
	first, second := signInOf("mine", "refresh-1", time.Now().Add(-time.Hour)), signInOf("mine", "refresh-2", time.Now().Add(-time.Hour))
	if _, err := m.AcceptMove("device-1", "move-a", first); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AcceptMove("device-2", "move-b", second); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("work"); err != nil {
		t.Fatal(err)
	}
	for device, move := range map[string]string{"device-1": "move-a", "device-2": "move-b"} {
		if id, err := m.AcceptMove(device, move, first); err != nil || id != "work" {
			t.Fatalf("%s's move sent again = %q, %v; want the answer it had", device, id, err)
		}
	}
	if n := len(m.Records()); n != 0 {
		t.Fatalf("a move sent again brought back %d accounts, want none", n)
	}
}

func TestAMoveOfAnAccountTheHomeHasIsRefusedWhenItCannotEndAsThatOne(t *testing.T) {
	t.Run("the device's pluxy knows only its own ID", func(t *testing.T) {
		m := homeWithJane(t)
		if _, err := m.AcceptMove("device-1", "move-a", signInOf("mine", "refresh-device", time.Time{})); !errors.Is(err, ErrConflict) {
			t.Fatalf("AcceptMove = %v, want a conflict", err)
		}
	})
	t.Run("the home's is turned off", func(t *testing.T) {
		m := homeWithJane(t)
		if _, err := m.SetDisabled("work", true); err != nil {
			t.Fatal(err)
		}
		if _, err := m.AcceptMove("device-1", "move-a", signInOf("mine", "refresh-device", time.Now())); !errors.Is(err, ErrConflict) {
			t.Fatalf("AcceptMove = %v, want a conflict", err)
		}
		if rec, _ := m.Record("work"); rec.Credential.RefreshToken != "refresh-home" || !rec.Disabled {
			t.Fatalf("the refused move changed the home's account: %+v", rec)
		}
	})
}

func TestAnAccountHandedOverUnderAnotherIDGoesOnceTheHomesArrives(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	lease := lent("mine").Credential
	if err := m.HandOver("mine", "move-a", "work", &lease); err != nil {
		t.Fatal(err)
	}
	if errs := m.SetLeased("home-1", nil, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	if _, ok := m.Record("mine"); !ok {
		t.Fatal("the account went before the home lent its own")
	}
	if errs := m.SetLeased("home-1", []Record{lent("work")}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}
	if recs := m.Records(); len(recs) != 1 || recs[0].ID != "work" {
		t.Fatalf("the device has %+v, want only the home's work", recs)
	}
}

func TestSigningInToAnAccountTheHomeLendsAddsNoSecondOne(t *testing.T) {
	p := &immediateLoginProvider{fakeProvider: &fakeProvider{}, grant: grantLabelled("jane@example.test", jane)}
	m := loginManager(t, p)
	now := time.Now()
	m.now = func() time.Time { return now }
	if err := m.SetLeaseHome("home-1"); err != nil {
		t.Fatal(err)
	}
	lease := lent("work")
	lease.Identity, lease.Credential.ExpiresAt = jane, now.Add(time.Hour).Unix()
	if errs := m.SetLeased("home-1", []Record{lease}, nil); len(errs) != 0 {
		t.Fatal(errs)
	}

	v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}})
	if v.Error == nil || v.Error.Code != CodeSameAccount || v.SameAs != "" {
		t.Fatalf("a sign-in to an account the home lends ended %+v; want same_account and nothing to update here", v)
	}
	if n := len(m.Records()); n != 1 {
		t.Fatalf("there are %d accounts, want only the home's", n)
	}

	now = now.Add(2 * time.Hour)
	if v := runLoginTo(t, m, LoginRequest{Account: route.Account{ID: "mine"}}); v.State != LoginDone {
		t.Fatalf("a sign-in while the home's token has run out ended %+v, want done, so this device can work", v)
	}
}
