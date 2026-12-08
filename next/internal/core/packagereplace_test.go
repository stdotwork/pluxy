package core

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/packages"
)

func archiveOf(t *testing.T, files []struct {
	name, body string
	mode       int64
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFailedSameVersionReplaceKeepsTheInstalledCopy(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","packages":{"dir":` +
		string(installBody(t, filepath.Join(dir, "packages"))) + `}}`
	h, cfgPath := startManagementCore(t, cfg)
	const local = "127.0.0.1:1"
	if rec := manageFrom(h, local, http.MethodPost, "/packages/upload?enable=false&allow_unverified=true", themeArchive(t)); rec.Code != http.StatusOK {
		t.Fatalf("first upload: %d %s", rec.Code, rec.Body)
	}
	dawn := archiveOf(t, []struct {
		name, body string
		mode       int64
	}{
		{"pluxy-extension.json", sourceTheme, 0o644},
		{"themes/dusk.json", `{"name": "Dawn"}`, 0o644},
		{"themes/extra.json", `{"name": "Extra"}`, 0o644},
	})
	pkgDir := filepath.Join(dir, "packages")
	installed := func() string {
		t.Helper()
		st, _, err := packages.LoadState(pkgDir)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(st["acme/themes"].Dir(pkgDir), "themes")
	}
	themeName := func() string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(installed(), "dusk.json"))
		if err != nil {
			t.Fatalf("the installed copy: %v", err)
		}
		return string(b)
	}

	if err := os.WriteFile(cfgPath, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := manageFrom(h, local, http.MethodPost, "/packages/upload?enable=false&replace=true&allow_unverified=true", dawn)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("replacing it while the config file does not load: %d %s, want 422", rec.Code, rec.Body)
	}
	if got := themeName(); got != `{"name": "Dusk"}` {
		t.Errorf("after the failed replacement the installed theme is %s, want the copy installed before", got)
	}
	if _, err := os.Stat(filepath.Join(installed(), "extra.json")); !os.IsNotExist(err) {
		t.Errorf("the failed replacement's files are left in the installed copy: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(pkgDir, "acme", "themes", "*", "themes", "extra.json")); len(left) != 0 {
		t.Errorf("the failed replacement's files are left in %v", left)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "packages", ".staging")); len(left) != 0 {
		t.Errorf("staging folder after the failed replacement: %v", left)
	}

	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec := manageFrom(h, local, http.MethodPost, "/packages/upload?enable=false&replace=true&allow_unverified=true", dawn); rec.Code != http.StatusOK {
		t.Fatalf("replacing it: %d %s", rec.Code, rec.Body)
	}
	if got := themeName(); got != `{"name": "Dawn"}` {
		t.Errorf("after the replacement the installed theme is %s, want the new one", got)
	}
	if copies, _ := filepath.Glob(filepath.Join(pkgDir, "acme", "themes", "*")); len(copies) != 1 {
		t.Errorf("after the replacement the package has the folders %v, want only the new copy's", copies)
	}
	if left, _ := os.ReadDir(filepath.Join(dir, "packages", ".staging")); len(left) != 0 {
		t.Errorf("staging folder after the replacement: %v", left)
	}
}
