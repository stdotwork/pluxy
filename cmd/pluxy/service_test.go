package main

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/internal/service/servicetest"
	"github.com/stdotwork/pluxy/management"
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
	oldSystemd, oldExe := newService, executable
	newService = func(func(string) string) (service.Manager, error) { return f.Systemd(), nil }
	executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
	t.Cleanup(func() { newService, executable = oldSystemd, oldExe })
	return f
}

func runService(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	return runServiceWith(t, nil, args...)
}

func runServiceWith(t *testing.T, env map[string]string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	getenv := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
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

type disabledTask struct {
	service.Manager
	config string
}

func (disabledTask) Check(context.Context) error { return nil }
func (disabledTask) Where() (string, string)     { return "task", "pluxy-test" }

func (disabledTask) Logs(config string) string {
	return filepath.Join(service.LogsDir(config), service.OutputFile)
}

func (d disabledTask) ReadUnit() (service.Unit, bool, error) {
	return service.Unit{Config: d.config, Program: "pluxy.exe"}, true, nil
}

func (disabledTask) State(context.Context) (service.State, error) {
	return service.State{Load: "loaded", Enabled: "disabled", Active: "inactive", Sub: "dead"}, nil
}

func (disabledTask) Control(_ context.Context, verb string) error {
	if verb != "stop" {
		return fmt.Errorf("unexpected service %s", verb)
	}
	return nil
}

func TestServiceStatusForDisabledWindowsTask(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	old := newService
	t.Cleanup(func() { newService = old })
	newService = func(func(string) string) (service.Manager, error) {
		return disabledTask{config: config}, nil
	}
	code, out, errOut := runService(t, "service", "status")
	if code != exitUnreachable || !strings.Contains(out, "disabled") || strings.Contains(out, "only when started by hand") ||
		!strings.Contains(errOut, "pluxy service install") || !strings.Contains(errOut, "pluxy-test") || strings.Contains(errOut, "service start starts it") {
		t.Errorf("status exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
	}
	code, out, errOut = runService(t, "service", "stop")
	if code != exitOK || !strings.Contains(out, "disabled") || strings.Contains(out, "starts again") {
		t.Errorf("stop exit %d\nstdout: %s\nstderr: %s", code, out, errOut)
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
	if code != exitFailed || !strings.Contains(errOut, "is in use by another program") || !strings.Contains(errOut, "cannot tell what it is") || strings.Contains(errOut, "running in a terminal") {
		t.Errorf("exit %d, %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.UnitDir, service.Name)); !os.IsNotExist(err) {
		t.Errorf("a unit was written: %v", err)
	}
}

func appDataFolder(base string) string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(base, "Library", "Application Support")
	}
	return base
}

func TestServiceInstallNamesWhoHoldsATakenPort(t *testing.T) {
	const key = "fake-management-key"
	cases := []struct {
		name       string
		appConfig  bool
		canRestart bool
		want       string
		notWant    string
	}{
		{"the app's core on the app's config", true, false, "desktop app's own pluxy", "running in a terminal"},
		{"a core another program started, on another config", false, false, "another program started", "running in a terminal"},
		{"pluxy serve on the app's config", true, true, "running in a terminal", "desktop app's own pluxy"},
		{"pluxy serve on another config", false, true, "running in a terminal", "desktop app's own pluxy"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != management.Prefix+"/status" || r.Header.Get("Authorization") != "Bearer "+key {
					http.NotFound(w, r)
					return
				}
				fmt.Fprintf(w, `{"can_restart": %t}`, c.canRestart)
			}))
			defer core.Close()
			data := t.TempDir()
			dir := filepath.Join(data, "other")
			if c.appConfig {
				dir = filepath.Join(appDataFolder(data), "dev.pluxy.desktop", "core")
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(dir, "config.json")
			cfg := `{"listen": "` + strings.TrimPrefix(core.URL, "http://") + `", "client_keys": ["fake-client-key-1"], "management_key": "` + key + `"}`
			if err := os.WriteFile(config, []byte(cfg), 0o600); err != nil {
				t.Fatal(err)
			}
			f := fakeService(t, config)
			code, _, errOut := runServiceWith(t, map[string]string{"XDG_DATA_HOME": data, "LOCALAPPDATA": data, "HOME": data}, "service", "install", "--config", config)
			if code != exitFailed || !strings.Contains(errOut, "is in use by another program") || !strings.Contains(errOut, c.want) || strings.Contains(errOut, c.notWant) {
				t.Errorf("exit %d, %s", code, errOut)
			}
			if _, err := os.Stat(filepath.Join(f.UnitDir, service.Name)); !os.IsNotExist(err) {
				t.Errorf("a unit was written: %v", err)
			}
		})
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
	executable = func() (string, error) { return filepath.FromSlash("/tmp/go-build123/b001/exe/pluxy"), nil }
	if _, err := serviceProgram(); err == nil || !strings.Contains(err.Error(), "build cache") {
		t.Fatalf("err = %v", err)
	}
}

func TestServiceInstallReportsListenErrors(t *testing.T) {
	config := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen": "127.0.0.1:65536", "client_keys": ["fake-client-key-1"], "management_key": "fake-management-key"}`
	if err := os.WriteFile(config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	f := fakeService(t, config)
	code, _, errOut := runService(t, "service", "install", "--config", config)
	if code != exitFailed || !strings.Contains(errOut, "127.0.0.1:65536") || strings.Contains(errOut, "in use") || strings.Contains(errOut, "pluxy repair") {
		t.Errorf("exit %d, %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.UnitDir, service.Name)); !os.IsNotExist(err) {
		t.Errorf("a unit was written: %v", err)
	}
}
