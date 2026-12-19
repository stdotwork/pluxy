//go:build !windows

package catalogue

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

func TestRefreshSavesTheCatalogueOwnerOnly(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	path := filepath.Join(dir, "catalogue.json")
	cat := New(Options{StatePath: path, Client: &http.Client{Transport: &numberedSource{}}})
	if err := cat.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		path string
		want os.FileMode
	}{
		{"state folder", dir, 0o700},
		{"catalogue file", path, 0o600},
	} {
		info, err := os.Stat(tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != tc.want {
			t.Errorf("%s mode = %o, want %o", tc.name, got, tc.want)
		}
	}
	leftovers, err := filepath.Glob(filepath.Join(dir, ".*"))
	if err != nil || len(leftovers) != 0 {
		t.Errorf("temporary files left in %s: %v %v", dir, leftovers, err)
	}
}
