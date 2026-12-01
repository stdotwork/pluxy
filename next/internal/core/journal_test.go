package core

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
)

func TestAStartPutsBackACopyAnInstallSetAside(t *testing.T) {
	for _, crash := range []string{"its folder missing", "another copy in its folder"} {
		t.Run(crash, func(t *testing.T) {
			cfgPath, pkgDir := upkeepConfig(t, map[string]any{}, nil)
			first, err := Start(Options{ConfigPath: cfgPath})
			if err != nil {
				t.Fatal(err)
			}
			h := trustHarness{c: first, h: first.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
			h.expect(t, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": themeFolder(t)}, "enable": true, "allow_unverified": true}, http.StatusOK)
			first.Stop()

			installed := filepath.Join(pkgDir, "acme", "themes", "1.0.0")
			folder := filepath.Join(pkgDir, ".staging", "install-1")
			if err := os.MkdirAll(folder, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(installed, filepath.Join(folder, "replaced")); err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, filepath.Join(folder, "journal.json"), `{"id": "acme/themes", "version": "1.0.0", "aside": "`+filepath.ToSlash(filepath.Join(".staging", "install-1", "replaced"))+`"}`)
			if crash == "another copy in its folder" {
				writeTestFile(t, filepath.Join(installed, "pluxy-extension.json"), strings.Replace(sourceTheme, "One theme.", "Another theme.", 1))
				writeTestFile(t, filepath.Join(installed, "themes", "dusk.json"), `{"name": "Other"}`)
			}

			second, err := Start(Options{ConfigPath: cfgPath})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(second.Stop)
			h = trustHarness{c: second, h: second.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
			if p := h.themes(t); p.State != host.StateActive || p.Error != "" {
				t.Errorf("after the restart: state %s error %q, want the recorded copy active", p.State, p.Error)
			}
			if _, err := os.Stat(filepath.Join(pkgDir, ".staging")); !os.IsNotExist(err) {
				t.Errorf("the staging folder is still there after the start: %v", err)
			}
		})
	}
}
