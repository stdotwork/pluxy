package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

type bundledBuild struct {
	t       *testing.T
	revoked bool
	version string
	dir     string
	index   string
	digest  string
	sha256  string
}

func newBundledBuild(t *testing.T) *bundledBuild {
	dir := t.TempDir()
	return &bundledBuild{t: t, dir: dir, index: filepath.Join(dir, "index.json")}
}

func (b *bundledBuild) ship(theme string) {
	b.t.Helper()
	version := cmp.Or(b.version, "1.0.0")
	arc := themeArchiveNamed(b.t, version, theme)
	writeTestFile(b.t, filepath.Join(b.dir, "themes.tar.gz"), string(arc))
	index := map[string]any{"registry_version": 1, "packages": map[string]any{"acme/themes": map[string]any{
		"title": "Acme themes", "summary": "One theme.", "kinds": []string{"theme"},
		"releases": []any{map[string]any{"version": version, "artifacts": map[string]any{"any": map[string]any{"url": "themes.tar.gz", "sha256": sha256Of(arc), "size": len(arc)}}}}}}}
	if b.revoked {
		index["revoked"] = []map[string]any{{"id": "acme/themes", "versions": []string{"1.0.0"}, "reason": "withdrawn"}}
	}
	body, err := json.Marshal(index)
	if err != nil {
		b.t.Fatal(err)
	}
	writeTestFile(b.t, b.index, string(body))
	b.digest, b.sha256 = sha256Of(body), sha256Of(arc)
}

type buildCores struct {
	t       *testing.T
	cfgPath string
	pkgDir  string
	build   *bundledBuild
	cur     *Core
}

func newBuildCores(t *testing.T, build *bundledBuild, pk map[string]any) *buildCores {
	cfgPath, pkgDir := upkeepConfig(t, pk, nil)
	cs := &buildCores{t: t, cfgPath: cfgPath, pkgDir: pkgDir, build: build}
	t.Cleanup(func() {
		if cs.cur != nil {
			cs.cur.Stop()
		}
	})
	return cs
}

func (cs *buildCores) start(digest string) trustHarness {
	cs.t.Helper()
	if cs.cur != nil {
		cs.cur.Stop()
	}
	c, err := Start(Options{ConfigPath: cs.cfgPath, Bundled: cs.build.index, BundledDigest: digest})
	if err != nil {
		cs.t.Fatal(err)
	}
	cs.cur = c
	return trustHarness{c: c, h: c.Management(), cfgPath: cs.cfgPath, pkgDir: cs.pkgDir}
}

func (cs *buildCores) followed() string {
	var doc struct {
		Data bundledFollowed `json:"data"`
	}
	b, err := os.ReadFile(filepath.Join(StateDir(cs.cfgPath), bundledFileName))
	if err != nil || json.Unmarshal(b, &doc) != nil {
		return ""
	}
	return doc.Data.Digest
}

func (cs *buildCores) waitFollowed(digest string) {
	cs.t.Helper()
	waitUntil(cs.t, "core to record the build it followed", func() bool { return cs.followed() == digest })
}

func installBundledThemes(t *testing.T, h trustHarness) management.Package {
	t.Helper()
	var r management.PackageReply
	decodeReply(t, h.expect(t, http.MethodPost, "/packages", map[string]any{"id": "acme/themes", "registry": "bundled", "enable": true}, http.StatusOK), &r)
	if r.Package.Tier != packages.TierBundled {
		t.Fatalf("installed from the bundled registry as %q, want bundled", r.Package.Tier)
	}
	return r.Package
}

func themeNames(t *testing.T, h trustHarness) string {
	t.Helper()
	var reply struct {
		Themes []struct {
			Name string `json:"name"`
		} `json:"themes"`
	}
	decodeReply(t, h.expect(t, http.MethodGet, "/themes", nil, http.StatusOK), &reply)
	var names []string
	for _, th := range reply.Themes {
		names = append(names, th.Name)
	}
	return strings.Join(names, ",")
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func captureCoreLog(t *testing.T) *syncBuffer {
	var logged syncBuffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return &logged
}

func TestAPackageFromTheBundledRegistryFollowsTheBuild(t *testing.T) {
	build := newBundledBuild(t)
	build.ship("Dusk")
	cores := newBuildCores(t, build, map[string]any{})
	h := cores.start(build.digest)
	before := installBundledThemes(t, h)
	cores.waitFollowed(build.digest)
	if got := themeNames(t, h); !strings.Contains(got, "Dusk") {
		t.Fatalf("themes %q, want Dusk", got)
	}
	if _, err := h.c.SetEnabled("acme/themes", false); err != nil {
		t.Fatal(err)
	}

	build.ship("Dawn")
	logged := captureCoreLog(t)
	h = cores.start(build.digest)
	waitUntil(t, "the package to take the build's files", func() bool { return h.themes(t).SHA256 == build.sha256 })
	cores.waitFollowed(build.digest)
	p := h.themes(t)
	if p.Version != "1.0.0" || p.Tier != packages.TierBundled || p.Enabled || p.Source.Registry != "bundled" || p.Fingerprint == before.Fingerprint {
		t.Errorf("after the new build: %+v, want 1.0.0 from the bundled registry, still bundled and still turned off, with new files", p)
	}
	if !strings.Contains(logged.String(), "package acme/themes 1.0.0 now has the files this pluxy comes with") {
		t.Errorf("log %q does not say the package took the build's files", logged)
	}
	if _, err := h.c.SetEnabled("acme/themes", true); err != nil {
		t.Fatal(err)
	}
	if got := themeNames(t, h); !strings.Contains(got, "Dawn") || strings.Contains(got, "Dusk") {
		t.Errorf("themes %q, want Dawn from the new files", got)
	}
	if got := h.installedVersions(t); len(got) != 1 {
		t.Errorf("package folders %v, want only the one in use", got)
	}

	if err := os.Remove(build.index); err != nil {
		t.Fatal(err)
	}
	logged = captureCoreLog(t)
	cores.start(build.digest)
	cores.cur.Stop()
	cores.cur = nil
	if strings.Contains(logged.String(), "come with") {
		t.Errorf("a start with the build it already followed read the bundled registry: %q", logged)
	}
}

func TestOnlyPackagesInstalledFromTheBundledRegistryAndNotPinnedFollowTheBuild(t *testing.T) {
	for name, tc := range map[string]struct {
		install func(t *testing.T, h trustHarness)
		logs    string
	}{
		"pinned": {func(t *testing.T, h trustHarness) {
			installBundledThemes(t, h)
			h.expect(t, http.MethodPost, "/packages/acme/themes/pin", nil, http.StatusOK)
		}, "package acme/themes 1.0.0 is pinned, so it keeps its files"},
		"from another registry": {func(t *testing.T, h trustHarness) {
			h.installThemes(t, "1.0.0")
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			build := newBundledBuild(t)
			build.ship("Dusk")
			home := newVersionedRegistry(t)
			home.publish("1.0.0")
			cores := newBuildCores(t, build, homeRegistry(home))
			h := cores.start(build.digest)
			tc.install(t, h)
			before := h.themes(t)
			cores.waitFollowed(build.digest)

			build.ship("Dawn")
			logged := captureCoreLog(t)
			h = cores.start(build.digest)
			cores.waitFollowed(build.digest)
			after := h.themes(t)
			if after.SHA256 != before.SHA256 || after.Fingerprint != before.Fingerprint || after.Pinned != before.Pinned {
				t.Errorf("after the new build: %+v, want it untouched (%+v)", after, before)
			}
			if !strings.Contains(logged.String(), tc.logs) || strings.Contains(logged.String(), "could not take") {
				t.Errorf("log %q, want %q and no attempt to change the package", logged, tc.logs)
			}
		})
	}
}

func TestABuildWhoseBundledPackagesDoNotMatchItsDigestChangesNoPackage(t *testing.T) {
	for name, digest := range map[string]string{"other digest": strings.Repeat("0", 64), "no digest": ""} {
		t.Run(name, func(t *testing.T) {
			build := newBundledBuild(t)
			build.ship("Dusk")
			cores := newBuildCores(t, build, map[string]any{})
			h := cores.start(build.digest)
			before := installBundledThemes(t, h)
			cores.waitFollowed(build.digest)
			first := build.digest

			build.revoked = true
			build.ship("Dawn")
			logged := captureCoreLog(t)
			h = cores.start(digest)
			if digest != "" {
				waitUntil(t, "core to say the bundled packages do not match", func() bool {
					return strings.Contains(logged.String(), "are not the ones this pluxy was built with")
				})
			}
			if p := h.themes(t); p.SHA256 != before.SHA256 || p.Fingerprint != before.Fingerprint || !p.Enabled || p.Revoked != "" {
				t.Errorf("an index the build does not vouch for changed the package: %+v", p)
			}
			if got := cores.followed(); got != first {
				t.Errorf("state/%s records %q after a build it could not follow", bundledFileName, got)
			}
		})
	}
}

func TestABuildIsFollowedAgainAtTheNextStartWhenAPackageCouldNotTakeItsFiles(t *testing.T) {
	build := newBundledBuild(t)
	build.ship("Dusk")
	cores := newBuildCores(t, build, map[string]any{})
	h := cores.start(build.digest)
	before := installBundledThemes(t, h)
	cores.waitFollowed(build.digest)
	first := build.digest

	build.ship("Dawn")
	archive := filepath.Join(build.dir, "themes.tar.gz")
	kept, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(archive); err != nil {
		t.Fatal(err)
	}
	logged := captureCoreLog(t)
	h = cores.start(build.digest)
	waitUntil(t, "core to say the package keeps its files", func() bool {
		return strings.Contains(logged.String(), "could not take the files this pluxy comes with")
	})
	if p := h.themes(t); p.SHA256 != before.SHA256 || !p.Enabled {
		t.Errorf("after a failed follow: %+v, want the files it had, still on", p)
	}
	if got := cores.followed(); got != first {
		t.Errorf("state/%s records %q though a package did not take the build's files", bundledFileName, got)
	}

	writeTestFile(t, archive, string(kept))
	h = cores.start(build.digest)
	waitUntil(t, "the package to take the build's files at the next start", func() bool { return h.themes(t).SHA256 == build.sha256 })
	cores.waitFollowed(build.digest)
}

func TestFollowingABuildTakesRevocationsOnlyFromTheIndexTheBuildVouchesFor(t *testing.T) {
	build := newBundledBuild(t)
	build.ship("Dusk")
	cores := newBuildCores(t, build, map[string]any{})
	h := cores.start(build.digest)
	installBundledThemes(t, h)
	cores.waitFollowed(build.digest)

	build.ship("Dawn")
	in := h.c.installer(h.c.Config())
	ix, err := packages.ReadIndex(context.Background(), in.Client, in.Registries[len(in.Registries)-1], packages.Verifier{BundledDigest: build.digest})
	if err != nil || !ix.Trust().Bundled {
		t.Fatalf("reading the build's index: %v, trust %+v", err, ix.Trust())
	}
	build.revoked = true
	build.ship("Dawn")
	if h.c.followBuildFor(context.Background(), in, ix, "acme/themes") {
		t.Error("the follow reported the package settled although the index changed under it")
	}
	if p := h.themes(t); !p.Enabled || p.Revoked != "" {
		t.Errorf("an index read during the follow that the build does not vouch for changed the package: %+v", p)
	}
}

func TestABuildWhoseRevocationCouldNotBeRecordedIsFollowedAgainAtTheNextStart(t *testing.T) {
	for name, tc := range map[string]struct {
		version, failed string
		recorded        func(p management.Package) bool
	}{
		"of the installed version": {"1.0.0", "disabling it failed", func(p management.Package) bool { return !p.Enabled && p.Revoked != "" }},
		"of the previous version only": {"1.0.1", "recording it failed", func(p management.Package) bool {
			return p.Enabled && p.Revoked == "" && p.Previous != nil && p.Previous.Version == "1.0.0" && p.Previous.Revoked != ""
		}},
	} {
		t.Run(name, func(t *testing.T) {
			build := newBundledBuild(t)
			build.ship("Dusk")
			cores := newBuildCores(t, build, map[string]any{})
			h := cores.start(build.digest)
			installBundledThemes(t, h)
			cores.waitFollowed(build.digest)
			if tc.version != "1.0.0" {
				build.version = tc.version
				build.ship("Dusk")
				h = cores.start(build.digest)
				cores.waitFollowed(build.digest)
				if p := h.themes(t); p.Version != tc.version || p.Previous == nil {
					t.Fatalf("after following %s: %+v", tc.version, p)
				}
			}
			first := build.digest

			build.revoked = true
			build.ship("Dusk")
			cores.cur.Stop()
			cores.cur = nil
			if err := os.RemoveAll(filepath.Join(cores.pkgDir, ".staging")); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(cores.pkgDir, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(cores.pkgDir, 0o755) })
			logged := captureCoreLog(t)
			cores.start(build.digest)
			waitUntil(t, "core to say the revocation could not be recorded", func() bool {
				return strings.Contains(logged.String(), tc.failed)
			})
			cores.cur.Stop()
			cores.cur = nil
			if got := cores.followed(); got != first {
				t.Errorf("state/%s records %q though the build's revocation was not recorded", bundledFileName, got)
			}

			if err := os.Chmod(cores.pkgDir, 0o755); err != nil {
				t.Fatal(err)
			}
			h = cores.start(build.digest)
			cores.waitFollowed(build.digest)
			if p := h.themes(t); !tc.recorded(p) {
				t.Errorf("at the next start: %+v, want the build's revocation recorded", p)
			}
		})
	}
}
