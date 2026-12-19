package core

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func startedCore(t *testing.T, config string) *Core {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func stopAsked(c *Core) bool {
	select {
	case <-c.StopAsked():
		return true
	default:
		return false
	}
}

func TestStopAsksCoreToStopFromThisMachine(t *testing.T) {
	c := startedCore(t, `{"listen":"127.0.0.1:0","management_allow_remote":true,"client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	h := c.Management()
	if stopAsked(c) {
		t.Fatal("core was asked to stop before anyone asked")
	}
	if rec := manageFrom(h, "192.0.2.20:1", http.MethodPost, "/stop", nil); rec.Code != http.StatusForbidden || errorCodeOf(t, rec) != "local_only" {
		t.Errorf("stop from another machine = %d %s, want 403 local_only", rec.Code, rec.Body)
	}
	if stopAsked(c) {
		t.Fatal("a stop from another machine stopped core")
	}
	for range 2 {
		rec := manageCall(t, h, http.MethodPost, "/stop", "")
		if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"stopping":true`) {
			t.Errorf("stop = %d %s, want 202 stopping", rec.Code, rec.Body)
		}
	}
	if !stopAsked(c) {
		t.Error("core was not asked to stop")
	}
}
