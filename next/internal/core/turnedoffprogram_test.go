package core

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/protocol"
)

const offProgramID = "coretest/offprogram"

func offProgramFolder(t *testing.T, failsToStart bool) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prog, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	name := "ext"
	if runtime.GOOS == "windows" {
		name = "ext.exe"
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), prog, 0o755); err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(map[string]any{"manifest_version": 0, "id": offProgramID, "version": "1.0.0", "protocol": []int{protocol.Version},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: name}})
	writeTestFile(t, filepath.Join(dir, "pluxy-extension.json"), string(m))
	if failsToStart {
		writeTestFile(t, filepath.Join(dir, "fail-to-start"), "")
	}
	return dir
}

func installTurnedOff(t *testing.T, c *Core, folder string) {
	t.Helper()
	if _, err := c.Install(context.Background(), InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: folder}, AllowUnverified: true}); err != nil {
		t.Fatal(err)
	}
}

func installedOffProgram(t *testing.T, c *Core) packages.Installed {
	t.Helper()
	p, ok := c.cur.Load().pkgs[offProgramID]
	if !ok {
		t.Fatal("the package is not installed")
	}
	return p
}

func programStarts(t *testing.T, c *Core) int {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(installedOffProgram(t, c).Dir(c.pkgDir), "starts.log"))
	return len(strings.Fields(string(b)))
}

func forgetChecks(c *Core) {
	c.checked.mu.Lock()
	defer c.checked.mu.Unlock()
	c.checked.known = map[string]*host.Checked{}
	c.checked.tried = map[string]string{}
}

func TestARevokedTurnedOffPackagesProgramIsNeverStarted(t *testing.T) {
	h := startUpkeepCore(t, map[string]any{}, map[string]any{})
	installTurnedOff(t, h.c, offProgramFolder(t, false))
	started := programStarts(t, h.c)
	if started == 0 {
		t.Fatal("the control failed: a turned-off package with no stored check was never described")
	}

	forgetChecks(h.c)
	h.c.reloading.Lock()
	err := h.c.transact(true, "revoking", func(st packages.State) {
		p := st[offProgramID]
		p.Enabled, p.Revoked = false, "withdrawn"
		st[offProgramID] = p
	}, nil, nil)
	h.c.reloading.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if err := h.c.Reload("test"); err != nil {
			t.Fatal(err)
		}
	}
	if p := installedOffProgram(t, h.c); p.Enabled || p.Revoked == "" {
		t.Fatalf("the package is %+v, want turned off and revoked", p)
	}
	if got := programStarts(t, h.c); got != started {
		t.Errorf("the revoked package's program started %d times after it was revoked, want none", got-started)
	}
}

func TestATurnedOffPackageThatCannotBeDescribedIsStartedOnce(t *testing.T) {
	h := startUpkeepCore(t, map[string]any{}, map[string]any{})
	installTurnedOff(t, h.c, offProgramFolder(t, true))
	if programStarts(t, h.c) == 0 {
		t.Fatal("the control failed: the turned-off package was never started")
	}
	for range 4 {
		if err := h.c.Reload("test"); err != nil {
			t.Fatal(err)
		}
	}
	if got := programStarts(t, h.c); got != 1 {
		t.Errorf("a turned-off package that fails to start was started %d times across its install and 4 reloads, want 1", got)
	}
}
