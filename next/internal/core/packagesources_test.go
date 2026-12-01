package core

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/management"
)

const sourceTheme = `{"manifest_version": 2, "id": "acme/themes", "version": "1.0.0", "title": "Acme themes",
	"summary": "One theme.", "contributes": {"themes": ["themes/*.json"]}}`

func themeFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "themes"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{"pluxy-extension.json": sourceTheme, "themes/dusk.json": `{"name": "Dusk"}`} {
		if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(name)), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func themeArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range []struct{ name, body string }{{"pluxy-extension.json", sourceTheme}, {"themes/dusk.json", `{"name": "Dusk"}`}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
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

func manageFrom(h http.Handler, peer, method, target string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, management.Prefix+target, bytes.NewReader(body))
	req.RemoteAddr = peer
	req.Header.Set("Authorization", "Bearer mgmt-key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func installBody(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLocalSourcesOnlyFromThisMachine(t *testing.T) {
	dir := t.TempDir()
	cfg := `{"listen":"127.0.0.1:0","management_allow_remote":true,"client_keys":["fake-client-key-1"],"management_key":"mgmt-key","packages":{"dir":` +
		string(installBody(t, filepath.Join(dir, "packages"))) + `}}`
	h, _ := startManagementCore(t, cfg)
	folder := themeFolder(t)
	const remote, local = "192.0.2.20:1", "127.0.0.1:1"

	for _, src := range []map[string]any{
		{"kind": "folder", "path": folder},
		{"kind": "git", "url": "https://git.example.com/acme/themes.git"},
		{"kind": "url", "url": filepath.Join(folder, "index.json"), "id": "acme/themes"},
	} {
		rec := manageFrom(h, remote, http.MethodPost, "/packages", installBody(t, map[string]any{"source": src}))
		if rec.Code != http.StatusForbidden || errorCodeOf(t, rec) != "local_only" || !strings.Contains(rec.Body.String(), "/packages/upload") {
			t.Errorf("%v from another machine: %d %s, want 403 local_only pointing at an upload", src, rec.Code, rec.Body)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "packages", "acme")); !os.IsNotExist(err) {
		t.Fatalf("a refused source was installed: %v", err)
	}

	rec := manageFrom(h, remote, http.MethodPost, "/packages", installBody(t, map[string]any{"source": map[string]any{"kind": "url", "url": "https://127.0.0.1:1/index.json", "id": "acme/themes"}}))
	if rec.Code == http.StatusForbidden {
		t.Errorf("an https registry URL from another machine: %d %s, want it tried", rec.Code, rec.Body)
	}
	rec = manageFrom(h, remote, http.MethodPost, "/packages/upload?enable=true&allow_unverified=true", themeArchive(t))
	if rec.Code != http.StatusOK {
		t.Fatalf("upload from another machine: %d %s", rec.Code, rec.Body)
	}
	var reply management.PackageReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if p := reply.Package; p.ID != "acme/themes" || p.Source.Kind != "file" || !p.Enabled || len(p.SHA256) != 64 {
		t.Errorf("uploaded package = %+v", p)
	}

	rec = manageFrom(h, local, http.MethodPost, "/packages", installBody(t, map[string]any{"source": map[string]any{"kind": "folder", "path": folder}, "enable": true, "allow_unverified": true}))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "installed from an uploaded package file") {
		t.Errorf("a folder over an uploaded package: %d %s, want 409 naming the other source", rec.Code, rec.Body)
	}
	rec = manageFrom(h, local, http.MethodPost, "/packages", installBody(t, map[string]any{"source": map[string]any{"kind": "folder", "path": folder}, "enable": true, "replace": true, "allow_unverified": true}))
	if rec.Code != http.StatusOK {
		t.Fatalf("a folder replacing an uploaded package, from this machine: %d %s", rec.Code, rec.Body)
	}
	rec = manageFrom(h, local, http.MethodGet, "/packages", nil)
	var list management.PackagesReply
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Packages) != 1 || list.Packages[0].Source.Kind != "folder" || list.Packages[0].Source.Path != folder {
		t.Errorf("GET /packages = %s, want the package from the folder", rec.Body)
	}
}

func TestInstallRequestShapes(t *testing.T) {
	h, _ := startManagementCore(t, managementTestConfig)
	for _, c := range []struct {
		body string
		code int
	}{
		{`{"id":"acme/x","source":{"kind":"folder","path":"/x"}}`, http.StatusBadRequest},
		{`{"source":{"kind":"ftp"}}`, http.StatusBadRequest},
		{`{"source":{"kind":"folder","path":"relative"}}`, http.StatusBadRequest},
		{`{"source":{"kind":"registry"}}`, http.StatusBadRequest},
		{`{"id":"acme/x"}`, http.StatusNotFound},
		{`{"source":{"kind":"registry","id":"acme/x"}}`, http.StatusNotFound},
	} {
		rec := manageFrom(h, "127.0.0.1:1", http.MethodPost, "/packages", []byte(c.body))
		if rec.Code != c.code {
			t.Errorf("POST /packages %s: %d %s, want %d", c.body, rec.Code, rec.Body, c.code)
		}
	}
	for _, q := range []string{"?enable=yes", "?other=1"} {
		if rec := manageFrom(h, "127.0.0.1:1", http.MethodPost, "/packages/upload"+q, []byte("x")); rec.Code != http.StatusBadRequest {
			t.Errorf("POST /packages/upload%s: %d %s, want 400", q, rec.Code, rec.Body)
		}
	}
}
