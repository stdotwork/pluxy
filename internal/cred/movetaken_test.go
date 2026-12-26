package cred

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func managerIn(t *testing.T, b Backend) *Manager {
	t.Helper()
	store, err := Open(b)
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store, single{&fakeProvider{}}, Options{})
	t.Cleanup(m.Close)
	return m
}

func resend(t *testing.T, m *Manager, want string) {
	t.Helper()
	id, err := m.AcceptMove("device-1", "move-a", ownSignIn("mine", "refresh-1"))
	if err != nil || id != want {
		t.Fatalf("the move sent again: %q, %v; want the answer %q", id, err, want)
	}
}

func TestAMoveWhoseAccountWasRemovedIsAnsweredAgainAndAddsNothing(t *testing.T) {
	m, dir := emptyManager(t, &fakeProvider{}, Options{})
	resend(t, m, "mine")
	if err := m.Remove("mine"); err != nil {
		t.Fatal(err)
	}
	resend(t, m, "mine")
	if n := len(m.Records()); n != 0 {
		t.Fatalf("records after the removed account's move was sent again = %d, want 0: the account the person removed came back", n)
	}
	if id, err := m.AcceptMove("device-1", "move-b", ownSignIn("mine", "refresh-1")); err != nil || id != "mine" {
		t.Fatalf("a new move of the same account: %q, %v; want it taken", id, err)
	}
	if n := len(m.Records()); n != 1 {
		t.Fatalf("records after a new move = %d, want 1", n)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(filepath.Join(dir, movesName))
		if err != nil {
			t.Fatal(err)
		}
		if mode := fi.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s has mode %o, want 600", movesName, mode)
		}
	}
}

func TestTheRecordOfARemovedMovedAccountOutlivesARestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, FileBackend{Dir: dir})
	resend(t, m, "mine")
	m.Close()

	m = managerIn(t, FileBackend{Dir: dir})
	resend(t, m, "mine")
	if n := len(m.Records()); n != 1 {
		t.Fatalf("records after a restart between taking the move and answering it = %d, want 1", n)
	}
	if err := m.Remove("mine"); err != nil {
		t.Fatal(err)
	}
	m.Close()

	m = managerIn(t, FileBackend{Dir: dir})
	resend(t, m, "mine")
	if n := len(m.Records()); n != 0 {
		t.Fatalf("records after a restart and the removed account's move sent again = %d, want 0", n)
	}
}

type stopsBeforeDelete struct{ FileBackend }

func (stopsBeforeDelete) Delete(string) error { return errors.New("stopped") }

type cannotKeepMoves struct{ FileBackend }

func (cannotKeepMoves) SaveMoves([]TakenMove) error { return errors.New("disk full") }

func TestAStopBetweenKeepingTheMoveAndRemovingTheAccountLosesNeither(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, stopsBeforeDelete{FileBackend{Dir: dir}})
	resend(t, m, "mine")
	if err := m.Remove("mine"); err == nil {
		t.Fatal("Remove succeeded with a backend that stops before deleting")
	}
	m.Close()

	m = managerIn(t, FileBackend{Dir: dir})
	moves, err := FileBackend{Dir: dir}.LoadMoves()
	if err != nil || len(moves) != 1 || moves[0] != (TakenMove{Device: "device-1", Move: "move-a", Account: "mine", At: moves[0].At}) || moves[0].At.IsZero() {
		t.Fatalf("moves kept before the stop: %+v, %v", moves, err)
	}
	resend(t, m, "mine")
	if n := len(m.Records()); n != 1 {
		t.Fatalf("records = %d, want the one account still on disk", n)
	}
	if err := m.Remove("mine"); err != nil {
		t.Fatal(err)
	}
	if moves, err := (FileBackend{Dir: dir}).LoadMoves(); err != nil || len(moves) != 1 {
		t.Fatalf("moves after removing the account again: %+v, %v; want the one record", moves, err)
	}
	resend(t, m, "mine")
	if n := len(m.Records()); n != 0 {
		t.Fatalf("records = %d, want 0", n)
	}
}

func TestAMovedAccountIsNotRemovedWhenItsMoveCannotBeKept(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, cannotKeepMoves{FileBackend{Dir: dir}})
	resend(t, m, "mine")
	if err := m.Remove("mine"); err == nil {
		t.Fatal("Remove succeeded although the record of its move could not be saved")
	}
	if _, ok := m.Record("mine"); !ok {
		t.Fatal("the account went although the record of its move could not be saved")
	}
	if _, err := os.Stat(filepath.Join(dir, "mine.json")); err != nil {
		t.Fatalf("the account's file: %v; want it kept", err)
	}
	if _, err := m.Create(ownSignIn("own", "refresh-own")); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("own"); err != nil {
		t.Fatalf("removing an account no device moved here: %v", err)
	}
}

func TestAnUnreadableRecordOfMovesStopsMovesAndRemovingMovedAccounts(t *testing.T) {
	m, dir := emptyManager(t, &fakeProvider{}, Options{})
	resend(t, m, "mine")
	if _, err := m.Create(ownSignIn("own", "refresh-own")); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if err := os.WriteFile(filepath.Join(dir, movesName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	m = managerIn(t, FileBackend{Dir: dir})
	resend(t, m, "mine")
	_, err := m.AcceptMove("device-1", "move-b", ownSignIn("other", "refresh-2"))
	if err == nil || errors.Is(err, ErrConflict) || errors.Is(err, ErrInvalid) {
		t.Fatalf("a new move while the record of moves cannot be read: %v; want an error the device keeps the move pending on", err)
	}
	if err := m.Remove("mine"); err == nil {
		t.Fatal("removed a moved account while the record of moves cannot be read")
	}
	if err := m.Remove("own"); err != nil {
		t.Fatalf("removing an account no device moved here: %v", err)
	}

	if err := os.Remove(filepath.Join(dir, movesName)); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove("mine"); err != nil {
		t.Fatalf("removing the moved account once the record of moves was removed: %v", err)
	}
	resend(t, m, "mine")
	if n := len(m.Records()); n != 0 {
		t.Fatalf("records = %d, want 0: the account came back after the record of moves was fixed", n)
	}
	if id, err := m.AcceptMove("device-1", "move-b", ownSignIn("other", "refresh-2")); err != nil || id != "other" {
		t.Fatalf("a new move once the record of moves was removed: %q, %v; want it taken", id, err)
	}
}

func TestTheRecordOfMovesKeepsTheNewest(t *testing.T) {
	t.Parallel()
	b := &memoryBackend{files: map[string][]byte{}}
	m := managerIn(t, b)
	for i := range maxTakenMoves + 1 {
		id := fmt.Sprintf("acct-%d", i)
		if _, err := m.AcceptMove("device-1", "move-"+id, ownSignIn(id, "refresh-"+id)); err != nil {
			t.Fatal(err)
		}
		if err := m.Remove(id); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(b.moves); n != maxTakenMoves {
		t.Fatalf("moves kept = %d, want %d", n, maxTakenMoves)
	}
	if _, ok, _ := m.MovedHere("device-1", "move-acct-0"); ok {
		t.Fatal("the oldest record is still kept")
	}
	last := fmt.Sprintf("acct-%d", maxTakenMoves)
	if id, ok, err := m.MovedHere("device-1", "move-"+last); !ok || err != nil || id != last {
		t.Fatalf("the newest record: %q, %v, %v", id, ok, err)
	}
}

type cannotSaveB struct{ FileBackend }

func (b cannotSaveB) Save(r Record) error {
	if r.ID == "b" {
		return errors.New("disk full")
	}
	return b.FileBackend.Save(r)
}

func failedTakeOver(t *testing.T, m *Manager) {
	t.Helper()
	p, err := m.PlanTakeOver([]Record{backupOf(ownSignIn("a", "refresh-a"), "move-a"), ownSignIn("b", "refresh-b")}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.TakeOver(p); err == nil {
		t.Fatal("the take-over succeeded although the second account could not be saved")
	}
	if n := len(m.Records()); n != 0 {
		t.Fatalf("records after the failed take-over = %d, want 0: it did not undo", n)
	}
}

func TestAFailedTakeOverUndoesWithoutRecordingTheMovesOfItsAccounts(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, cannotSaveB{FileBackend{Dir: dir}})
	failedTakeOver(t, m)
	if moves, err := (FileBackend{Dir: dir}).LoadMoves(); err != nil || len(moves) != 0 {
		t.Fatalf("moves kept after the undo: %+v, %v; want none, as nobody removed those accounts", moves, err)
	}
	if _, err := os.Stat(filepath.Join(dir, movesName)); !os.IsNotExist(err) {
		t.Fatalf("%s after the undo: %v; want none", movesName, err)
	}
}

func TestAFailedTakeOverUndoesWhileTheRecordOfMovesCannotBeRead(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, movesName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m := managerIn(t, cannotSaveB{FileBackend{Dir: dir}})
	failedTakeOver(t, m)
	if _, err := os.Stat(filepath.Join(dir, "a.json")); !os.IsNotExist(err) {
		t.Fatalf("a's file after the undo: %v; want none", err)
	}
}

func TestFinishingAMoveDeletesTheDevicesCopyWithoutTheRecordOfMoves(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, FileBackend{Dir: dir})
	if _, err := m.Create(backupOf(ownSignIn("mine", "refresh-1"), "move-old")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	m.Close()
	if err := os.WriteFile(filepath.Join(dir, movesName), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m = managerIn(t, FileBackend{Dir: dir})
	if err := m.FinishMove("mine", "move-a"); err != nil {
		t.Fatalf("FinishMove while the record of moves cannot be read: %v; want the device's copy deleted", err)
	}
	if _, ok := m.Record("mine"); ok {
		t.Fatal("the device's copy is still there")
	}
	if raw, err := os.ReadFile(filepath.Join(dir, movesName)); err != nil || string(raw) != "{not json" {
		t.Fatalf("%s after FinishMove: %q, %v; want it untouched", movesName, raw, err)
	}
}

func TestFinishingAMoveRecordsNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "credentials")
	m := managerIn(t, FileBackend{Dir: dir})
	if _, err := m.Create(backupOf(ownSignIn("mine", "refresh-1"), "move-old")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.StartMove("mine", "home-1", "move-a"); err != nil {
		t.Fatal(err)
	}
	if err := m.FinishMove("mine", "move-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, movesName)); !os.IsNotExist(err) {
		t.Fatalf("%s after FinishMove: %v; want none", movesName, err)
	}
}
