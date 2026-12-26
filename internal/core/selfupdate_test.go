package core

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/buildinfo"
	"github.com/stdotwork/pluxy/internal/selfupdate"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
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
	if _, err := os.Stat(u.file.Path()); !os.IsNotExist(err) {
		t.Errorf("a check cut off by core stopping wrote %s (%v): it would come back after pluxy uninstall and hold off the next check for a day", u.file.Path(), err)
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
	if !newStateFile[selfUpdateRecord](filepath.Dir(u.file.Path()), selfUpdateFileName, "test", "").load(&saved) {
		t.Fatalf("%s was not saved", u.file.Path())
	}
	if saved.Last == nil || saved.Last.To != "1.0.0" {
		t.Errorf("after the new version did not start and the old one went back, the saved last update is %+v, want the earlier %+v", saved.Last, earlier)
	}
}

func TestSelfUpdateAfterARestartOnTheOldProgramKeepsTheVersionToGoBackTo(t *testing.T) {
	c := selfUpdateCore(t)
	dir := testenv.Dir(t)
	writeTestFile(t, filepath.Join(dir, selfupdate.BundledName, "index.json"), `{"registry_version":1,"packages":{}}`)
	program := filepath.Join(dir, testenv.Program(t, dir, "pluxy", "CORETEST_TOOL_SAYS=pluxy 1.1.0"))
	previous := filepath.Join(dir, selfupdate.PreviousName)
	if err := os.MkdirAll(previous, 0o700); err != nil {
		t.Fatal(err)
	}
	testenv.Program(t, previous, "pluxy", "CORETEST_TOOL_SAYS=pluxy 1.0.0")
	var asked atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		http.Redirect(w, r, "/o/pluxy/releases/tag/v1.1.0", http.StatusFound)
	}))
	t.Cleanup(site.Close)
	u := c.self
	u.program, u.version = program, "1.0.0"
	u.client = &selfupdate.Client{Site: site.URL + "/o/pluxy", Platform: runtime.GOOS + "/" + runtime.GOARCH}

	rec := manageCall(t, c.Management(), http.MethodPost, "/update", "")
	if rec.Code != http.StatusConflict || errorCodeOf(t, rec) != "busy" || !strings.Contains(rec.Body.String(), "1.1.0 is installed") {
		t.Errorf("POST /update from core 1.0.0 while 1.1.0 is already installed = %d %s, want 409 busy naming 1.1.0: installing again would put 1.1.0 in previous/ in place of 1.0.0", rec.Code, rec.Body)
	}
	if n := asked.Load(); n != 0 {
		t.Errorf("the refused update asked the release site %d times", n)
	}

	rec = manageCall(t, c.Management(), http.MethodPost, "/update/rollback", "")
	var v management.CoreUpdate
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(rec.Code, rec.Body, err)
	}
	if rec.Code != http.StatusAccepted || v.Task == nil || v.Task.From != "1.1.0" || v.Task.To != "1.0.0" {
		t.Errorf("POST /update/rollback = %d %+v, want 202 going from the installed 1.1.0 to 1.0.0", rec.Code, v.Task)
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

func TestAnUpdateUndoneAtStartIsLoggedOnceAndShownUntilTheNextUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	version, _, _ := buildinfo.Get()
	at := time.Now().UTC().Truncate(time.Second)
	RecordUndone(path, selfupdate.Undone{From: "1.1.0", To: version, At: at}, "pluxy 1.1.0 stopped before it had run for 1 minute after the update")

	var logged strings.Builder
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	start := func() *Core {
		c, err := Start(Options{ConfigPath: path, SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := start()
	var v management.CoreUpdate
	if err := json.Unmarshal(manageCall(t, c.Management(), http.MethodGet, "/update", "").Body.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	want := management.CoreUpdateDone{Action: "rollback", From: "1.1.0", To: version, At: at, Reason: "pluxy 1.1.0 stopped before it had run for 1 minute after the update"}
	if v.Last == nil || *v.Last != want {
		t.Fatalf("GET /update last = %+v, want %+v", v.Last, want)
	}
	notice := "warning: pluxy went back from 1.1.0 to " + version + " by itself on "
	if n := c.Status().Notices; len(n) != 1 || !strings.HasPrefix(n[0], notice) || !strings.HasSuffix(n[0], want.Reason) {
		t.Errorf("status notices = %q, want one saying %q... %q", n, notice, want.Reason)
	}
	c.Stop()
	c = start()
	t.Cleanup(c.Stop)
	if got := strings.Count(logged.String(), notice); got != 1 {
		t.Errorf("two starts logged the undone update %d times, want once:\n%s", got, logged.String())
	}
	if n := c.Status().Notices; len(n) != 1 {
		t.Errorf("after another start the status notices are %q, want the undone update still shown", n)
	}

	c.self.mu.Lock()
	c.self.rec.Last = &management.CoreUpdateDone{Action: management.CoreUpdateActionUpdate, From: version, To: "1.2.0", At: time.Now().UTC()}
	c.self.mu.Unlock()
	if n := c.Status().Notices; len(n) != 0 {
		t.Errorf("after the next update the status notices are %q, want none", n)
	}
}

func TestSelfUpdateSaysWhichVersionIsInstalledWhileTheOldOneStillRuns(t *testing.T) {
	c := selfUpdateCore(t)
	dir := testenv.Dir(t)
	writeTestFile(t, filepath.Join(dir, selfupdate.BundledName, "index.json"), `{"registry_version":1,"packages":{}}`)
	program := filepath.Join(dir, testenv.Program(t, dir, "pluxy", "CORETEST_TOOL_SAYS=pluxy 1.1.0"))
	u := c.self
	u.program, u.version = program, "1.0.0"
	u.rec.Latest = "1.1.0"

	var v management.CoreUpdate
	rec := manageCall(t, c.Management(), http.MethodGet, "/update", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(rec.Code, rec.Body, err)
	}
	if v.Version != "1.0.0" || v.Installed != "1.1.0" || v.Newer {
		t.Errorf("GET /update from core 1.0.0 with 1.1.0 installed and 1.1.0 the latest = version %q installed %q newer %v, want 1.0.0, 1.1.0 and no newer release to install", v.Version, v.Installed, v.Newer)
	}

	u.rec.Latest = "1.2.0"
	rec = manageCall(t, c.Management(), http.MethodGet, "/update", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(rec.Code, rec.Body, err)
	}
	if v.Installed != "1.1.0" || !v.Newer {
		t.Errorf("GET /update with 1.2.0 out = installed %q newer %v, want 1.1.0 and a newer release", v.Installed, v.Newer)
	}

	u.version = "1.1.0"
	v = management.CoreUpdate{}
	rec = manageCall(t, c.Management(), http.MethodGet, "/update", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatal(rec.Code, rec.Body, err)
	}
	if v.Installed != "" {
		t.Errorf("GET /update from the version on disk names %q as installed, want nothing", v.Installed)
	}
}
