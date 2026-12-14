package cred

import (
	"errors"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/protocol"
)

func ownSignIn(id, refresh string) Record {
	return Record{ID: id, Extension: provID, State: StateActive, Account: route.Account{ID: id, Extension: provID},
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-" + id, RefreshToken: refresh,
			ExpiresAt: time.Now().Add(time.Hour).Unix()}}
}

func TestStartMoveStopsRefreshUntilTheMoveFinishes(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	rec, err := m.StartMove("mine", "home-1", "move-a")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Moving == nil || rec.Moving.Home != "home-1" || rec.Moving.Move != "move-a" {
		t.Fatalf("StartMove marked %+v, want moving to home-1 as move-a", rec.Moving)
	}
	if m.Refreshable(rec) {
		t.Fatal("a sign-in mid-move is refreshable; only one copy of its refresh token may be used")
	}
	if err := m.AbortMove("mine", "other-move"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Record("mine"); got.Moving == nil {
		t.Fatal("AbortMove with another move ID cleared the move")
	}
	if err := m.FinishMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("mine"); ok {
		t.Fatal("the device's copy stayed after the home confirmed the move")
	}
}

func TestAbortMoveRestoresRefresh(t *testing.T) {
	p := &fakeProvider{}
	m, _ := emptyManager(t, p, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if err := m.AbortMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	rec, ok := m.Record("mine")
	if !ok || rec.Moving != nil {
		t.Fatalf("after AbortMove: found %v, moving %+v", ok, rec.Moving)
	}
	if !m.Refreshable(rec) {
		t.Fatal("an aborted move left the sign-in unable to refresh")
	}
}

func TestStartMoveRefusesWhatCannotMove(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("missing", "home-1", "move-a"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a missing account: %v, want not found", err)
	}
	if _, err := m.SetDisabled("mine", true); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a turned-off account: %v, want conflict", err)
	}
	if _, err := m.SetDisabled("mine", false); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-b"); !errors.Is(err, ErrConflict) {
		t.Fatalf("a second move of the same account: %v, want conflict", err)
	}
	if rec, err := m.StartMove("mine", "home-1", "move-a"); err != nil || rec.Moving.Move != "move-a" {
		t.Fatalf("repeating the move in progress: %+v, %v", rec.Moving, err)
	}
}

func TestFinishMoveNeedsTheMoveInProgress(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if err := m.FinishMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("mine"); !ok {
		t.Fatal("FinishMove removed an account that was not moving")
	}
}

func TestAcceptMoveTakesTheSignInOnceAndAnswersTheSameAgain(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	id, err := m.AcceptMove("device-1", "move-a", ownSignIn("mine", "refresh-1"))
	if err != nil || id != "mine" {
		t.Fatalf("AcceptMove: %q, %v", id, err)
	}
	again, err := m.AcceptMove("device-1", "move-a", ownSignIn("mine", "refresh-1"))
	if err != nil || again != "mine" {
		t.Fatalf("the same move repeated: %q, %v; want the account it made", again, err)
	}
	if n := len(m.Records()); n != 1 {
		t.Fatalf("records after a repeated move = %d, want 1", n)
	}
	rec, _ := m.Record("mine")
	if rec.Home != "" || rec.MovedFrom == nil || rec.MovedFrom.Device != "device-1" || rec.Credential.RefreshToken != "refresh-1" {
		t.Fatalf("the home's copy: home %q, moved from %+v, refresh %q", rec.Home, rec.MovedFrom, rec.Credential.RefreshToken)
	}
	if !m.Refreshable(rec) {
		t.Fatal("the home does not refresh the sign-in it took")
	}
}

func TestAcceptMoveRefusesAnAccountTheHomeAlreadyHas(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-home")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AcceptMove("device-1", "move-a", ownSignIn("mine", "refresh-device")); !errors.Is(err, ErrConflict) {
		t.Fatalf("the same ID: %v, want conflict", err)
	}
	if _, err := m.AcceptMove("device-1", "move-b", ownSignIn("other", "refresh-home")); !errors.Is(err, ErrConflict) {
		t.Fatalf("the same refresh token under another ID: %v, want conflict (two copies of one token break it)", err)
	}
	if n := len(m.Records()); n != 1 {
		t.Fatalf("records = %d, want the home's one account", n)
	}
}

func TestAcceptMoveRefusesAnInvalidAccount(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	bad := ownSignIn("bad id!", "refresh-1")
	if _, err := m.AcceptMove("device-1", "move-a", bad); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an invalid ID: %v, want invalid", err)
	}
}
