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
	for _, crash := range []string{"its folder missing", "another copy in its folder", "a journal that is not valid", "a copy set aside that does not match"} {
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
			if crash == "a journal that is not valid" || crash == "a copy set aside that does not match" {
				writeTestFile(t, filepath.Join(folder, "journal.json"), "{")
			}
			if crash == "a copy set aside that does not match" {
				writeTestFile(t, filepath.Join(folder, "replaced", "pluxy-extension.json"), strings.Replace(sourceTheme, "One theme.", "Another theme.", 1))
			}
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
			if crash == "a copy set aside that does not match" {
				if _, err := os.Stat(filepath.Join(folder, "replaced", "pluxy-extension.json")); err != nil {
					t.Errorf("the set-aside copy core could not match is gone after the start: %v", err)
				}
				if p := h.themes(t); p.State == host.StateActive {
					t.Errorf("a package with its files set aside is %s", p.State)
				}
				return
			}
			if p := h.themes(t); p.State != host.StateActive || p.Error != "" {
				t.Errorf("after the restart: state %s error %q, want the recorded copy active", p.State, p.Error)
			}
			if _, err := os.Stat(filepath.Join(pkgDir, ".staging")); !os.IsNotExist(err) {
				t.Errorf("the staging folder is still there after the start: %v", err)
			}
		})
	}
}
