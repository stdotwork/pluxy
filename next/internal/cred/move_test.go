package cred

import (
	"errors"
	"path/filepath"
	"strings"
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

type savingBackend struct {
	FileBackend
	onSave func(Record)
}

func (b savingBackend) Save(r Record) error {
	if b.onSave != nil {
		b.onSave(r)
	}
	return b.FileBackend.Save(r)
}

func TestNoRenewalStartsBetweenStartMoveCheckingAndMarkingTheMove(t *testing.T) {
	var m *Manager
	slipped := false
	b := savingBackend{FileBackend: FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}}
	b.onSave = func(r Record) {
		if r.Moving == nil || m == nil {
			return
		}
		if m.mu.TryLock() {
			slipped = true
			m.mu.Unlock()
		}
	}
	store, err := Open(b)
	if err != nil {
		t.Fatal(err)
	}
	m = NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if slipped {
		t.Fatal("a renewal could register while StartMove wrote the move: its new credential would be thrown away as stale")
	}
}

func TestStartMoveRefusesASignInWithARenewalUnderWay(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	rec, err := m.Create(ownSignIn("mine", "refresh-1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.store.SetRenewing(rec.ID, rec.Registration, rec.Version, &Renewing{Since: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "try again") {
		t.Fatalf("a sign-in noted as renewing: %v, want a conflict that says try again", err)
	}
	if got, _ := m.Record("mine"); got.Moving != nil {
		t.Fatal("the refused move marked the account as moving")
	}
}

func backupOf(r Record, move string) Record {
	r.MovedFrom = &MovedFrom{Device: "device-1", Move: move}
	return r
}

func TestATakeOverReplacesTheCopyOfItsOwnPendingMove(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PlanTakeOver([]Record{backupOf(ownSignIn("mine", "refresh-2"), "move-b")}, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("a backup copy from another move: %v, want conflict", err)
	}
	p, err := m.PlanTakeOver([]Record{backupOf(ownSignIn("mine", "refresh-2"), "move-a")}, false)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := m.TakeOver(p)
	if err != nil || len(ids) != 1 || ids[0] != "mine" {
		t.Fatalf("TakeOver: %v, %v", ids, err)
	}
	rec, _ := m.Record("mine")
	if rec.Moving != nil || rec.Credential.RefreshToken != "refresh-2" || !m.Refreshable(rec) {
		t.Fatalf("after the take-over: moving %+v, refresh %q, refreshable %v; want the backup's copy, refreshed here",
			rec.Moving, rec.Credential.RefreshToken, m.Refreshable(rec))
	}
	if n := len(m.Records()); n != 1 {
		t.Fatalf("records = %d, want 1", n)
	}
}

func TestATakeOverRetriedSkipsWhatItAlreadyTook(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	backup := []Record{ownSignIn("work", "refresh-w"), ownSignIn("play", "refresh-p")}
	if _, err := m.Create(backup[0]); err != nil {
		t.Fatal(err)
	}
	p, err := m.PlanTakeOver(backup, false)
	if err != nil {
		t.Fatalf("a retry after taking work: %v", err)
	}
	ids, err := m.TakeOver(p)
	if err != nil || strings.Join(ids, ",") != "work,play" {
		t.Fatalf("TakeOver: %v, %v; want both listed", ids, err)
	}
	if n := len(m.Records()); n != 2 {
		t.Fatalf("records = %d, want 2", n)
	}
	changed := ownSignIn("work", "refresh-other")
	if _, err := m.PlanTakeOver([]Record{changed}, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("an own account with another credential: %v, want conflict", err)
	}
}

func TestATakeOverPlanRefusesBeforeChangingAnything(t *testing.T) {
	m, _ := linkedManager(t, "home-1", &fakeProvider{}, Options{})
	if _, err := m.PutLeased("home-1", leaseRecord("lent")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PlanTakeOver([]Record{ownSignIn("a", "r1"), ownSignIn("A", "r2")}, true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("one ID twice: %v, want invalid", err)
	}
	if _, err := m.PlanTakeOver([]Record{ownSignIn("mine", "other")}, true); !errors.Is(err, ErrConflict) {
		t.Fatalf("an own account's ID: %v, want conflict", err)
	}
	if _, err := m.PlanTakeOver([]Record{ownSignIn("lent", "r1")}, false); !errors.Is(err, ErrConflict) {
		t.Fatalf("a lent account's ID while staying linked: %v, want conflict", err)
	}
	if _, err := m.PlanTakeOver([]Record{ownSignIn("lent", "r1")}, true); err != nil {
		t.Fatalf("a lent account's ID when unlinking first: %v; unlinking removes it", err)
	}
	if n := len(m.Records()); n != 2 {
		t.Fatalf("records = %d after only plans, want 2", n)
	}
}

type deleteFailsOnce struct {
	FileBackend
	failed *bool
}

func (b deleteFailsOnce) Delete(id string) error {
	if !*b.failed {
		*b.failed = true
		return errors.New("disk full")
	}
	return b.FileBackend.Delete(id)
}

func TestAFinishMoveThatFailsKeepsTheCopyPausedForTheNextConnect(t *testing.T) {
	failed := false
	store, err := Open(deleteFailsOnce{FileBackend: FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")}, failed: &failed})
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if err := m.FinishMove("mine", "move-a"); err == nil {
		t.Fatal("FinishMove hid the failed delete")
	}
	pending := m.Moving()
	if len(pending) != 1 || pending[0].ID != "mine" || m.Refreshable(pending[0]) {
		t.Fatalf("after the failed delete: moving %v; want mine still paused, for the next connect to finish", pending)
	}
	if err := m.FinishMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("mine"); ok {
		t.Fatal("the next FinishMove left the device's copy")
	}
}

func TestACredentialPutOnAMovingSignInCancelsTheMove(t *testing.T) {
	m, _ := emptyManager(t, &fakeProvider{}, Options{})
	if _, err := m.Create(ownSignIn("mine", "refresh-1")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetDisabled("mine", true); err != nil {
		t.Fatal(err)
	}
	fresh := ownSignIn("mine", "refresh-new").Credential
	rec, err := m.Adopt("mine", fresh)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Moving != nil || rec.Credential.RefreshToken != "refresh-new" {
		t.Fatalf("after Adopt: moving %+v, refresh %q; want the new credential and no move", rec.Moving, rec.Credential.RefreshToken)
	}
	if err := m.FinishMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Record("mine"); !ok {
		t.Fatal("the home's confirmation of the cancelled move deleted the new credential")
	}
}
