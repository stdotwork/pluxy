package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/server"
	"github.com/stdotwork/pluxy/next/internal/service"
	"github.com/stdotwork/pluxy/next/internal/service/servicetest"
)

func fakeService(t *testing.T, config string) *servicetest.Fake {
	t.Helper()
	f := servicetest.New(t.TempDir())
	var mu sync.Mutex
	var srv *http.Server
	f.OnStart = func() error {
		cfg, err := server.LoadConfig(config)
		if err != nil {
			return err
		}
		ln, err := net.Listen("tcp", cfg.Listen)
		if err != nil {
			return err
		}
		mu.Lock()
		srv = &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" {
				w.Write([]byte("ok"))
				return
			}
			http.NotFound(w, r)
		})}
		go srv.Serve(ln)
		mu.Unlock()
		return nil
	}
	f.OnStop = func() {
		mu.Lock()
		defer mu.Unlock()
		if srv != nil {
			srv.Close()
		}
	}
	t.Cleanup(f.OnStop)
	oldSystemd, oldExe := newSystemd, executable
	newSystemd = func(func(string) string) (*service.Systemd, error) { return f.Systemd(), nil }
	executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
	t.Cleanup(func() { newSystemd, executable = oldSystemd, oldExe })
	return f
}

func runService(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	getenv := func(k string) string {
		switch k {
		case "PATH":
			return "/usr/bin:/home/someone/.local/bin"
		case "PLUXY_URL":
			return "http://127.0.0.1:1"
		}
		return ""
	}
	code := runCLIWithInput(args, strings.NewReader(""), &out, &errb, getenv, false)
	return code, out.String(), errb.String()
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

func TestServiceInstallRefusesATakenPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	config := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen": "` + ln.Addr().String() + `", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key"}`
	if err := os.WriteFile(config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	f := fakeService(t, config)
	code, _, errOut := runService(t, "service", "install", "--config", config)
	if code != exitFailed || !strings.Contains(errOut, "is in use by another program") {
		t.Errorf("exit %d, %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.UnitDir, service.Name)); !os.IsNotExist(err) {
		t.Errorf("a unit was written: %v", err)
	}
}

func TestServiceInstallRefusesPortZero(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key"}`
	if err := os.WriteFile(config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeService(t, config)
	code, _, errOut := runService(t, "service", "install", "--config", config)
	if code != exitFailed || !strings.Contains(errOut, "needs a fixed port") {
		t.Errorf("exit %d, %s", code, errOut)
	}
}

func TestServiceProgramRefusesGoBuildCache(t *testing.T) {
	old := executable
	defer func() { executable = old }()
	executable = func() (string, error) { return "/tmp/go-build123/b001/exe/pluxy", nil }
	if _, err := serviceProgram(); err == nil || !strings.Contains(err.Error(), "build cache") {
		t.Fatalf("err = %v", err)
	}
}
