//go:build linux

package e2e

import (
	"bufio"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLogFileGoesOnAfterTheTerminalCloses(t *testing.T) {
	t.Parallel()
	master, slave := openTerminal(t)
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	writeConfig(t, config, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"logs":           map[string]any{"to_file": true},
	})
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), "serve", "-config", config)
	cmd.Env = append(os.Environ(), testHomeEnv(t.TempDir())...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	var base string
	for terminal := bufio.NewScanner(master); base == "" && terminal.Scan(); {
		_, base, _ = strings.Cut(strings.TrimSpace(terminal.Text()), "pluxy: listening on ")
	}
	if base == "" {
		t.Fatal("core did not say where it listens")
	}
	ask := func(path string) (logged bool) {
		t.Helper()
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if b, err := os.ReadFile(filepath.Join(dir, "logs", "main.log")); err == nil && strings.Contains(string(b), path) {
				return true
			}
		}
		return false
	}
	if !ask("/v1/models/while-open") {
		t.Fatal("main.log lacks a request made while the terminal was open")
	}
	master.Close()
	if !ask("/v1/models/once-closed") {
		t.Error("main.log lacks a request made after the terminal closed")
	}
}
