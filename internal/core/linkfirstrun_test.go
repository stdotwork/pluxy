package core

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/management"
)

func TestLinkingToAHomeEndsTheFirstRunAndItStaysEnded(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	approve := askToLink(t, home, device)
	if !device.Status().FirstRun {
		t.Fatal("asking a home to link ended the first run; only its approval does")
	}
	approve()
	if device.Status().FirstRun {
		t.Error("a linked device still says setup is not finished")
	}
	if !home.Status().FirstRun {
		t.Error("letting a device link ended the home's own first run")
	}
	kept := filepath.Join(StateDir(device.opts.ConfigPath), setupFileName)
	if newSetupManager(kept, device.setupCoreTarget, false).isFirstRun() {
		t.Error("the end of the first run was not kept for the next start")
	}
}

func TestADeviceLinkedWithSetupUnfinishedIsSetUpOnceItStartsAgain(t *testing.T) {
	setTestHome(t)
	home, device := startLinkCore(t), startLinkCore(t)
	askToLink(t, home, device)()
	path := device.opts.ConfigPath
	device.Stop()
	writeTestFile(t, filepath.Join(StateDir(path), setupFileName), `{"format": 0, "first_run": true, "found": {}}`)
	again, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Stop)
	if again.Status().FirstRun {
		t.Error("a linked device still says setup is not finished")
	}
}

func askToLink(t *testing.T, home, device *Core) (approve func()) {
	t.Helper()
	address := serveLink(t, home)
	if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/linking", `{"seconds":600}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /devices/linking = %d %s", rec.Code, rec.Body)
	}
	sub := device.events.Subscribe([]string{management.EventLinkChanged}, "")
	t.Cleanup(sub.Close)
	if rec := manageCall(t, device.Management(), http.MethodPost, "/link", `{"address":"`+address+`"}`); rec.Code != http.StatusAccepted {
		t.Fatalf("POST /link = %d %s", rec.Code, rec.Body)
	}
	awaitChange(t, sub, management.EventLinkChanged, "the device waits", func() bool { return linkOf(t, device).State == management.LinkWaiting })
	return func() {
		t.Helper()
		id := devicesOf(t, home).Requests[0].ID
		if rec := manageCall(t, home.Management(), http.MethodPost, "/devices/requests/"+id+"/approve", ""); rec.Code != http.StatusOK {
			t.Fatalf("approve = %d %s", rec.Code, rec.Body)
		}
		awaitChange(t, sub, management.EventLinkChanged, "the device is linked", func() bool { return linkOf(t, device).State == management.LinkLinked })
	}
}
