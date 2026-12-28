//go:build linux

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/internal/service/servicetest"
)

func serviceRunningCore(t *testing.T) (*fakeCore, *servicetest.Fake, string) {
	t.Helper()
	f := &fakeCore{t: t, packages: []string{"acme/one"}, refuse: map[string]string{}}
	listen := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	home, config := installedHome(t, listen, "")
	f.home, f.config = home, config
	svc := servicetest.New(t.TempDir())
	svc.OnStart = func() error {
		f.serve(listen)
		return nil
	}
	svc.OnStop = func() { f.srv.Close() }
	oldService, oldExe := newService, executable
	newService = func(func(string) string) (service.Manager, error) { return svc.Systemd(), nil }
	executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
	t.Cleanup(func() { newService, executable = oldService, oldExe })
	if _, err := svc.Systemd().Install(context.Background(), service.Unit{Program: "/opt/pluxy/pluxy", Config: config}); err != nil {
		t.Fatal(err)
	}
	return f, svc, config
}

func TestUninstallRemovesTheServiceAndItsFolders(t *testing.T) {
	f, svc, config := serviceRunningCore(t)
	home := filepath.Dir(config)
	code, out, errOut := runUninstallCLI(t, "", false, "--config", config, "--yes")
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if !strings.Contains(out, "Stopped and removed the background service (unit "+filepath.Join(svc.UnitDir, service.Name)+")") {
		t.Errorf("output:\n%s", out)
	}
	if _, err := os.Stat(svc.UnitDir); !os.IsNotExist(err) {
		t.Errorf("the unit folder is still there: %v", err)
	}
	if svc.Enabled() || svc.Active() != "inactive" || f.listening() || exists0(home) {
		t.Errorf("after uninstall: enabled %v, active %q, core listening %v, folder there %v", svc.Enabled(), svc.Active(), f.listening(), exists0(home))
	}
	if slices.Contains(f.called(), "POST /stop") {
		t.Errorf("it asked core to stop as well as removing the service: %v", f.called())
	}
	if !slices.Contains(f.called(), "DELETE /packages/acme/one") {
		t.Errorf("the extension was not removed: %v", f.called())
	}
}

func TestUninstallStopsTemporaryCoreWithAnInactiveService(t *testing.T) {
	svc := servicetest.New(t.TempDir())
	uninstallStartsCoreToPutToolsBack(t, svc.Systemd())
	if exists0(svc.UnitDir) {
		t.Error("the unit folder is still there")
	}
}

func TestUninstallLeavesAServiceOfAnotherConfig(t *testing.T) {
	_, svc, _ := serviceRunningCore(t)
	_, other := installedHome(t, fmt.Sprintf("127.0.0.1:%d", freePort(t)), "")
	if err := os.Remove(filepath.Join(filepath.Dir(other), "state", "tools", "claude-code.json")); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runUninstallCLI(t, "", false, "--config", other, "--yes")
	if code != exitOK || !strings.Contains(out, "Kept "+filepath.Join(svc.UnitDir, service.Name)) {
		t.Errorf("exit %d\n%s%s", code, out, errOut)
	}
	if svc.Active() != "active" || !svc.Enabled() {
		t.Errorf("the other config's service was touched: active %q, enabled %v", svc.Active(), svc.Enabled())
	}
}

func TestStopStopsTheServiceWhenThereIsOne(t *testing.T) {
	f, svc, config := serviceRunningCore(t)
	var out, errb bytes.Buffer
	code := runCLIWithInput([]string{"stop", "--config", config}, strings.NewReader(""), &out, &errb, func(string) string { return "" }, false)
	if code != exitOK || svc.Active() != "inactive" || !strings.Contains(out.String(), "background service is stopped") {
		t.Errorf("exit %d, service %q\n%s%s", code, svc.Active(), out.String(), errb.String())
	}
	if slices.Contains(f.called(), "POST /stop") {
		t.Errorf("stop asked core to stop under a service that would start it again: %v", f.called())
	}
}
