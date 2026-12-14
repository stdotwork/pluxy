package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/selfupdate"
)

func pendingInstall(t *testing.T) (program, dir string) {
	t.Helper()
	for _, marker := range []string{"/.dockerenv", "/run/.containerenv"} {
		if _, err := os.Stat(marker); err == nil {
			t.Skip("pluxy does not update itself in a container")
		}
	}
	t.Setenv("container", "")
	t.Setenv("KUBERNETES_SERVICE_HOST", "")
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program = filepath.Join(dir, selfupdate.ProgramName(runtime.GOOS+"/"+runtime.GOARCH))
	receipt, _ := json.Marshal(selfupdate.Receipt{Format: 1, Version: "1.1.0", Platform: runtime.GOOS + "/" + runtime.GOARCH, Dir: dir, Program: program, Files: []string{filepath.Base(program)}})
	for name, body := range map[string]string{
		filepath.Base(program): "program",
		selfupdate.ReceiptName: string(receipt),
		selfupdate.PendingName: `{"from":"1.0.0","to":"1.1.0","starts":0}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return program, dir
}

func startedTrial(t *testing.T) (*updateTrial, string) {
	t.Helper()
	program, dir := pendingInstall(t)
	trial, undone, err := selfupdate.Start(context.Background(), program, "1.1.0")
	if err != nil || trial == nil || undone != nil {
		t.Fatalf("Start: trial %v, undone %v, %v", trial, undone, err)
	}
	return &updateTrial{trial: trial, version: "1.1.0"}, filepath.Join(dir, selfupdate.PendingName)
}

func shortTrial(t *testing.T) {
	t.Helper()
	settle, retry := trialSettle, trialRetry
	t.Cleanup(func() { trialSettle, trialRetry = settle, retry })
	trialSettle, trialRetry = 200*time.Millisecond, 20*time.Millisecond
}

func healthz(t *testing.T, ok *atomic.Bool) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" || !ok.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

func waitGone(t *testing.T, path string, within time.Duration) bool {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

func TestAnUpdatedCoreConfirmsTheUpdateOnceItHasAnsweredForTheSettleTime(t *testing.T) {
	shortTrial(t)
	u, pending := startedTrial(t)
	var answers atomic.Bool
	addr := healthz(t, &answers)
	began := time.Now()
	u.serving(addr, false)
	time.Sleep(3 * trialSettle)
	if _, err := os.Stat(pending); err != nil {
		t.Fatalf("the update was confirmed while core did not answer /healthz: %v", err)
	}
	answers.Store(true)
	if !waitGone(t, pending, 5*time.Second) {
		t.Fatal("the update is still pending after core answered /healthz")
	}
	if time.Since(began) < trialSettle {
		t.Errorf("confirmed after %s, before the settle time %s", time.Since(began), trialSettle)
	}
	u.stopped()
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Errorf("a stop after the confirmation wrote the pending update back: %v", err)
	}
}

func TestAStopAskedForBeforeTheSettleTimeLeavesTheUpdateToTryAgain(t *testing.T) {
	shortTrial(t)
	trialSettle = time.Hour
	u, pending := startedTrial(t)
	var answers atomic.Bool
	answers.Store(true)
	u.serving(healthz(t, &answers), false)
	u.stopped()
	b, err := os.ReadFile(pending)
	if err != nil || !strings.Contains(string(b), `"starts":0`) {
		t.Fatalf("after a stop that was asked for, the pending update is %s (%v), want it there and not started", b, err)
	}
}
