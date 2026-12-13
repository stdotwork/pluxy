package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
)

func toolDataOf(c *Core, pkg string) string {
	return filepath.Join(filepath.Dir(c.setup.statePath), toolDataDir, filepath.FromSlash(pkg))
}

func TestRemovingAPackageRemovesItsToolData(t *testing.T) {
	c := trialCore(t, t.TempDir())
	installFolder(t, c, keeperFolder(t), false)
	pkg := settingsMovedToPackages[0].pkg
	data := toolDataOf(c, pkg)
	writeTestFile(t, filepath.Join(data, "vault", "backup.json"), "{}")
	other := toolDataOf(c, "acme/other")
	writeTestFile(t, filepath.Join(other, "keep"), "x")
	if err := c.RemovePackage(pkg, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the removed package's tool data is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Join(other, "keep")); err != nil {
		t.Errorf("another package's tool data went too: %v", err)
	}
}

func TestRemovingAPackageNotInstalledRemovesTheToolDataItLeft(t *testing.T) {
	c := trialCore(t, t.TempDir())
	data := toolDataOf(c, "acme/gone")
	writeTestFile(t, filepath.Join(data, "vault", "backup.json"), "{}")
	if err := c.RemovePackage("acme/gone", false); err != nil {
		t.Fatalf("removing what a package left: %v", err)
	}
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tool data left by a package that is not installed: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(data)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the empty publisher folder is still there: %v", err)
	}
	if err := c.RemovePackage("acme/gone", false); !errors.Is(err, packages.ErrNotFound) {
		t.Errorf("removing it again = %v, want not found", err)
	}
}

func TestToolDataStaysWhileItsToolIsConnected(t *testing.T) {
	c := trialCore(t, t.TempDir())
	data := toolDataOf(c, clientPackages["claude-code"])
	writeTestFile(t, filepath.Join(data, "vault", "backup.json"), "{}")
	if err := c.setup.saveRecord("claude-code", &toolRecord{Format: toolRecordFormat, Tool: "claude-code"}); err != nil {
		t.Fatal(err)
	}
	err := c.RemovePackage(clientPackages["claude-code"], false)
	if err == nil || !strings.Contains(err.Error(), "pluxy client disconnect claude-code") {
		t.Fatalf("removing the add-on of a connected tool = %v, want it to say the tool is still connected", err)
	}
	if _, err := os.Stat(filepath.Join(data, "vault", "backup.json")); err != nil {
		t.Errorf("the copy of the settings pluxy puts back was removed: %v", err)
	}
	if err := c.setup.saveRecord("claude-code", nil); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePackage(clientPackages["claude-code"], false); err != nil {
		t.Fatalf("removing it once the tool is disconnected: %v", err)
	}
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("tool data after disconnect and remove: %v", err)
	}
}

func TestToolDataOfAnInvalidPackageIDIsNotTouched(t *testing.T) {
	c := trialCore(t, t.TempDir())
	root := filepath.Join(filepath.Dir(c.setup.statePath), toolDataDir)
	outside := filepath.Join(filepath.Dir(c.setup.statePath), "keep-me")
	writeTestFile(t, outside, "x")
	for _, id := range []string{"../keep-me", "a/../../keep-me", "../../state"} {
		if removed, err := c.removeToolData(id); removed || err != nil {
			t.Errorf("removeToolData(%q) = %v, %v", id, removed, err)
		}
	}
	if _, err := os.Stat(outside); err != nil {
		t.Errorf("a path outside tool-data was removed: %v (root %s)", err, root)
	}
}
