package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepairCommandsKeepExplicitConfig(t *testing.T) {
	config := filepath.Join(t.TempDir(), "my settings.json")
	flag := ` --config "` + config + `"`
	repair := func() (int, string, string) {
		return runService(t, "repair", "--config", config)
	}
	if code, _, msg := repair(); code != exitNotFound || !strings.Contains(msg, "pluxy setup"+flag) {
		t.Errorf("missing config: exit %d, %s", code, msg)
	}
	if err := os.WriteFile(config, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, msg := repair(); code != exitFailed || !strings.Contains(msg, "pluxy setup"+flag) {
		t.Errorf("damaged config: exit %d, %s", code, msg)
	}
	held := httptest.NewServer(http.NotFoundHandler())
	defer held.Close()
	cfg := `{"listen":"` + held.Listener.Addr().String() + `","client_keys":["fake-client-key-1"],"management_key":"fake-management-key"}`
	if err := os.WriteFile(config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, msg := repair(); code != exitOK || !strings.Contains(out, "pluxy start"+flag) || !strings.Contains(out, "pluxy tool connect --all"+flag) {
		t.Errorf("taken port: exit %d, %s%s", code, out, msg)
	}
}
