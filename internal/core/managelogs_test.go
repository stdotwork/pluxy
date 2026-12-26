package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/logfile"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/management"
)

func TestDeleteLogsReportsPartialFailure(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","logs":{"to_file":true}}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)

	_, _ = c.logs.Write([]byte("seed\n"))

	logsDir := c.logs.Dir()
	mainLogCannotBeEmptied(t, c, logsDir)
	rot := filepath.Join(logsDir, "main-2026-11-09T12-00-00.000.log")
	if err := os.WriteFile(rot, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := manageCall(t, c.Management(), http.MethodDelete, "/logs", "")
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE /logs = %d (%s), want 500", rec.Code, rec.Body)
	}
	var body management.ErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	if body.Error.Code != "internal" {
		t.Errorf("error code = %q, want internal", body.Error.Code)
	}
	msg := body.Error.Message
	if !strings.Contains(msg, "1 rotated log file deleted") || !strings.Contains(msg, logfile.Main) {
		t.Errorf("message = %q, want count of deleted rotated files and %s", msg, logfile.Main)
	}
	if strings.Contains(msg, logsDir) {
		t.Errorf("message = %q leaks full path %s", msg, logsDir)
	}
	if _, err := os.Stat(rot); !os.IsNotExist(err) {
		t.Errorf("rotated file was not deleted: %v", err)
	}
}

func TestLogsOffAnswers409LoggingOff(t *testing.T) {
	h, _ := startManagementCore(t, managementTestConfig)
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		rec := manageCall(t, h, method, "/logs", "")
		if rec.Code != http.StatusConflict {
			t.Fatalf("%s /logs while off = %d (%s), want 409", method, rec.Code, rec.Body)
		}
		if code := errorCodeOf(t, rec); code != "logging_off" {
			t.Errorf("%s /logs code = %q, want logging_off", method, code)
		}
		var body management.ErrorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("body %q: %v", rec.Body, err)
		}
		if want := "logging to file is off: turn on logs.to_file (pluxy settings set logs.to_file=true)"; body.Error.Message != want {
			t.Errorf("%s /logs message = %q, want %q", method, body.Error.Message, want)
		}
	}
}

func TestLogsOtherErrorsStay400(t *testing.T) {
	h, _ := startManagementCore(t, managementTestConfig)
	for _, path := range []string{"/logs?limit=0", "/logs?after=x", "/request-error-logs/main.log"} {
		rec := manageCall(t, h, http.MethodGet, path, "")
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("GET %s = %d (%s), want 400", path, rec.Code, rec.Body)
		}
		if code := errorCodeOf(t, rec); code != "invalid_request" {
			t.Errorf("GET %s code = %q, want invalid_request", path, code)
		}
	}
}

func TestRequestLogRoutesAnswer503WhileTheWriterIsStuck(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	everyRequestLogged := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","logs":{"request_log":true}}`
	if err := os.WriteFile(cfgPath, []byte(everyRequestLogged), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	c.cur.Load().RequestLog.Trim = func() { <-release }
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"no-such-model","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer fake-client-key-1")
	server.NewHandler(c, nil).ServeHTTP(httptest.NewRecorder(), req)
	for _, path := range []string{"/request-error-logs", "/request-error-logs/error-v1-chat-completions-2026-11-09T061500-20261109061500-3f9a0c2e5b7d4e18.log", "/request-log-by-id/20261109061500-3f9a0c2e5b7d4e18"} {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		get := httptest.NewRequestWithContext(ctx, http.MethodGet, management.Prefix+path, nil)
		get.RemoteAddr = "127.0.0.1:1234"
		get.Header.Set("Authorization", "Bearer mgmt-key")
		rec := httptest.NewRecorder()
		answered := make(chan struct{})
		go func() {
			c.Management().ServeHTTP(rec, get)
			close(answered)
		}()
		select {
		case <-answered:
		case <-time.After(10 * time.Second):
			t.Fatalf("GET %s waited on a stuck request log writer", path)
		}
		cancel()
		if rec.Code != http.StatusServiceUnavailable || errorCodeOf(t, rec) != "unavailable" || !strings.Contains(rec.Body.String(), "request logs") {
			t.Errorf("GET %s while the writer is stuck = %d (%s), want 503 unavailable", path, rec.Code, rec.Body)
		}
	}
}
