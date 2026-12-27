package selfupdate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func outsideAContainer(t *testing.T) {
	t.Helper()
	markers := containerMarkers
	t.Cleanup(func() { containerMarkers = markers })
	containerMarkers = nil
	for _, name := range containerEnv {
		t.Setenv(name, "")
	}
}

func installedUpdate(t *testing.T) installed {
	t.Helper()
	outsideAContainer(t)
	s := newSite(t)
	s.publish(t, "1.1.0", tarGz(t, releaseEntries("1.1.0")))
	in := installerInstall(t, "1.0.0")
	c := s.client()
	rel, err := c.Release(context.Background(), "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Install(context.Background(), find(t, in.link, "1.0.0"), rel); err != nil {
		t.Fatal(err)
	}
	return in
}

func pendingOf(t *testing.T, dir string) (pending, bool) {
	t.Helper()
	p, ok, err := readPending(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p, ok
}

func runs(t *testing.T, program string) string {
	t.Helper()
	v, err := ProgramVersion(context.Background(), program)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestAnUpdateStaysPendingUntilItsFirstStartConfirmsIt(t *testing.T) {
	in := installedUpdate(t)
	ctx := context.Background()
	if p, ok := pendingOf(t, in.dir); !ok || p.From != "1.0.0" || p.To != "1.1.0" || p.Starts != 0 {
		t.Fatalf("after the update the pending update is %+v (%v), want 1.0.0 to 1.1.0 not started", p, ok)
	}
	trial, undone, err := Start(ctx, in.link, "1.1.0")
	if err != nil || trial == nil || undone != nil {
		t.Fatalf("the first start: trial %v, undone %v, %v", trial, undone, err)
	}
	if p, ok := pendingOf(t, in.dir); !ok || p.Starts != 1 {
		t.Fatalf("after the first start the pending update is %+v (%v), want it started once", p, ok)
	}
	if err := trial.Confirm(); err != nil {
		t.Fatal(err)
	}
	if _, ok := pendingOf(t, in.dir); ok {
		t.Fatal("a confirmed update is still pending")
	}
	trial, undone, err = Start(ctx, in.link, "1.1.0")
	if err != nil || trial != nil || undone != nil {
		t.Fatalf("a start after the confirmation: trial %v, undone %v, %v", trial, undone, err)
	}
	if got := runs(t, in.link); got != "1.1.0" {
		t.Fatalf("the link runs %s after the confirmation, want 1.1.0", got)
	}
}

func TestAStartThatFindsTheUpdateStillPendingPutsTheEarlierVersionBack(t *testing.T) {
	in := installedUpdate(t)
	ctx := context.Background()
	if trial, _, err := Start(ctx, in.link, "1.1.0"); err != nil || trial == nil {
		t.Fatalf("the first start: %v, %v", trial, err)
	}
	trial, undone, err := Start(ctx, in.link, "1.1.0")
	if err != nil || trial != nil || undone == nil {
		t.Fatalf("the second start: trial %v, undone %v, %v", trial, undone, err)
	}
	if undone.From != "1.1.0" || undone.To != "1.0.0" || undone.At.IsZero() {
		t.Errorf("undone = %+v, want from 1.1.0 to 1.0.0", undone)
	}
	if got := runs(t, in.link); got != "1.0.0" {
		t.Fatalf("the link runs %s after the update was undone, want 1.0.0", got)
	}
	if got := runs(t, filepath.Join(in.dir, PreviousName, progName)); got != "1.1.0" {
		t.Errorf("previous/ holds %s, want the 1.1.0 that was undone", got)
	}
	if _, ok := pendingOf(t, in.dir); ok {
		t.Error("an undone update is still pending")
	}
	if trial, undone, err := Start(ctx, in.link, "1.0.0"); err != nil || trial != nil || undone != nil {
		t.Errorf("the start of the version put back: trial %v, undone %v, %v", trial, undone, err)
	}
	noStages(t, in.dir)
}

func TestStartReportsWhetherRollbackReplacedTheProgramOnError(t *testing.T) {
	for _, tc := range []struct {
		name, blocked, want string
	}{
		{"replacing the program", progName, "1.1.0"},
		{"saving the previous version", PreviousName, "1.0.0"},
		{"clearing the pending update", PendingName, "1.0.0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := installedUpdate(t)
			if trial, _, err := Start(t.Context(), in.link, "1.1.0"); err != nil || trial == nil {
				t.Fatalf("the first start: %v, %v", trial, err)
			}
			realRename := rename
			t.Cleanup(func() { rename = realRename })
			rename = func(root *os.Root, from, to string) error {
				if to == tc.blocked {
					rename = realRename
					return os.ErrPermission
				}
				if to == PreviousName && tc.blocked == PendingName {
					if err := root.Remove(PendingName); err != nil {
						t.Fatal(err)
					}
					writeTree(t, in.dir, map[string]string{PendingName + "/block": "keep"})
				}
				return realRename(root, from, to)
			}
			trial, undone, err := Start(t.Context(), in.link, "1.1.0")
			if trial != nil || err == nil {
				t.Fatalf("the second start: trial %v, error %v", trial, err)
			}
			if got := runs(t, in.link); got != tc.want {
				t.Fatalf("the link runs %s, want %s", got, tc.want)
			}
			if tc.want == "1.1.0" {
				if undone != nil {
					t.Errorf("reported a rollback despite the failed swap: %+v", undone)
				}
			} else if undone == nil || undone.From != "1.1.0" || undone.To != tc.want || undone.At.IsZero() {
				t.Errorf("rollback missing after the swap: %+v, %v", undone, err)
			}
		})
	}
}

func TestAStartThatEndsWhenAskedTriesTheNewVersionAgain(t *testing.T) {
	in := installedUpdate(t)
	ctx := context.Background()
	trial, _, err := Start(ctx, in.link, "1.1.0")
	if err != nil || trial == nil {
		t.Fatalf("the first start: %v, %v", trial, err)
	}
	if err := trial.Release(); err != nil {
		t.Fatal(err)
	}
	trial, undone, err := Start(ctx, in.link, "1.1.0")
	if err != nil || trial == nil || undone != nil {
		t.Fatalf("the start after a stop that was asked for: trial %v, undone %v, %v", trial, undone, err)
	}
	if got := runs(t, in.link); got != "1.1.0" {
		t.Errorf("the link runs %s, want 1.1.0", got)
	}
}

func TestARollbackOrAnotherVersionEndsThePendingUpdate(t *testing.T) {
	in := installedUpdate(t)
	ctx := context.Background()
	if _, err := Rollback(ctx, find(t, in.link, "1.1.0")); err != nil {
		t.Fatal(err)
	}
	if _, ok := pendingOf(t, in.dir); ok {
		t.Fatal("the update is still pending after a rollback")
	}

	in = installedUpdate(t)
	if err := writePending(in.dir, pending{From: "1.1.0", To: "1.2.0", Starts: 1}); err != nil {
		t.Fatal(err)
	}
	trial, undone, err := Start(ctx, in.link, "1.1.0")
	if err != nil || trial != nil || undone != nil {
		t.Fatalf("a start of a version other than the pending one: trial %v, undone %v, %v", trial, undone, err)
	}
	if _, ok := pendingOf(t, in.dir); ok {
		t.Error("a pending update for another version stayed")
	}
	if got := runs(t, in.link); got != "1.1.0" {
		t.Errorf("the link runs %s, want 1.1.0 left as it was", got)
	}
}

func TestTheKeptVersionRollsTheInstallBack(t *testing.T) {
	in := installedUpdate(t)
	ctx := context.Background()
	kept := filepath.Join(in.dir, PreviousName, progName)
	_, err := Find(kept, "1.0.0")
	var not *NotUpdatable
	if !errors.As(err, &not) || !strings.Contains(not.Why, "pluxy update --rollback") {
		t.Fatalf("Find on the kept version: %v, want it to name pluxy update --rollback", err)
	}
	back, err := FindForRollback(ctx, kept, "1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	if back.Dir != in.dir || back.Version != "1.1.0" {
		t.Fatalf("FindForRollback from previous/: dir %s version %s, want %s and 1.1.0", back.Dir, back.Version, in.dir)
	}
	to, err := Rollback(ctx, back)
	if err != nil || to != "1.0.0" {
		t.Fatalf("Rollback = %q, %v", to, err)
	}
	if got := runs(t, in.link); got != "1.0.0" {
		t.Fatalf("the link runs %s after the rollback, want 1.0.0", got)
	}
	if _, err := os.Stat(filepath.Join(in.dir, PendingName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the pending update stayed after the rollback: %v", err)
	}
}
