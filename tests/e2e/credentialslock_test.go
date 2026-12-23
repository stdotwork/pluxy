package e2e

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSecondServeOfARunningPluxySaysWhereItRunsAndHowToStopIt(t *testing.T) {
	t.Parallel()
	pluxy, config := filepath.Join(binDir, "pluxy"), filepath.Join(t.TempDir(), "config.json")
	base, _, _ := startOnFreePort(t, pluxy, config, func(port int) []byte {
		return fmt.Appendf(nil, `{"listen": "127.0.0.1:%d", "client_keys": [%q], "management_key": %q, "models": {"catalogue_refresh": false}}`, port, clientKey, managementKeyHash)
	})
	holder, err := os.ReadFile(filepath.Join(filepath.Dir(config), "credentials", ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	_, logs, err := startCoreBin(t, pluxy, config)
	if err == nil {
		t.Fatal("a second core started on the config of a running one")
	}
	want := "pluxy already runs at " + base + " (process " + strings.TrimSpace(string(holder)) + "): pluxy stop --config " + config + " stops it"
	if !logs.contains(want) {
		logs.mu.Lock()
		t.Errorf("second core's log:\n%s\nwant a line with %q", strings.Join(logs.lines, "\n"), want)
		logs.mu.Unlock()
	}
}

func TestServeOnAPortAnotherProgramHoldsSaysWhatToDo(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr, config := ln.Addr().String(), filepath.Join(t.TempDir(), "config.json")
	writeConfig(t, config, map[string]any{"listen": addr, "client_keys": []string{clientKey}, "management_key": managementKeyHash})
	_, logs, err := startCoreBin(t, filepath.Join(binDir, "pluxy"), config)
	if err == nil {
		t.Fatal("core started on a port another program holds")
	}
	for _, want := range []string{addr + " is in use by another program", "did not answer as the pluxy of " + config, "Stop it, then start pluxy again"} {
		if !logs.contains(want) {
			logs.mu.Lock()
			t.Errorf("core's log:\n%s\nwant a line with %q", strings.Join(logs.lines, "\n"), want)
			logs.mu.Unlock()
		}
	}
}

func TestSecondCoreOnOneCredentialsFolderIsRefused(t *testing.T) {
	t.Parallel()
	c := newBrokenCredentialCore(t)
	base, stop := c.start()
	holder, err := os.ReadFile(filepath.Join(c.credDir, ".lock"))
	if err != nil {
		t.Fatal(err)
	}
	_, logs, _, err := c.tryStart()
	if err == nil {
		t.Fatal("a second core started on a credentials folder the first one holds")
	}
	want := c.credDir + " is in use by another pluxy core (process " + strings.TrimSpace(string(holder)) + ")"
	if !logs.contains(want) {
		logs.mu.Lock()
		t.Errorf("second core's log:\n%s\nwant a line with %q", strings.Join(logs.lines, "\n"), want)
		logs.mu.Unlock()
	}
	resp, err := http.Get(base + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the first core answers %d after the second was refused, want 200", resp.StatusCode)
	}
	stop()
	_, stop = c.start()
	stop()
}
