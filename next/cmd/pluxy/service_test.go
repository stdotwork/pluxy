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
	executable = func() (string, error) { return filepath.FromSlash("/tmp/go-build123/b001/exe/pluxy"), nil }
	if _, err := serviceProgram(); err == nil || !strings.Contains(err.Error(), "build cache") {
		t.Fatalf("err = %v", err)
	}
}
