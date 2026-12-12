package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func settingsFileOf(dir, pkg string) string {
	pub, name, _ := strings.Cut(pkg, "/")
	return filepath.Join(dir, "packages", ".settings", pub, name+".json")
}

func TestRemovingAPackageRemovesItsSettings(t *testing.T) {
	dir := t.TempDir()
	c := trialCore(t, dir)
	pkg := settingsMovedToPackages[0].pkg
	folder := keeperFolder(t)
	installFolder(t, c, folder, false)
	if _, err := c.ChangeSettings(pkg, extconfig.Values{"start_hour": json.RawMessage("9")}); err != nil {
		t.Fatal(err)
	}
	file := settingsFileOf(dir, pkg)
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("the package's settings are not on disk after a change: %v", err)
	}
	if err := c.RemovePackage(pkg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the settings of a removed package are still on disk: %v", err)
	}
	installFolder(t, c, folder, false)
	if stored, err := c.settings.Load(pkg); err != nil || len(stored.Values) != 0 {
		t.Errorf("a package installed again found the settings of the one removed: %v, %v", stored.Values, err)
	}
}

func TestAYAMLConfigThatMovedASettingKeepsItsPackageSettingsOnRemove(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfg := filepath.Join(dir, "config.yaml")
	writeTestFile(t, cfg, "server:\n  host: 127.0.0.1\n  port: 0\naccess:\n  api-keys: [fake-client-key-1]\nmanagement:\n  secret-key: mgmt-key\n")
	c, err := Start(Options{ConfigPath: cfg})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	pkg := settingsMovedToPackages[0].pkg
	installFolder(t, c, keeperFolder(t), false)
	if _, err := c.ChangeSettings(pkg, extconfig.Values{"start_hour": json.RawMessage("9")}); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePackage(pkg, false); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(c.pkgDir, ".settings", "pluxy", "cache-keeper.json")
	if _, err := os.Stat(file); err != nil {
		t.Errorf("a YAML config's package lost its settings on remove: %v", err)
	}
}

func TestRemovingAPackageKeepsTheSettingsOfAnExtensionTheConfigRunsUnderTheSameID(t *testing.T) {
	dir := t.TempDir()
	c := trialCore(t, dir)
	pkg := settingsMovedToPackages[0].pkg
	folder := keeperFolder(t)
	installFolder(t, c, folder, false)
	if _, err := c.ChangeSettings(pkg, extconfig.Values{"start_hour": json.RawMessage("9")}); err != nil {
		t.Fatal(err)
	}
	cfg, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages":  map[string]any{"dir": filepath.Join(dir, "packages")},
		"extension": map[string]any{"manifest": filepath.Join(folder, "pluxy-extension.json")},
	})
	if err := os.WriteFile(filepath.Join(dir, "config.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePackage(pkg, false); err != nil {
		t.Fatal(err)
	}
	if stored, err := c.settings.Load(pkg); err != nil || len(stored.Values) == 0 {
		t.Errorf("the extension the config runs under the package's ID lost its settings: %v, %v", stored.Values, err)
	}
}

func TestASettingsFileThatCannotBeRemovedIsRemovedByRemovingTheNotInstalledPackageAgain(t *testing.T) {
	dir := t.TempDir()
	c := trialCore(t, dir)
	pkg := settingsMovedToPackages[0].pkg
	installFolder(t, c, keeperFolder(t), false)
	if _, err := c.ChangeSettings(pkg, extconfig.Values{"start_hour": json.RawMessage("9")}); err != nil {
		t.Fatal(err)
	}
	file := settingsFileOf(dir, pkg)
	unlock := testenv.LockFolder(t, filepath.Dir(file))
	err := c.RemovePackage(pkg, false)
	if err == nil || !strings.Contains(err.Error(), "its settings are not removed") {
		t.Fatalf("removing with the settings locked = %v, want an error saying its settings are not removed", err)
	}
	if _, ok := c.cur.Load().pkgs[pkg]; ok {
		t.Fatal("the package is still installed")
	}
	unlock()
	if err := c.RemovePackage(pkg, false); err != nil {
		t.Fatalf("removing again after the lock is gone: %v", err)
	}
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the settings are still on disk after the second remove: %v", err)
	}
	if err := c.RemovePackage(pkg, false); !errors.Is(err, packages.ErrNotFound) {
		t.Errorf("removing a package that is not installed and left nothing = %v, want not found", err)
	}
}
