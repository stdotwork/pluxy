package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

func trialCore(t *testing.T, dir string) *Core {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	if _, err := os.Stat(path); err != nil {
		cfg, _ := json.Marshal(map[string]any{
			"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
			"packages": map[string]any{"dir": filepath.Join(dir, "packages")},
		})
		if err := os.WriteFile(path, cfg, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, err := Start(Options{ConfigPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c
}

func themeFolderWithID(t *testing.T, id string) string {
	t.Helper()
	dir := themeFolder(t)
	m := strings.Replace(sourceTheme, "acme/themes", id, 1)
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), []byte(m), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func folderRequest(folder string, trial bool) InstallRequest {
	return InstallRequest{Source: &packages.Source{Kind: packages.SourceFolder, Path: folder}, Enable: true, AllowUnverified: true, Trial: trial}
}

func savedIDs(t *testing.T, pkgDir string) []string {
	t.Helper()
	st, _, err := packages.LoadState(pkgDir)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, p := range st.Sorted() {
		ids = append(ids, p.ID)
	}
	return ids
}

func waitGone(t *testing.T, path string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return
		} else if time.Now().After(deadline) {
			t.Fatalf("%s is still there: %v", path, err)
		}
	}
}

func TestATrialIsNeverSavedAndEndsWithCore(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "packages")
	c := trialCore(t, dir)
	ctx := context.Background()

	kept, err := c.Install(ctx, folderRequest(themeFolderWithID(t, "acme/kept"), false))
	if err != nil || kept.Trial {
		t.Fatalf("installing acme/kept: %+v %v", kept, err)
	}
	tried, err := c.Install(ctx, folderRequest(themeFolder(t), true))
	if err != nil || !tried.Trial || tried.State != "active" || !tried.Enabled {
		t.Fatalf("trying acme/themes: %+v %v", tried, err)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, ".trial", "acme", "themes", "1.0.0", "pluxy-extension.json")); err != nil {
		t.Fatalf("the trial's files are not under .trial: %v", err)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "acme", "themes")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the trial was written beside installed packages: %v", err)
	}
	if ids := savedIDs(t, pkgDir); strings.Join(ids, ",") != "acme/kept" {
		t.Fatalf("packages.json lists %v, want only acme/kept", ids)
	}
	if _, err := c.SetEnabled("acme/kept", false); err != nil {
		t.Fatal(err)
	}
	if ids := savedIDs(t, pkgDir); strings.Join(ids, ",") != "acme/kept" {
		t.Fatalf("after another change packages.json lists %v, want only acme/kept", ids)
	}

	c.Stop()
	if _, err := os.Stat(filepath.Join(pkgDir, ".trial")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the trial's files outlived core: %v", err)
	}
	left := filepath.Join(pkgDir, ".trial", "acme", "left", "1.0.0")
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	c = trialCore(t, dir)
	if _, err := os.Stat(filepath.Join(pkgDir, ".trial")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("core started with trial files left from before: %v", err)
	}
	var ids []string
	for _, p := range c.Packages() {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "acme/kept" {
		t.Fatalf("after a restart core lists %v, want only acme/kept", ids)
	}
}

func TestKeepTurnsATrialIntoAnInstall(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "packages")
	c := trialCore(t, dir)
	h := c.Management()
	folder := themeFolder(t)

	rec := manageCall(t, h, http.MethodPost, "/packages", string(installBody(t, folderRequest(folder, true))))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"trial":true`) {
		t.Fatalf("POST /packages with trial: %d %s", rec.Code, rec.Body)
	}
	rec = manageCall(t, h, http.MethodPost, "/packages/acme/themes/keep", "")
	var reply management.PackageReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Package.Trial || reply.Package.State != "active" || reply.Package.Source.Path != folder {
		t.Fatalf("keep: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, "acme", "themes", "1.0.0", "themes", "dusk.json")); err != nil {
		t.Fatalf("the kept package's files: %v", err)
	}
	waitGone(t, filepath.Join(pkgDir, ".trial", "acme"))
	if ids := savedIDs(t, pkgDir); strings.Join(ids, ",") != "acme/themes" {
		t.Fatalf("packages.json lists %v after keep", ids)
	}
	if themes := c.cur.Load().themes; len(themes) != 1 {
		t.Fatalf("themes after keep: %+v", themes)
	}

	if rec := manageCall(t, h, http.MethodPost, "/packages/acme/themes/keep", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"trial":true`) {
		t.Errorf("keeping an installed package again: %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, h, http.MethodPost, "/packages/acme/none/keep", ""); rec.Code != http.StatusNotFound {
		t.Errorf("keeping a package that is not installed: %d %s", rec.Code, rec.Body)
	}

	c.Stop()
	c = trialCore(t, dir)
	if ps := c.Packages(); len(ps) != 1 || ps[0].ID != "acme/themes" || ps[0].Trial || ps[0].State != "active" {
		t.Fatalf("after a restart: %+v", ps)
	}
}

func TestAnUploadCanBeATrial(t *testing.T) {
	dir := t.TempDir()
	c := trialCore(t, dir)
	rec := manageCall(t, c.Management(), http.MethodPost, "/packages/upload?enable=true&allow_unverified=true&trial=true", string(themeArchive(t)))
	var reply management.PackageReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || !reply.Package.Trial || reply.Package.Source.Kind != "file" {
		t.Fatalf("an upload with trial=true: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(filepath.Join(dir, "packages", ".trial", "acme", "themes", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	if rec := manageCall(t, c.Management(), http.MethodPost, "/packages/upload?trial=maybe", string(themeArchive(t))); rec.Code != http.StatusBadRequest {
		t.Errorf("trial=maybe: %d %s", rec.Code, rec.Body)
	}
	if rec := manageCall(t, c.Management(), http.MethodGet, "/events?package=Not%20An%20ID", ""); rec.Code != http.StatusBadRequest {
		t.Errorf("GET /events with a package that is not an ID: %d %s", rec.Code, rec.Body)
	}
}

func TestATrialDoesNotStandInForAnInstalledPackage(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "packages")
	c := trialCore(t, dir)
	h := c.Management()
	folder := themeFolder(t)
	if _, err := c.Install(context.Background(), folderRequest(folder, false)); err != nil {
		t.Fatal(err)
	}
	for _, replace := range []bool{false, true} {
		req := folderRequest(folder, true)
		req.Replace = replace
		rec := manageCall(t, h, http.MethodPost, "/packages", string(installBody(t, req)))
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "cannot be tried") {
			t.Errorf("a trial over the installed package (replace %v): %d %s, want 409 saying why", replace, rec.Code, rec.Body)
		}
	}
	if ps := c.Packages(); len(ps) != 1 || ps[0].Trial {
		t.Fatalf("after the refused trials: %+v", ps)
	}
	if _, err := os.Stat(filepath.Join(pkgDir, ".trial", "acme")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused trial left files: %v", err)
	}
}

func TestAnInstallOverATrialReplacesIt(t *testing.T) {
	dir := t.TempDir()
	pkgDir := filepath.Join(dir, "packages")
	c := trialCore(t, dir)
	folder := themeFolder(t)
	if _, err := c.Install(context.Background(), folderRequest(folder, true)); err != nil {
		t.Fatal(err)
	}
	p, err := c.Install(context.Background(), folderRequest(folder, false))
	if err != nil || p.Trial || p.State != "active" || p.Previous != nil {
		t.Fatalf("installing over the trial: %+v %v, want an active install with no previous version", p, err)
	}
	waitGone(t, filepath.Join(pkgDir, ".trial", "acme"))
	if ids := savedIDs(t, pkgDir); strings.Join(ids, ",") != "acme/themes" {
		t.Fatalf("packages.json lists %v", ids)
	}
	if err := c.RemovePackage("acme/themes", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Install(context.Background(), folderRequest(folder, true)); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePackage("acme/themes", false); err != nil {
		t.Fatalf("removing a trial: %v", err)
	}
	waitGone(t, filepath.Join(pkgDir, ".trial", "acme"))
}

func loggingPackage(t *testing.T, id string) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	prog, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "ext"), prog, 0o755); err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(map[string]any{
		"manifest_version": 0, "id": id, "version": "0.0.1", "protocol": []int{protocol.Version},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: "ext"},
	})
	if err := os.WriteFile(filepath.Join(dir, "pluxy-extension.json"), m, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestOnlyATrialsLogLinesBecomeEvents(t *testing.T) {
	c := trialCore(t, t.TempDir())
	every := c.Events().Subscribe([]string{management.EventPackageLog}, "")
	defer every.Close()
	other := c.Events().Subscribe([]string{management.EventPackageLog}, "coretest/plain")
	defer other.Close()

	if _, err := c.Install(context.Background(), folderRequest(loggingPackage(t, "coretest/plain"), false)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Install(context.Background(), folderRequest(loggingPackage(t, "coretest/logger"), true)); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-every.Events():
		var l management.PackageLog
		if err := json.Unmarshal(ev.Data, &l); err != nil || ev.Type != management.EventPackageLog || l.ID != "coretest/logger" || l.Version != "0.0.1" || l.Line != "coretest/logger started" {
			t.Fatalf("event %s %s, want the trial's own line", ev.Type, ev.Data)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no package.log event for the trial's line")
	}
	select {
	case ev := <-every.Events():
		t.Fatalf("a second log event: %s", ev.Data)
	case ev := <-other.Events():
		t.Fatalf("a subscriber to another package got %s", ev.Data)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestRemovingOnlyATrialLeavesAKeptPackage(t *testing.T) {
	c := trialCore(t, t.TempDir())
	folder := themeFolder(t)
	if _, err := c.Install(context.Background(), folderRequest(folder, true)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Keep("acme/themes"); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePackage("acme/themes", true); !errors.Is(err, packages.ErrConflict) {
		t.Fatalf("removing only a trial after it was kept: %v, want a conflict", err)
	}
	if _, ok := c.cur.Load().pkgs["acme/themes"]; !ok {
		t.Fatal("the kept package was removed")
	}
	if err := c.RemovePackage("acme/themes", false); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Install(context.Background(), folderRequest(folder, true)); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePackage("acme/themes", true); err != nil {
		t.Fatalf("removing only a trial while it is on trial: %v", err)
	}
}
