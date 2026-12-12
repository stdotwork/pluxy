package core

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/extconfig"
)

func TestRemovingAPackageRemovesItsSettings(t *testing.T) {
	dir := t.TempDir()
	c := trialCore(t, dir)
	pkg := settingsMovedToPackages[0].pkg
	folder := keeperFolder(t)
	installFolder(t, c, folder, false)
	if _, err := c.ChangeSettings(pkg, extconfig.Values{"start_hour": json.RawMessage("9")}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "packages", ".settings", "pluxy", "cache-keeper.json")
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
	moved := settingsMovedToPackages[0].pkg
	for path, want := range map[string]bool{"config.yaml": true, "config.yml": true, "config.json": false} {
		c := &Core{opts: Options{ConfigPath: path}}
		if got := c.keepsSettingsOnRemove(moved); got != want {
			t.Errorf("%s: keeps the settings of %s on remove = %v, want %v", path, moved, got, want)
		}
		if c.keepsSettingsOnRemove("acme/other") {
			t.Errorf("%s: keeps the settings of a package no setting moved to", path)
		}
	}
}
