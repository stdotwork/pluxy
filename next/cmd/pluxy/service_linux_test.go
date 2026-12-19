//go:build linux

package main

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/service"
)

func TestServiceStatusBrief(t *testing.T) {
	config := filepath.Join(t.TempDir(), "pluxy", "config.json")
	f := fakeService(t, config)
	code, out, errOut := runService(t, "service", "status", "--brief", "--json")
	if code != exitNotFound || !strings.Contains(errOut, `"code":"not_found"`) ||
		decodeOneObject(t, "before install", out)["state"] != "not-installed" || strings.Contains(out, f.UnitDir) {
		t.Fatalf("before install: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	if code, _, errOut := runServiceWith(t, map[string]string{initPortEnv: "0"}, "service", "install", "--config", config); code != exitOK {
		t.Fatalf("install: exit %d, %s", code, errOut)
	}
	code, out, errOut = runService(t, "service", "status", "--brief")
	if code != exitOK || errOut != "" || out != "pluxy service active (running) | core answering | starts at boot | restarts 0\n" {
		t.Errorf("running: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	f.OnStop()
	code, out, errOut = runService(t, "service", "status", "--brief")
	if code != exitUnreachable || !strings.Contains(out, "active (running) | core health check failed") || strings.Contains(out+errOut, "127.0.0.1") {
		t.Errorf("no answer: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	if _, err := f.Run(t.Context(), "systemctl", "--user", "disable", "--now", service.Name); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runService(t, "service", "status", "--brief")
	if code != exitUnreachable || !strings.Contains(out, "inactive (dead) | core health not checked | automatic start off") || strings.Contains(errOut, "pluxy service start") {
		t.Errorf("automatic start off: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	f.Fail()
	code, out, errOut = runService(t, "service", "status", "--brief", "--json")
	want := map[string]any{
		"installed": true, "state": "failed", "detail": "dead", "health_checked": false, "answering": false,
		"enabled": false, "starts_at_boot": false, "restarts": float64(0),
	}
	if code != exitUnreachable || !maps.Equal(decodeOneObject(t, "failed service", out), want) {
		t.Errorf("failed: exit %d, stdout %q", code, out)
	}
	if !strings.Contains(errOut, `"code":"unreachable"`) || !strings.Contains(errOut, "pluxy service status") ||
		strings.Contains(errOut, config) || strings.Contains(errOut, "core said") {
		t.Errorf("failed: stderr %q", errOut)
	}
	for _, call := range f.Calls() {
		if strings.HasPrefix(call, "journalctl ") {
			t.Errorf("brief status read the journal: %s", call)
		}
	}

	code, out, errOut = runService(t, "service", "status", "--json")
	if code != exitUnreachable || decodeOneObject(t, "full status", out)["config"] != config ||
		!strings.Contains(errOut, `"code":"unreachable"`) || !strings.Contains(errOut, "core said") {
		t.Errorf("full status: exit %d, stdout %q, stderr %q", code, out, errOut)
	}

	f.NoManager = true
	code, out, errOut = runService(t, "service", "status", "--brief")
	if code != exitFailed || out != "" || strings.Contains(errOut, f.User) || !strings.Contains(errOut, "pluxy service status") {
		t.Errorf("no user manager: exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}

func statusJSON(t *testing.T, config string) (int, serviceStatus) {
	t.Helper()
	code, out, _ := runService(t, "service", "status", "--json", "--config", config)
	var s serviceStatus
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("status --json printed %q: %v", out, err)
	}
	return code, s
}

func TestServiceCommands(t *testing.T) {
	config := filepath.Join(t.TempDir(), "pluxy", "config.json")
	f := fakeService(t, config)

	code, out, errOut := runService(t, "service", "install", "--config", config)
	if code != exitOK {
		t.Fatalf("install exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	if !strings.Contains(errOut, "wrote a first config, "+config) {
		t.Errorf("install did not say it wrote a first config: %s", errOut)
	}
	if !strings.Contains(out, "pluxy is running in the background at http://127.0.0.1:") || !strings.Contains(out, "starts at boot") {
		t.Errorf("install said:\n%s", out)
	}
	unit, err := os.ReadFile(filepath.Join(f.UnitDir, service.Name))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ExecStart=/opt/pluxy/pluxy serve -config " + config + "\n", "Environment=PATH=/usr/bin:/home/someone/.local/bin\n"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}

	code, s := statusJSON(t, config)
	if code != exitOK || !s.Installed || !s.Answering || s.Config != config || s.Program != "/opt/pluxy/pluxy" || !s.StartsAtBoot || s.PID == 0 {
		t.Errorf("status after install: exit %d, %+v", code, s)
	}
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") || s.URL == "http://127.0.0.1:1" {
		t.Errorf("status url %q: not from the config", s.URL)
	}

	if code, out, errOut := runService(t, "service", "install", "--config", config); code != exitOK {
		t.Errorf("a second install exit %d: %s %s", code, out, errOut)
	}

	if code, out, _ := runService(t, "service", "stop"); code != exitOK || !strings.Contains(out, "stopped") {
		t.Errorf("stop: exit %d, %s", code, out)
	}
	if code, s := statusJSON(t, config); code != exitUnreachable || s.State != "inactive" || s.Answering {
		t.Errorf("status after stop: exit %d, %+v", code, s)
	}
	code, out, errOut = runService(t, "service", "status")
	if code != exitUnreachable || !strings.Contains(out, "service is stopped") || !strings.Contains(out, "at the next boot") ||
		!strings.Contains(errOut, "pluxy service start starts it") || strings.Contains(errOut, "core said") {
		t.Errorf("status after stop: exit %d\n%s%s", code, out, errOut)
	}
	if code, out, errOut := runService(t, "service", "start"); code != exitOK || !strings.Contains(out, "running in the background") {
		t.Errorf("start: exit %d, %s %s", code, out, errOut)
	}

	f.Fail()
	code, _, errOut = runService(t, "service", "status")
	if code != exitUnreachable || !strings.Contains(errOut, "core said another") || !strings.Contains(errOut, "pluxy service restart") {
		t.Errorf("status of a failed service: exit %d, %s", code, errOut)
	}
	if code, _, errOut := runService(t, "service", "restart"); code != exitOK {
		t.Errorf("restart: exit %d, %s", code, errOut)
	}

	other := filepath.Join(t.TempDir(), "config.json")
	if code, _, errOut := runService(t, "service", "install", "--config", other); code != exitChange || !strings.Contains(errOut, config) {
		t.Errorf("install of another config: exit %d, %s", code, errOut)
	}
	if code, _, errOut := runService(t, "service", "remove", "--config", other); code != exitChange {
		t.Errorf("remove naming another config: exit %d, %s", code, errOut)
	}
	if code, _, errOut := runService(t, "service", "remove", "--url", "http://127.0.0.1:2"); code != exitUsage || !strings.Contains(errOut, "-url") {
		t.Errorf("remove --url: exit %d, %s", code, errOut)
	}

	code, out, errOut = runService(t, "service", "remove")
	if code != exitOK || !strings.Contains(out, "stopped and removed") || !strings.Contains(out, filepath.Dir(config)) {
		t.Errorf("remove: exit %d, %s %s", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.UnitDir, service.Name)); !os.IsNotExist(err) {
		t.Errorf("unit file after remove: %v", err)
	}
	if code, s := statusJSON(t, config); code != exitNotFound || s.Installed {
		t.Errorf("status after remove: exit %d, %+v", code, s)
	}
	if _, err := os.Stat(config); err != nil {
		t.Errorf("remove took the config: %v", err)
	}
	if code, out, _ := runService(t, "service", "remove"); code != exitOK || !strings.Contains(out, "nothing to remove") {
		t.Errorf("a second remove: exit %d, %s", code, out)
	}
}
