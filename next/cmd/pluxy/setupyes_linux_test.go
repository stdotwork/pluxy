//go:build linux

package main

import (
	"encoding/json"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/service"
	"github.com/stdotwork/pluxy/next/internal/service/servicetest"
)

func TestSetupYesStartsPluxyAsAServiceWhereSystemdRuns(t *testing.T) {
	f := freshWalk(t)
	config, getenv := freshHome(t, freePort(t))
	svc := servicetest.New(t.TempDir())
	svc.OnStart = func() error {
		serveAsCore(t, f, config)
		return nil
	}
	oldSystemd, oldExe := newSystemd, executable
	newSystemd = func(func(string) string) (*service.Systemd, error) { return svc.Systemd(), nil }
	executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
	t.Cleanup(func() { newSystemd, executable = oldSystemd, oldExe })
	out, errOut, code := runFresh(getenv, "setup", "--yes", "--json", "--config", config)
	if code != exitWaiting {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	var rep setupReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if rep.Core.How != startService || rep.Core.Config != config || rep.Core.URL == "" {
		t.Errorf("core = %+v", rep.Core)
	}
	if u, found, err := svc.Systemd().ReadUnit(); err != nil || !found || u.Config != config || u.Program != "/opt/pluxy/pluxy" {
		t.Errorf("unit %+v found %v err %v", u, found, err)
	}
}
