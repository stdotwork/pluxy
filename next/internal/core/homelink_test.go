package core

import (
	"path/filepath"
	"testing"
)

func TestScanImportsShortensAHomeGivenByAnotherPath(t *testing.T) {
	home, real := homeByAnotherPath(t)
	cpa := filepath.Join(real, ".cli-proxy-api")
	writeTestFile(t, filepath.Join(cpa, "config.yaml"), "port: 8317\napi-keys: [fake-cpa-client-key]\nauth-dir: auths\n")
	writeTestFile(t, filepath.Join(cpa, "auths", "claude-a.json"), `{"type": "claude", "access_token": "fake-claude"}`)

	rows := scanImports(home)
	if len(rows) != 1 {
		t.Fatalf("imports = %+v, want one row", rows)
	}
	if rows[0].Config != "~/.cli-proxy-api/config.yaml" || rows[0].AuthDir != "~/.cli-proxy-api/auths" {
		t.Errorf("home %s: row = config %q, auth folder %q; want both under ~", home, rows[0].Config, rows[0].AuthDir)
	}
}
