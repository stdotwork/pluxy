package core

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/internal/packages"
)

func startCoreWithPackages(t *testing.T, doc string) (*Core, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, path
}

func refusePackageChange(t *testing.T, c *Core) {
	t.Helper()
	c.reloading.Lock()
	defer c.reloading.Unlock()
	err := c.changePackages("installing acme/missing", func(st packages.State) {
		st["acme/missing"] = packages.Installed{ID: "acme/missing", Version: "1.0.0", Enabled: true}
	}, map[string]bool{"acme/missing": true})
	if err == nil {
		t.Fatal("a package that is not on disk was taken, want it refused")
	}
}

func desiredOf(c *Core) Revision {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.desired
}

func TestARefusedPackageChangeIsNotAConfigError(t *testing.T) {
	c, _ := startCoreWithPackages(t, deviceConfig)
	before := desiredOf(c)
	refusePackageChange(t, c)
	if after := desiredOf(c); after != before {
		t.Errorf("the desired revision went from %+v to %+v, want it unchanged", before, after)
	}
}

func TestAFileEditIsAppliedAfterARefusedPackageChange(t *testing.T) {
	c, path := startCoreWithPackages(t, deviceConfig)
	doc, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	edited := bytes.Replace(doc, []byte("round-robin"), []byte("fill-first"), 1)
	if err := os.WriteFile(path, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	refusePackageChange(t, c)
	if err := c.reload(false, "watch"); err != nil {
		t.Fatal(err)
	}
	if got, want := c.cur.Load().hash, fileHash(edited); got != want {
		t.Errorf("the active config is %s, want the edited file %s", got, want)
	}
}
