package core

import (
	"cmp"
	"context"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/configdoc"
	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func themeManifestAt(version string) string {
	return `{"manifest_version": 2, "id": "acme/themes", "version": "` + version + `", "title": "Acme themes",
	"summary": "One theme.", "contributes": {"themes": ["themes/*.json"]}}`
}

func themeArchiveAt(t *testing.T, version string) []byte {
	t.Helper()
	return themeArchiveNamed(t, version, "Dusk")
}

func themeArchiveNamed(t *testing.T, version, theme string) []byte {
	t.Helper()
	return archiveOf(t, []struct {
		name, body string
		mode       int64
	}{{"pluxy-extension.json", themeManifestAt(version), 0o644}, {"themes/dusk.json", `{"name": "` + theme + `"}`, 0o644}})
}

type versionedRegistry struct {
	t       *testing.T
	dir     string
	path    string
	key     *packages.KeyPair
	tier    string
	revoked []map[string]any
	theme   string
}

func newVersionedRegistry(t *testing.T) *versionedRegistry {
	dir := t.TempDir()
	return &versionedRegistry{t: t, dir: dir, path: filepath.Join(dir, "index.json")}
}

func (r *versionedRegistry) publish(versions ...string) {
	r.t.Helper()
	releases := []any{}
	for _, v := range versions {
		arc := themeArchiveNamed(r.t, v, cmp.Or(r.theme, "Dusk"))
		name := "themes-" + v + ".tar.gz"
		writeTestFile(r.t, filepath.Join(r.dir, name), string(arc))
		releases = append(releases, map[string]any{"version": v, "artifacts": map[string]any{"any": map[string]any{"url": name, "sha256": sha256Of(arc), "size": len(arc)}}})
	}
	entry := map[string]any{"title": "Acme themes", "summary": "One theme.", "kinds": []string{"theme"}, "releases": releases}
	if r.tier != "" {
		entry["tier"] = r.tier
	}
	m := map[string]any{"registry_version": 1, "packages": map[string]any{"acme/themes": entry}}
	if len(r.revoked) > 0 {
		m["revoked"] = r.revoked
	}
	if r.key != nil {
		m["key_id"] = r.key.ID
	}
	body, err := json.Marshal(m)
	if err != nil {
		r.t.Fatal(err)
	}
	writeTestFile(r.t, r.path, string(body))
	os.Remove(r.path + packages.SignatureSuffix)
	if r.key != nil {
		sig, err := packages.Sign([]byte(r.key.Secret), body, "index.json", testSignedAt)
		if err != nil {
			r.t.Fatal(err)
		}
		writeTestFile(r.t, r.path+packages.SignatureSuffix, string(sig))
	}
}

func upkeepConfig(t *testing.T, pk map[string]any, extra map[string]any) (cfgPath, pkgDir string) {
	t.Helper()
	setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	dir := t.TempDir()
	pkgDir = filepath.Join(dir, "packages")
	pk = maps.Clone(pk)
	pk["dir"] = pkgDir
	cfg := map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key", "packages": pk}
	maps.Copy(cfg, extra)
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfgPath = filepath.Join(dir, "config.json")
	writeTestFile(t, cfgPath, string(b))
	return cfgPath, pkgDir
}

func startUpkeepCore(t *testing.T, pk map[string]any, extra map[string]any) trustHarness {
	t.Helper()
	cfgPath, pkgDir := upkeepConfig(t, pk, extra)
	c, err := Start(Options{ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return trustHarness{c: c, h: c.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
}

func homeRegistry(r *versionedRegistry) map[string]any {
	return map[string]any{"registries": []map[string]string{{"name": "home", "url": r.path}}}
}

func (h trustHarness) themes(t *testing.T) management.Package {
	t.Helper()
	for _, p := range h.packages(t) {
		if p.ID == "acme/themes" {
			return p
		}
	}
	t.Fatal("acme/themes is not installed")
	return management.Package{}
}

func (h trustHarness) expect(t *testing.T, method, target string, body any, code int) *httptest.ResponseRecorder {
	t.Helper()
	rec := h.call(t, method, target, body)
	if rec.Code != code {
		t.Fatalf("%s %s: %d %s, want %d", method, target, rec.Code, rec.Body, code)
	}
	return rec
}

func (h trustHarness) check(t *testing.T) management.UpdatesReply {
	t.Helper()
	var r management.UpdatesReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages/updates/check", nil, http.StatusOK), &r)
	return r
}

func (h trustHarness) lastCheck(t *testing.T) management.UpdatesReply {
	t.Helper()
	var r management.UpdatesReply
	decodeReply(t, h.expect(t, http.MethodGet, "/packages/updates", nil, http.StatusOK), &r)
	return r
}

func (h trustHarness) installThemes(t *testing.T, version string) management.Package {
	t.Helper()
	var r management.PackageReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "version": version, "registry": "home", "enable": true, "allow_unverified": true}, http.StatusOK), &r)
	return r.Package
}

func (h trustHarness) setPackagesKey(t *testing.T, key string, on bool) {
	t.Helper()
	if err := h.c.WriteConfig("test", h.c.edit(func(d *configdoc.Doc) error { return d.Set(configdoc.Bool(on), "packages", key) })); err != nil {
		t.Fatal(err)
	}
}

func (h trustHarness) installedVersions(t *testing.T) []string {
	t.Helper()
	entries, _ := os.ReadDir(filepath.Join(h.pkgDir, "acme", "themes"))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func offers(r management.UpdatesReply) string {
	var s []string
	for _, u := range r.Updates {
		s = append(s, u.ID+" "+u.Installed+"->"+u.Version+" "+u.Tier+" "+u.Signer)
	}
	return strings.Join(s, ", ")
}

func TestUpdatesReportsOneCheckAtATime(t *testing.T) {
	first, second := time.Unix(1, 0).UTC(), time.Unix(2, 0).UTC()
	const id = "acme/themes"
	update := management.PackageUpdate{ID: id, Installed: "1.0.0", Version: "1.1.0"}
	ok := updateCheck{CheckedAt: &first, Packages: map[string]offer{id: {PackageUpdate: update}}}
	failed := updateCheck{CheckedAt: &second, Errors: []string{"registry unavailable"}}
	c := &Core{upkeep: &upkeep{last: ok}}
	c.cur.Store(&snapshot{pkgs: packages.State{id: {ID: id, Version: "1.0.0"}}})

	started := make(chan struct{})
	var wg sync.WaitGroup
	t.Cleanup(wg.Wait)
	wg.Go(func() {
		next := failed
		close(started)
		for t.Context().Err() == nil {
			c.upkeep.mu.Lock()
			c.upkeep.last, next = next, c.upkeep.last
			c.upkeep.mu.Unlock()
		}
	})
	<-started
	for range 200 {
		r := c.Updates()
		if r.CheckedAt.Equal(first) && len(r.Errors) == 0 && slices.Equal(r.Updates, []management.PackageUpdate{update}) {
			continue
		}
		if r.CheckedAt.Equal(second) && slices.Equal(r.Errors, failed.Errors) && len(r.Updates) == 0 {
			continue
		}
		t.Fatalf("mixed update checks: %+v", r)
	}
}

func TestUpdateCheckOffersOnlyAReleaseListedBeforeTheInstalledOne(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	if r := h.lastCheck(t); r.CheckedAt != nil || len(r.Updates) != 0 {
		t.Fatalf("before any check: %+v", r)
	}
	h.installThemes(t, "")
	if r := h.check(t); r.CheckedAt == nil || len(r.Updates) != 0 || len(r.Errors) != 0 {
		t.Fatalf("with only the installed release listed: %+v", r)
	}

	reg.publish("1.1.0", "1.0.0")
	r := h.check(t)
	if got := offers(r); got != "acme/themes 1.0.0->1.1.0 unverified " {
		t.Fatalf("with 1.1.0 listed first: offers %q", got)
	}
	if p := h.themes(t); p.Update != "1.1.0" || p.Version != "1.0.0" {
		t.Errorf("GET /packages: version %s update %q, want 1.0.0 with update 1.1.0", p.Version, p.Update)
	}
	if got := offers(h.lastCheck(t)); got != offers(r) {
		t.Errorf("GET /packages/updates %q differs from the check's reply %q", got, offers(r))
	}
	if b, err := os.ReadFile(filepath.Join(StateDir(h.cfgPath), updatesFileName)); err != nil || !strings.Contains(string(b), "1.1.0") {
		t.Errorf("state/updates.json: %v %s", err, b)
	}

	for _, listed := range [][]string{{"1.0.0", "1.1.0"}, {"1.2.0", "0.9.0"}, {"1.0.0", "0.9.0"}} {
		reg.publish(listed...)
		if r := h.check(t); len(r.Updates) != 0 {
			t.Errorf("index listing %v with 1.0.0 installed: offers %q, want none", listed, offers(r))
		}
		if p := h.themes(t); p.Update != "" {
			t.Errorf("index listing %v: GET /packages shows update %q", listed, p.Update)
		}
	}
}

func TestAnUnverifiedUpdateInstallsOnlyTheReleaseAgreedTo(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "")
	reg.publish("1.1.0", "1.0.0")
	h.check(t)

	var gate management.GateReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages/acme/themes/update", nil, http.StatusConflict), &gate)
	if gate.Error["code"] != "unverified" || gate.Gate.Version != "1.1.0" || gate.Gate.SHA256 == "" {
		t.Fatalf("an unverified update without consent: %+v, want the unverified gate naming 1.1.0 and its digest", gate)
	}
	other := strings.Repeat("0", 64)
	if rec := h.call(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true, "expect_sha256": other}); rec.Code != http.StatusConflict || strings.Contains(rec.Body.String(), other) || !strings.Contains(rec.Body.String(), "Nothing was installed") {
		t.Errorf("consent to another digest: %d %s, want 409 in plain words with no digest", rec.Code, rec.Body)
	}
	if p := h.themes(t); p.Version != "1.0.0" {
		t.Fatalf("after consent to another digest the package is at %s, want 1.0.0", p.Version)
	}
	var r management.PackageReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true, "expect_sha256": gate.Gate.SHA256}, http.StatusOK), &r)
	if r.Package.Version != "1.1.0" {
		t.Errorf("consent to the digest shown installed %s, want 1.1.0", r.Package.Version)
	}
}

func TestUpdateRollbackAndRemoveKeepOnlyTheVersionBefore(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "")
	h.expect(t, http.MethodPost, "/packages/acme/themes/update", nil, http.StatusConflict)

	reg.publish("1.1.0", "1.0.0")
	h.check(t)
	rec := h.expect(t, http.MethodPost, "/packages/acme/themes/update", nil, http.StatusConflict)
	var gate management.GateReply
	decodeReply(t, rec, &gate)
	if gate.Error["code"] != "unverified" || gate.Gate.Version != "1.1.0" {
		t.Fatalf("an unverified update with no consent: %s", rec.Body)
	}
	if p := h.themes(t); p.Version != "1.0.0" {
		t.Fatalf("the refused update changed the package to %s", p.Version)
	}
	h.expect(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true}, http.StatusOK)
	p := h.themes(t)
	if p.Version != "1.1.0" || p.Previous == nil || p.Previous.Version != "1.0.0" || p.Update != "" || !p.Enabled || p.State != host.StateActive {
		t.Fatalf("after the update: %+v previous %+v", p, p.Previous)
	}
	h.expect(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true}, http.StatusConflict)
	h.c.retire(packages.Installed{ID: "acme/themes", Version: "1.0.0"})
	if got := strings.Join(h.installedVersions(t), " "); got != "1.0.0 1.1.0" {
		t.Fatalf("a stale retirement of the previous version removed its files: %s left", got)
	}

	reg.publish("1.2.0", "1.1.0", "1.0.0")
	h.check(t)
	h.expect(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true}, http.StatusOK)
	if p := h.themes(t); p.Version != "1.2.0" || p.Previous == nil || p.Previous.Version != "1.1.0" {
		t.Fatalf("after the second update: %s previous %+v", p.Version, p.Previous)
	}
	waitUntil(t, "1.0.0's files to go", func() bool { return strings.Join(h.installedVersions(t), " ") == "1.1.0 1.2.0" })

	var back management.PackageReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusOK), &back)
	p = back.Package
	if p.Version != "1.1.0" || p.Previous != nil || p.RolledBack == nil || p.RolledBack.From != "1.2.0" || p.RolledBack.Reason != "on request" || !p.Enabled || p.State != host.StateActive {
		t.Fatalf("after the rollback: %+v rolled back %+v", p, p.RolledBack)
	}
	waitUntil(t, "1.2.0's files to go", func() bool { return strings.Join(h.installedVersions(t), " ") == "1.1.0" })
	h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusConflict)

	if r := h.check(t); len(r.Updates) != 0 || h.themes(t).Update != "" {
		t.Fatalf("the version rolled back from is offered again: %q", offers(r))
	}
	reg.publish("1.3.0", "1.2.0", "1.1.0", "1.0.0")
	if got := offers(h.check(t)); got != "acme/themes 1.1.0->1.3.0 unverified " {
		t.Fatalf("after publishing 1.3.0: offers %q", got)
	}
	h.expect(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true}, http.StatusOK)
	if p := h.themes(t); p.Version != "1.3.0" || p.RolledBack != nil || p.Previous == nil || p.Previous.Version != "1.1.0" {
		t.Fatalf("updated again after the rollback: %s rolled back %+v previous %+v", p.Version, p.RolledBack, p.Previous)
	}
	h.expect(t, http.MethodDelete, "/packages/acme/themes", nil, http.StatusNoContent)
	waitUntil(t, "both versions' files to go", func() bool { return len(h.installedVersions(t)) == 0 })
}

func TestARetiredVersionIsNotRemovedWhileAnInstallPutsItBack(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("2.0.0", "1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "1.0.0")
	h.installThemes(t, "2.0.0")
	h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusOK)
	waitUntil(t, "2.0.0's files to go", func() bool { return strings.Join(h.installedVersions(t), " ") == "1.0.0" })

	h.c.reloading.Lock()
	done := make(chan *httptest.ResponseRecorder)
	go func() {
		done <- h.call(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "version": "2.0.0", "registry": "home", "allow_unverified": true})
	}()
	manifest := filepath.Join(h.pkgDir, "acme", "themes", "2.0.0", host.ManifestFile)
	waitUntil(t, "the install to move 2.0.0's files in", func() bool { _, err := os.Stat(manifest); return err == nil })
	h.c.retire(packages.Installed{ID: "acme/themes", Version: "2.0.0"})
	h.c.reloading.Unlock()
	if rec := <-done; rec.Code != http.StatusOK {
		t.Fatalf("installing 2.0.0 again: %d %s", rec.Code, rec.Body)
	}
	if p := h.themes(t); p.Version != "2.0.0" || p.State != host.StateActive {
		t.Errorf("after installing 2.0.0 again: version %s state %s error %q", p.Version, p.State, p.Error)
	}
	if _, err := os.Stat(manifest); err != nil {
		t.Errorf("the files of the 2.0.0 just installed are gone: %v", err)
	}
}

func TestRollbackRefusesAPreviousVersionThatIsRevokedOrChanged(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.1.0", "1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "1.0.0")
	h.installThemes(t, "1.1.0")

	manifest := filepath.Join(h.pkgDir, "acme", "themes", "1.0.0", "pluxy-extension.json")
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, manifest, strings.Replace(string(original), "One theme.", "One theme!", 1))
	for _, enabled := range []bool{true, false} {
		if !enabled {
			h.expect(t, http.MethodPost, "/packages/acme/themes/disable", nil, http.StatusOK)
		}
		if rec := h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusUnprocessableEntity); !strings.Contains(rec.Body.String(), "changed") {
			t.Errorf("rolling back to changed files, enabled %v: %s", enabled, rec.Body)
		}
	}
	h.expect(t, http.MethodPost, "/packages/acme/themes/enable", nil, http.StatusOK)
	writeTestFile(t, manifest, string(original))

	reg.revoked = []map[string]any{{"id": "acme/themes", "versions": []string{"1.0.0"}, "reason": "eats themes"}}
	reg.publish("1.1.0", "1.0.0")
	h.check(t)
	p := h.themes(t)
	if p.Version != "1.1.0" || p.Revoked != "" || !p.Enabled || p.Previous == nil || !strings.Contains(p.Previous.Revoked, "eats themes") {
		t.Fatalf("after revoking the previous version: %+v previous %+v", p, p.Previous)
	}
	if rec := h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusConflict); !strings.Contains(rec.Body.String(), "eats themes") {
		t.Errorf("rolling back to a revoked version: %s", rec.Body)
	}
}

func TestRollbackReadsThePreviousVersionsIndexForRevocationsFirst(t *testing.T) {
	updated := func(t *testing.T) (trustHarness, *versionedRegistry) {
		reg := newVersionedRegistry(t)
		reg.publish("1.1.0", "1.0.0")
		h := startUpkeepCore(t, homeRegistry(reg), nil)
		h.installThemes(t, "1.0.0")
		h.installThemes(t, "1.1.0")
		return h, reg
	}
	t.Run("revoked since the update", func(t *testing.T) {
		h, reg := updated(t)
		reg.revoked = []map[string]any{{"id": "acme/themes", "versions": []string{"1.0.0"}, "reason": "eats themes"}}
		reg.publish("1.1.0", "1.0.0")
		if rec := h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusConflict); !strings.Contains(rec.Body.String(), "eats themes") {
			t.Errorf("rolling back to a version revoked after the update: %s", rec.Body)
		}
		if p := h.themes(t); p.Version != "1.1.0" || p.Previous == nil || !strings.Contains(p.Previous.Revoked, "eats themes") {
			t.Errorf("after the refused rollback: %s previous %+v", p.Version, p.Previous)
		}
	})
	t.Run("index not readable", func(t *testing.T) {
		h, reg := updated(t)
		if err := os.Remove(reg.path); err != nil {
			t.Fatal(err)
		}
		var r management.PackageReply
		decodeReply(t, h.expect(t, http.MethodPost, "/packages/acme/themes/rollback", nil, http.StatusOK), &r)
		if r.Package.Version != "1.0.0" || !strings.Contains(r.Notice, "could not be read") || !strings.Contains(r.Notice, "revocations core already knew of") {
			t.Errorf("rolling back with the index unreadable: version %s notice %q", r.Package.Version, r.Notice)
		}
	})
}

func TestPinnedPackageIsNeverOfferedOrGivenAnUpdate(t *testing.T) {
	reg := newVersionedRegistry(t)
	reg.publish("1.1.0", "1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	h.installThemes(t, "1.0.0")
	var r management.PackageReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages/acme/themes/pin", nil, http.StatusOK), &r)
	if !r.Package.Pinned || r.Package.Version != "1.0.0" {
		t.Fatalf("pin: %+v", r.Package)
	}
	if got := h.check(t); len(got.Updates) != 0 {
		t.Errorf("a pinned package was offered %q", offers(got))
	}
	if b, _ := os.ReadFile(filepath.Join(StateDir(h.cfgPath), updatesFileName)); strings.Contains(string(b), "1.1.0") {
		t.Errorf("the check recorded an offer for a pinned package: %s", b)
	}
	if p := h.themes(t); p.Update != "" || !p.Pinned {
		t.Errorf("GET /packages of the pinned package: update %q pinned %v", p.Update, p.Pinned)
	}
	if rec := h.expect(t, http.MethodPost, "/packages/acme/themes/update", map[string]any{"allow_unverified": true}, http.StatusConflict); !strings.Contains(rec.Body.String(), "pinned") {
		t.Errorf("updating a pinned package: %s, want the refusal to say it is pinned", rec.Body)
	}

	h.expect(t, http.MethodPost, "/packages/acme/themes/unpin", nil, http.StatusOK)
	if got := offers(h.check(t)); got != "acme/themes 1.0.0->1.1.0 unverified " {
		t.Errorf("after unpinning: offers %q", got)
	}

	if rec := h.expect(t, http.MethodPost, "/packages/acme/themes/pin", map[string]any{"version": "1.1.0"}, http.StatusConflict); !strings.Contains(rec.Body.String(), `"unverified"`) {
		t.Errorf("pinning an unverified version with no consent: %s", rec.Body)
	}
	decodeReply(t, h.expect(t, http.MethodPost, "/packages/acme/themes/pin", map[string]any{"version": "1.1.0", "allow_unverified": true}, http.StatusOK), &r)
	if !r.Package.Pinned || r.Package.Version != "1.1.0" || r.Package.Previous == nil || r.Package.Previous.Version != "1.0.0" {
		t.Errorf("pin at 1.1.0: %+v", r.Package)
	}
}

func TestPinningAnotherVersionOfAFolderInstallIsRefused(t *testing.T) {
	h := startUpkeepCore(t, map[string]any{}, nil)
	h.expect(t, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": themeFolder(t)}, "allow_unverified": true}, http.StatusOK)
	h.expect(t, http.MethodPost, "/packages/acme/themes/pin", map[string]any{"version": "2.0.0"}, http.StatusUnprocessableEntity)
	if got := h.check(t); len(got.Updates) != 0 || len(got.Errors) != 0 {
		t.Errorf("a folder install was checked: %+v", got)
	}
}

func shortChecks(t *testing.T, every time.Duration) {
	t.Helper()
	tick, period := updateCheckTick, updateCheckEvery
	updateCheckTick, updateCheckEvery = 10*time.Millisecond, every
	t.Cleanup(func() { updateCheckTick, updateCheckEvery = tick, period })
}

func TestNoRegistryIsReadWhileTheUpdateCheckIsOff(t *testing.T) {
	shortChecks(t, 50*time.Millisecond)
	var reads atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		w.Write([]byte(`{"registry_version": 1, "packages": {}}`))
	}))
	t.Cleanup(srv.Close)
	h := startUpkeepCore(t, map[string]any{"registries": []map[string]string{{"name": "remote", "url": srv.URL + "/index.json"}}}, nil)
	h.c.registryClient = srv.Client()
	time.Sleep(500 * time.Millisecond)
	if n := reads.Load(); n != 0 {
		t.Fatalf("core read its registry %d times with packages.update_check off", n)
	}
	if r := h.lastCheck(t); r.CheckedAt != nil {
		t.Fatalf("a check was recorded with the switch off: %+v", r)
	}

	h.setPackagesKey(t, "update_check", true)
	waitUntil(t, "a scheduled check after turning the switch on", func() bool { return reads.Load() > 0 && h.lastCheck(t).CheckedAt != nil })

	h.setPackagesKey(t, "update_check", false)
	time.Sleep(100 * time.Millisecond)
	before := reads.Load()
	time.Sleep(500 * time.Millisecond)
	if n := reads.Load(); n != before {
		t.Errorf("core read its registry %d more times after the switch was turned off", n-before)
	}
}

func TestTheDailyCheckWaitsADayFromTheLastOne(t *testing.T) {
	shortChecks(t, updateCheckEvery)
	for _, c := range []struct {
		name string
		ago  time.Duration
		runs bool
	}{{"an hour ago", time.Hour, false}, {"25 hours ago", 25 * time.Hour, true}} {
		t.Run(c.name, func(t *testing.T) {
			reg := newVersionedRegistry(t)
			reg.publish("1.0.0")
			cfgPath, _ := upkeepConfig(t, map[string]any{"update_check": true, "registries": []map[string]string{{"name": "home", "url": reg.path}}}, nil)
			last := time.Now().Add(-c.ago).UTC()
			newStateFile[updateCheck](StateDir(cfgPath), updatesFileName, "test", "").save(updateCheck{CheckedAt: &last})
			core, err := Start(Options{ConfigPath: cfgPath})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(core.Stop)
			h := trustHarness{c: core, h: core.Management(), cfgPath: cfgPath}
			checked := func() bool { at := h.lastCheck(t).CheckedAt; return at != nil && at.After(last.Add(time.Second)) }
			if c.runs {
				waitUntil(t, "the check at start", checked)
				return
			}
			time.Sleep(300 * time.Millisecond)
			if checked() {
				t.Errorf("core checked again %s after the last check", c.ago)
			}
		})
	}
}

func TestAutoUpdateInstallsOnlyVerifiedToVerifiedBySameSigner(t *testing.T) {
	for _, c := range []struct {
		name          string
		installedTier string
		signer        string
		offer         management.PackageUpdate
		pinned        bool
		want          bool
	}{
		{"verified by the same signer", packages.TierVerified, "acme", management.PackageUpdate{Tier: packages.TierVerified, Signer: "acme"}, false, true},
		{"pinned", packages.TierVerified, "acme", management.PackageUpdate{Tier: packages.TierVerified, Signer: "acme"}, true, false},
		{"another signer", packages.TierVerified, "acme", management.PackageUpdate{Tier: packages.TierVerified, Signer: "other"}, false, false},
		{"an unverified release", packages.TierVerified, "acme", management.PackageUpdate{Tier: packages.TierUnverified}, false, false},
		{"an unverified install", packages.TierUnverified, "", management.PackageUpdate{Tier: packages.TierVerified, Signer: "acme"}, false, false},
		{"a bundled install", packages.TierBundled, "", management.PackageUpdate{Tier: packages.TierBundled}, false, false},
	} {
		p := packages.Installed{ID: "acme/x", Version: "1.0.0", Tier: c.installedTier, Signer: c.signer, Pinned: c.pinned}
		c.offer.Installed = "1.0.0"
		if got := autoUpdates(p, c.offer); got != c.want {
			t.Errorf("%s: auto-update %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAutoUpdateRunsAfterTheDailyCheckOnlyWhenOn(t *testing.T) {
	shortChecks(t, 50*time.Millisecond)
	acme, other := newKeyPair(t), newKeyPair(t)
	reg := newVersionedRegistry(t)
	reg.key, reg.tier = &acme, packages.TierVerified
	reg.publish("1.0.0")
	h := startUpkeepCore(t, homeRegistry(reg), nil)
	for name, kp := range map[string]packages.KeyPair{"acme": acme, "other": other} {
		h.expect(t, http.MethodPost, "/trusted-keys", map[string]string{"name": name, "key": kp.Public}, http.StatusOK)
	}
	if p := h.installThemes(t, ""); p.Tier != packages.TierVerified || p.Signer != "acme" {
		t.Fatalf("installed as %s by %q, want verified by acme", p.Tier, p.Signer)
	}

	reg.publish("1.1.0", "1.0.0")
	h.setPackagesKey(t, "update_check", true)
	waitUntil(t, "the daily check to offer 1.1.0", func() bool { return h.themes(t).Update == "1.1.0" })
	time.Sleep(300 * time.Millisecond)
	if p := h.themes(t); p.Version != "1.0.0" {
		t.Fatalf("core installed %s with auto_update off", p.Version)
	}

	h.setPackagesKey(t, "auto_update", true)
	waitUntil(t, "core to install 1.1.0 on its own", func() bool { return h.themes(t).Version == "1.1.0" })
	if p := h.themes(t); p.Previous == nil || p.Previous.Version != "1.0.0" || p.Signer != "acme" {
		t.Errorf("after the automatic update: signer %q previous %+v", p.Signer, p.Previous)
	}

	reg.key = &other
	reg.publish("1.2.0", "1.1.0", "1.0.0")
	waitUntil(t, "the daily check to refuse the registry signed by another key while acme is trusted", func() bool {
		return slices.ContainsFunc(h.lastCheck(t).Errors, func(e string) bool { return strings.Contains(e, "signed by another key") })
	})
	h.expect(t, http.MethodDelete, "/trusted-keys/acme", nil, http.StatusNoContent)
	waitUntil(t, "the daily check to offer 1.2.0 by other", func() bool {
		u := h.lastCheck(t).Updates
		return len(u) == 1 && u[0].Version == "1.2.0" && u[0].Signer == "other"
	})
	time.Sleep(300 * time.Millisecond)
	if p := h.themes(t); p.Version != "1.1.0" {
		t.Errorf("core installed %s, signed by another key, on its own", p.Version)
	}
}

func TestStopReturnsWhileTheDailyCheckWaitsToRevokeAPackage(t *testing.T) {
	shortChecks(t, time.Hour)
	reg := newVersionedRegistry(t)
	reg.publish("1.0.0")
	cfgPath, pkgDir := upkeepConfig(t, homeRegistry(reg), nil)
	c, err := Start(Options{ConfigPath: cfgPath})
	if err != nil {
		t.Fatal(err)
	}
	h := trustHarness{c: c, h: c.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
	h.installThemes(t, "1.0.0")
	reg.revoked = []map[string]any{{"id": "acme/themes", "versions": []string{"1.0.0"}, "reason": "eats themes"}}
	reg.publish("1.0.0")

	c.pkgOps.Lock()
	h.setPackagesKey(t, "update_check", true)
	waitUntil(t, "the daily check to start", func() bool {
		if c.upkeep.checking.TryLock() {
			c.upkeep.checking.Unlock()
			return false
		}
		return true
	})
	time.Sleep(200 * time.Millisecond)
	stopped := make(chan struct{})
	go func() {
		c.Stop()
		close(stopped)
	}()
	<-c.bgCtx.Done()
	c.pkgOps.Unlock()
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("Stop did not return while the daily check was revoking a package")
	}
}

type logLines struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *logLines) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *logLines) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func captureLog(t *testing.T) *logLines {
	l := &logLines{}
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return l
}

func TestAutoUpdateInstallsOnlyTheReleaseItsCheckOffered(t *testing.T) {
	for _, c := range []struct {
		name     string
		change   func(t *testing.T, h trustHarness, reg *versionedRegistry, other *packages.KeyPair)
		installs bool
	}{
		{"as offered", nil, true},
		{"signed by another trusted key since", func(t *testing.T, h trustHarness, reg *versionedRegistry, other *packages.KeyPair) {
			reg.key = other
			reg.publish("1.1.0", "1.0.0")
		}, false},
		{"another archive since", func(t *testing.T, h trustHarness, reg *versionedRegistry, other *packages.KeyPair) {
			reg.theme = "Night"
			reg.publish("1.1.0", "1.0.0")
		}, false},
		{"auto_update turned off since", func(t *testing.T, h trustHarness, reg *versionedRegistry, other *packages.KeyPair) {
			h.setPackagesKey(t, "auto_update", false)
		}, false},
		{"update_check turned off since", func(t *testing.T, h trustHarness, reg *versionedRegistry, other *packages.KeyPair) {
			h.setPackagesKey(t, "update_check", false)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			acme, other := newKeyPair(t), newKeyPair(t)
			reg := newVersionedRegistry(t)
			reg.key, reg.tier = &acme, packages.TierVerified
			reg.publish("1.0.0")
			h := startUpkeepCore(t, homeRegistry(reg), nil)
			for name, kp := range map[string]packages.KeyPair{"acme": acme, "other": other} {
				h.expect(t, http.MethodPost, "/trusted-keys", map[string]string{"name": name, "key": kp.Public}, http.StatusOK)
			}
			if p := h.installThemes(t, ""); p.Tier != packages.TierVerified || p.Signer != "acme" {
				t.Fatalf("installed as %s by %q, want verified by acme", p.Tier, p.Signer)
			}
			now := time.Now().UTC()
			h.c.upkeep.record(updateCheck{CheckedAt: &now})
			h.setPackagesKey(t, "update_check", true)
			h.setPackagesKey(t, "auto_update", true)

			reg.publish("1.1.0", "1.0.0")
			check, _ := h.c.checkUpdates(context.Background())
			if o := check.Packages["acme/themes"]; o.Version != "1.1.0" || o.Signer != "acme" || o.SHA256 != sha256Of(themeArchiveAt(t, "1.1.0")) {
				t.Fatalf("the check offered %+v", o)
			}
			if c.change != nil {
				c.change(t, h, reg, &other)
			}
			logs := captureLog(t)
			h.c.autoUpdate(context.Background(), check)
			p := h.themes(t)
			if !c.installs {
				if p.Version != "1.0.0" || strings.Join(h.installedVersions(t), " ") != "1.0.0" {
					t.Errorf("core installed %s on its own (files %v); log: %s", p.Version, h.installedVersions(t), logs)
				}
				return
			}
			if p.Version != "1.1.0" || p.Signer != "acme" || !strings.Contains(logs.String(), "updated on its own from 1.0.0 to 1.1.0 (verified by acme)") {
				t.Errorf("after the automatic update: %s by %q; log: %s", p.Version, p.Signer, logs)
			}
		})
	}
}

func TestSetupRecordsTheUpdateCheckAnswer(t *testing.T) {
	cfgPath, pkgDir := upkeepConfig(t, map[string]any{}, nil)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	h := trustHarness{c: c, h: c.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
	setup := func() management.Setup {
		var s management.Setup
		decodeReply(t, h.expect(t, http.MethodGet, "/setup", nil, http.StatusOK), &s)
		return s
	}
	if s := setup(); s.UpdateCheck || s.UpdateCheckAsked {
		t.Fatalf("a new setup: update_check %v asked %v", s.UpdateCheck, s.UpdateCheckAsked)
	}
	h.expect(t, http.MethodPost, "/setup/apply", map[string]any{}, http.StatusBadRequest)
	var r management.SetupApplyReply
	decodeReply(t, h.expect(t, http.MethodPost, "/setup/apply", map[string]any{"update_check": true}, http.StatusOK), &r)
	if r.UpdateCheck == nil || !*r.UpdateCheck || r.Results == nil || len(r.Results) != 0 {
		t.Fatalf("apply with only update_check: %+v", r)
	}
	if s := setup(); !s.UpdateCheck || !s.UpdateCheckAsked {
		t.Errorf("after the answer: update_check %v asked %v", s.UpdateCheck, s.UpdateCheckAsked)
	}
	var written struct {
		Packages struct {
			UpdateCheck *bool `json:"update_check"`
		} `json:"packages"`
	}
	if b, err := os.ReadFile(cfgPath); err != nil || json.Unmarshal(b, &written) != nil || written.Packages.UpdateCheck == nil || !*written.Packages.UpdateCheck {
		t.Errorf("config after the answer: %s %v", b, err)
	}
	decodeReply(t, h.expect(t, http.MethodPost, "/setup/apply", map[string]any{"update_check": false}, http.StatusOK), &r)
	c.Stop()

	again, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Stop)
	h = trustHarness{c: again, h: again.Management(), cfgPath: cfgPath, pkgDir: pkgDir}
	if s := setup(); s.UpdateCheck || !s.UpdateCheckAsked {
		t.Errorf("after turning it off and a restart: update_check %v asked %v, want off and answered", s.UpdateCheck, s.UpdateCheckAsked)
	}
}

func crasherFolder(t *testing.T, dir, program, version string, crashes bool) string {
	t.Helper()
	m, _ := json.Marshal(map[string]any{"manifest_version": 0, "id": crasherID, "version": version, "protocol": []int{protocol.Version},
		"programs": map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program}})
	writeTestFile(t, filepath.Join(dir, "pluxy-extension.json"), string(m))
	os.Remove(filepath.Join(dir, "crash-on-call"))
	if crashes {
		writeTestFile(t, filepath.Join(dir, "crash-on-call"), "")
	}
	return dir
}

const crasherID = "coretest/crasher"

func callCrasher(t *testing.T, c *Core) {
	t.Helper()
	g := c.cur.Load().exts[crasherID]
	if g == nil {
		t.Fatal("the crasher does not run")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := g.Generate(ctx, protocol.Account{ID: "a"}, llm.Request{Model: "m"})
	for !s.Next().Terminal() {
	}
	s.Close()
}

func TestAVersionQuarantinedSoonAfterItsInstallIsRolledBack(t *testing.T) {
	for _, c := range []struct {
		name   string
		window time.Duration
		back   bool
	}{{"within the window", autoRollbackWithin, true}, {"after the window", 0, false}} {
		t.Run(c.name, func(t *testing.T) {
			window := autoRollbackWithin
			autoRollbackWithin = c.window
			t.Cleanup(func() { autoRollbackWithin = window })
			h := startUpkeepCore(t, map[string]any{}, map[string]any{"extensions": map[string]any{crasherID: map[string]any{
				"accounts": []any{}, "restart": map[string]any{"quarantine_after": 1, "backoff_ms": 10}}}})
			src := testenv.Dir(t)
			program := testenv.Program(t, src, "ext")
			for _, v := range []struct {
				version string
				crashes bool
			}{{"1.0.0", false}, {"2.0.0", true}} {
				h.expect(t, http.MethodPost, "/packages", map[string]any{"source": map[string]any{"kind": "folder", "path": crasherFolder(t, src, program, v.version, v.crashes)}, "enable": true, "allow_unverified": true}, http.StatusOK)
			}
			crasher := func() management.Package {
				for _, p := range h.packages(t) {
					if p.ID == crasherID {
						return p
					}
				}
				t.Fatal("the crasher is not installed")
				return management.Package{}
			}
			if p := crasher(); p.Version != "2.0.0" || p.Previous == nil {
				t.Fatalf("before the crash: %+v", p)
			}
			callCrasher(t, h.c)
			if !c.back {
				waitUntil(t, "2.0.0 to be quarantined", func() bool { return crasher().State == host.StateQuarantined })
				time.Sleep(300 * time.Millisecond)
				if p := crasher(); p.Version != "2.0.0" || p.RolledBack != nil {
					t.Errorf("a version quarantined after the window was rolled back: %+v", p)
				}
				return
			}
			waitUntil(t, "the rollback to 1.0.0", func() bool { return crasher().Version == "1.0.0" })
			p := crasher()
			if p.RolledBack == nil || p.RolledBack.From != "2.0.0" || !strings.Contains(p.RolledBack.Reason, "quarantined") || !strings.Contains(p.RolledBack.Reason, "1 crash in a row") || p.Previous != nil || !p.Enabled {
				t.Fatalf("after the automatic rollback: %+v rolled back %+v", p, p.RolledBack)
			}
			callCrasher(t, h.c)
			if p := crasher(); p.Version != "1.0.0" || p.State == host.StateQuarantined {
				t.Errorf("1.0.0 after a call: version %s state %s", p.Version, p.State)
			}
		})
	}
}
