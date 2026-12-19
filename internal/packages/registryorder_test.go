package packages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func registryWithoutTheExtension(t *testing.T) string {
	t.Helper()
	listing := localRegistry(t, archive(t, good()), nil)
	b, err := os.ReadFile(listing)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "index.json")
	if err := os.WriteFile(other, []byte(strings.ReplaceAll(string(b), "test/ext", "test/other")), 0o644); err != nil {
		t.Fatal(err)
	}
	return other
}

func fetchFromRegistries(t *testing.T, registries ...Registry) (*Staged, error) {
	t.Helper()
	in, _ := installer(t, "")
	in.Registries = registries
	return in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceRegistry, ID: "test/ext"}})
}

func TestAnUnreadableRegistryStopsTheLookupInsteadOfFallingThrough(t *testing.T) {
	second := localRegistry(t, archive(t, good()), nil)
	missing := filepath.Join(t.TempDir(), "gone.json")
	s, err := fetchFromRegistries(t, Registry{Name: "first", URL: missing}, Registry{Name: "second", URL: second})
	if err == nil {
		s.Discard()
		t.Fatalf("a package listed by the second registry was installed with the first unreadable (from %s)", s.Registry)
	}
	if !strings.Contains(err.Error(), "registry first") {
		t.Errorf("the error does not name the unreadable registry: %v", err)
	}
	if errors.Is(err, ErrNotFound) {
		t.Errorf("an unreadable registry was reported as one that does not list the package: %v", err)
	}
}

func TestARegistryThatDoesNotListThePackageLetsTheLookupGoOn(t *testing.T) {
	second := localRegistry(t, archive(t, good()), nil)
	s, err := fetchFromRegistries(t, Registry{Name: "first", URL: registryWithoutTheExtension(t)}, Registry{Name: "second", URL: second})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Discard()
	if s.Registry != "second" {
		t.Errorf("installed from registry %q, want second", s.Registry)
	}
}
