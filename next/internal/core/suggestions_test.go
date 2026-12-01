package core

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/packages"
	"github.com/stdotwork/pluxy/next/management"
)

func writeIndex(t *testing.T, path string, pkgs map[string][2]any, revoked ...string) string {
	t.Helper()
	out := map[string]any{}
	for id, p := range pkgs {
		out[id] = map[string]any{"title": p[0], "summary": "About " + p[0].(string) + ".", "kinds": []string{"rules"}, "suggest": p[1],
			"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{"url": "x.tar.gz", "sha256": strings.Repeat("a", 64), "size": 10}}}}}
	}
	doc := map[string]any{"registry_version": 1, "packages": out, "revoked": []any{}}
	for _, id := range revoked {
		doc["revoked"] = append(doc["revoked"].([]any), map[string]any{"id": id, "versions": []string{"*"}, "reason": "It leaks keys."})
	}
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func suggestCore(t *testing.T) (*Core, string) {
	t.Helper()
	dir := t.TempDir()
	home := []string{"home.card"}
	testIndex := filepath.Join(dir, "test.json")
	writeIndex(t, testIndex, map[string][2]any{
		"acme/alpha":   {"Alpha", []string{"home.card", "extension.detail"}},
		"acme/gamma":   {"Gamma", home},
		"pluxy/dup":    {"Dup", home},
		"acme/revoked": {"Revoked", home},
		"acme/other":   {"Other", []string{"usage.chart"}},
	}, "acme/revoked")
	bundled := filepath.Join(dir, "bundled.json")
	digest := writeIndex(t, bundled, map[string][2]any{
		"pluxy/zeta": {"Zeta", home},
		"pluxy/beta": {"beta", home},
		"pluxy/dup":  {"Dup bundled", home},
	})
	cfg, _ := json.Marshal(map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{"fake-client-key-1"}, "management_key": "mgmt-key",
		"packages": map[string]any{"dir": filepath.Join(dir, "packages"), "registries": []any{
			map[string]any{"name": "test", "url": testIndex},
			map[string]any{"name": "gone", "url": filepath.Join(dir, "missing.json")},
		}},
	})
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, Bundled: bundled, BundledDigest: digest})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, testIndex
}

func suggested(r management.PiecesReply) []string {
	var out []string
	for _, s := range r.Suggestions {
		out = append(out, s.ID+" "+s.Registry+" "+s.Tier)
	}
	return out
}

func TestSuggestionsComeFromEveryRegistryInOrder(t *testing.T) {
	c, _ := suggestCore(t)
	r := readPiecesReply(t, c, "slot=home.card")
	want := []string{"pluxy/beta bundled bundled", "pluxy/zeta bundled bundled", "acme/alpha test unverified"}
	if got := suggested(r); !reflect.DeepEqual(got, want) || r.More != 2 {
		t.Errorf("home.card suggests %q and %d more, want %q and 2 more (acme/gamma and pluxy/dup from test, once)", got, r.More, want)
	}
	if s := r.Suggestions[0]; s.Title != "beta" || s.Summary != "About beta." || s.Version != "1.0.0" || s.Signer != "" {
		t.Errorf("the first suggestion is %+v", s)
	}
	if s := r.Suggestions[0]; s.SHA256 != strings.Repeat("a", 64) || !reflect.DeepEqual(s.Kinds, []string{"rules"}) || s.Notice != "" {
		t.Errorf("the bundled suggestion carries %+v, want its archive's sha256, its kinds and no notice", s)
	}
	if s := r.Suggestions[2]; s.Notice != packages.UnverifiedNotice || s.Permissions == nil {
		t.Errorf("the unverified suggestion carries %+v, want the gate's notice and its permissions", s)
	}
	if r.RegistriesRead != 2 {
		t.Errorf("registries_read = %d, want 2 (test and bundled; gone fails)", r.RegistriesRead)
	}
	if !strings.Contains(r.SuggestionsError, "gone") {
		t.Errorf("suggestions_error = %q, want the gone registry's error", r.SuggestionsError)
	}
	if r := readPiecesReply(t, c, "slot=extension.detail"); len(r.Suggestions) != 0 || r.More != 0 || r.SuggestionsError != "" {
		t.Errorf("extension.detail suggests %+v", r)
	}
	if r := readPiecesReply(t, c, "slot=usage.chart"); !reflect.DeepEqual(suggested(r), []string{"acme/other test unverified"}) || r.More != 0 {
		t.Errorf("usage.chart suggests %q and %d more", suggested(r), r.More)
	}
	if r := readPiecesReply(t, c, "slot=home.card&package=acme/gamma"); !reflect.DeepEqual(suggested(r), []string{"acme/gamma test unverified"}) || r.More != 0 {
		t.Errorf("package=acme/gamma suggests %q and %d more", suggested(r), r.More)
	}
	if r := readPiecesReply(t, c, "slot=home.card&package=acme/revoked"); len(r.Suggestions) != 0 || r.More != 0 {
		t.Errorf("a revoked package is suggested: %+v", r.Suggestions)
	}
	if r := readPiecesReply(t, c, "slot=home.card&package=pluxy/dup"); !reflect.DeepEqual(suggested(r), []string{"pluxy/dup test unverified"}) {
		t.Errorf("pluxy/dup is suggested as %q, want the first registry's", suggested(r))
	}
}

func TestSuggestionsAreCachedUntilAPackageIsInstalledOrRemoved(t *testing.T) {
	c, testIndex := suggestCore(t)
	sub := c.Events().Subscribe([]string{management.EventPiecesChanged}, "")
	defer sub.Close()
	readPiecesReply(t, c, "slot=home.card")
	writeIndex(t, testIndex, map[string][2]any{
		"acme/aardvark": {"Aardvark", []string{"home.card"}},
		"acme/alpha":    {"Alpha", []string{"home.card"}},
		"acme/gamma":    {"Gamma", []string{"home.card"}},
		"pluxy/dup":     {"Dup", []string{"home.card"}},
	})
	if r := readPiecesReply(t, c, "slot=home.card"); slicesHas(suggested(r), "acme/aardvark") || r.More != 2 {
		t.Errorf("a second read went back to the registry: %q and %d more", suggested(r), r.More)
	}
	zeta := packageFolder(t, `{"manifest_version": 2, "id": "pluxy/zeta", "version": "1.0.0", "title": "Zeta", "summary": "Hides keys.",
	"contributes": {"rules": [{"id": "mask", "phase": "request", "match": "sk-z-[0-9]{10}", "replace": "[x]", "on_error": "pass"}]}}`)
	installFolder(t, c, zeta, false)
	if got := nextPiecesChanged(t, sub, 10*time.Second); !reflect.DeepEqual(got, []string{"home.card"}) {
		t.Errorf("installing a package suggested on home.card announced %q, want home.card", got)
	}
	want := []string{"pluxy/beta bundled bundled", "acme/aardvark test unverified", "acme/alpha test unverified"}
	if r := readPiecesReply(t, c, "slot=home.card"); !reflect.DeepEqual(suggested(r), want) || r.More != 2 {
		t.Errorf("after the install home.card suggests %q and %d more, want %q and 2 more", suggested(r), r.More, want)
	}
	if err := c.RemovePackage("pluxy/zeta", false); err != nil {
		t.Fatal(err)
	}
	if got := nextPiecesChanged(t, sub, 10*time.Second); !reflect.DeepEqual(got, []string{"home.card"}) {
		t.Errorf("removing it announced %q, want home.card", got)
	}
	if r := readPiecesReply(t, c, "slot=home.card"); !slicesHas(suggested(r), "pluxy/zeta bundled bundled") {
		t.Errorf("after the removal home.card suggests %q, want pluxy/zeta again", suggested(r))
	}
}

func slicesHas(list []string, prefix string) bool {
	for _, s := range list {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
