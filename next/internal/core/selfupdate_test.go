package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/selfupdate"
	"github.com/stdotwork/pluxy/next/management"
)

func selfUpdateCore(t *testing.T) *Core {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func TestSelfUpdateRefusesACoreOnAnotherProgramsSocket(t *testing.T) {
	c := selfUpdateCore(t)
	c.SetInheritedListen(true)
	var v management.CoreUpdate
	rec := manageCall(t, c.Management(), http.MethodGet, "/update", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if v.Install.Updatable || v.Install.Reason != "supervised" {
		t.Errorf("GET /update on a handed socket: %+v", v.Install)
	}
	rec = manageCall(t, c.Management(), http.MethodPost, "/update", "")
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "supervised" {
		t.Errorf("POST /update on a handed socket = %d %s, want 409 supervised", rec.Code, rec.Body)
	}
}

func TestSelfUpdateCheckCutOffByStopSavesNothing(t *testing.T) {
	c := selfUpdateCore(t)
	arrived := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(arrived)
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	u := c.self
	u.client = &selfupdate.Client{Site: srv.URL + "/o/pluxy", Platform: "linux/amd64"}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := u.check(ctx)
		done <- err
	}()
	<-arrived
	cancel()
	if err := <-done; err == nil {
		t.Fatal("a check cut off by core stopping reported no error")
	}
	if _, err := os.Stat(u.file.path); !os.IsNotExist(err) {
		t.Errorf("a check cut off by core stopping wrote %s (%v): it would come back after pluxy uninstall and hold off the next check for a day", u.file.path, err)
	}
	if u.rec.CheckedAt != nil {
		t.Errorf("a check cut off by core stopping counts as checked at %v", u.rec.CheckedAt)
	}
}

func TestSelfUpdateUndoneRestartForgetsTheUpdate(t *testing.T) {
	c := selfUpdateCore(t)
	if c.restartMode() == management.CoreRestartManual {
		t.Skip("a core started by hand on Windows does not restart itself, so it never undoes a restart")
	}
	u := c.self
	earlier := &management.CoreUpdateDone{Action: management.CoreUpdateActionUpdate, From: "0.9.0", To: "1.0.0", At: time.Now().UTC().Truncate(time.Second)}
	u.rec.Last = earlier
	if ok, why := u.begin(management.CoreUpdateTask{Action: management.CoreUpdateActionUpdate, From: "1.0.0", To: "1.1.0", State: management.CoreUpdateInstalling}); !ok {
		t.Fatal(why)
	}
	undone := false
	c.installed(management.CoreUpdateActionUpdate, "/opt/pluxy/pluxy", "1.1.0", func() error { undone = true; return nil })
	var r Restart
	select {
	case r = <-c.UpdateRestartAsked():
	case <-time.After(10 * time.Second):
		t.Fatal("core did not ask for a restart after the update was installed")
	}
	if r.Program != "/opt/pluxy/pluxy" {
		t.Errorf("restart runs %q, want the install's program", r.Program)
	}
	if err := r.Undo(); err != nil || !undone {
		t.Fatalf("Undo = %v, ran %v", err, undone)
	}
	var saved selfUpdateRecord
	if !(&stateFile{path: u.file.path, version: u.file.version, what: "test"}).load(&saved) {
		t.Fatalf("%s was not saved", u.file.path)
	}
	if saved.Last == nil || saved.Last.To != "1.0.0" {
		t.Errorf("after the new version did not start and the old one went back, the saved last update is %+v, want the earlier %+v", saved.Last, earlier)
	}
}

func TestSelfUpdateInstalledAwaitingStartCanGoBackButNotInstallAgain(t *testing.T) {
	u := &selfUpdater{}
	if ok, why := u.begin(management.CoreUpdateTask{Action: management.CoreUpdateActionUpdate, From: "1.0.0", To: "1.1.0", State: management.CoreUpdateInstalling}); !ok {
		t.Fatal(why)
	}
	u.set(func(t *management.CoreUpdateTask) { t.State = management.CoreUpdateInstalled })
	if ok, why := u.begin(management.CoreUpdateTask{Action: management.CoreUpdateActionUpdate, From: "1.0.0", To: "1.1.0", State: management.CoreUpdateInstalling}); ok || why == "" {
		t.Errorf("a second update while 1.1.0 waits for a start = %v %q, want refused with a reason", ok, why)
	}
	ok, why := u.begin(management.CoreUpdateTask{Action: management.CoreUpdateActionRollback, From: "1.0.0", To: "1.0.0", State: management.CoreUpdateInstalling})
	if !ok {
		t.Fatalf("going back while 1.1.0 waits for a start was refused: %s", why)
	}
	if u.task.From != "1.1.0" {
		t.Errorf("the rollback goes from %s, want the installed 1.1.0", u.task.From)
	}
}
