package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAFolderConfigIsNamedOnlyWhenItIsASmallPluxyConfigFile(t *testing.T) {
	h := newTestHome(t)
	writeConfig(t, h.homeCfg, 18441, "fake-home-key")
	dir := emptyFolder(t)
	folderCfg := filepath.Join(dir, "config.json")
	for name, body := range map[string]string{
		"an empty file": ``,
		"JSONC":         "// pluxy\n{\"listen\":\"127.0.0.1:18442\"}",
		"a JSON array":  `[{"listen":"127.0.0.1:18442"}]`,
		"plain text":    `listen = 127.0.0.1:18442`,
		"a web app's":   `{"name":"my-web-app"}`,
		"too large":     `{"listen":"127.0.0.1:18442","pad":"` + strings.Repeat("x", maxFolderConfig) + `"}`,
	} {
		if err := os.WriteFile(folderCfg, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := ignoredFolderConfig(h.homeCfg); got != "" {
			t.Errorf("%s was named as an ignored pluxy config: %q", name, got)
		}
		os.Remove(folderCfg)
	}

	if err := os.Mkdir(folderCfg, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := ignoredFolderConfig(h.homeCfg); got != "" {
		t.Errorf("a folder named config.json was named as an ignored pluxy config: %q", got)
	}
	os.Remove(folderCfg)

	if err := os.WriteFile(folderCfg, []byte("\xef\xbb\xbf"+`{"listen":"127.0.0.1:18442"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := ignoredFolderConfig(h.homeCfg); got != folderCfg {
		t.Errorf("a pluxy config with a byte order mark: ignoredFolderConfig = %q, want %q", got, folderCfg)
	}
}

func TestAStatusNoteNamesTheFolderConfigWhenTheKeyIsHomesLocalKey(t *testing.T) {
	var n int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		w.Write([]byte(`{"version":"dev"}`))
	}))
	t.Cleanup(srv.Close)
	h := newTestHome(t)
	home := hashedConfig(t, "127.0.0.1:18443", "fake-home-key")
	h.homeCfg = home
	h.env["PLUXY_HOME"] = filepath.Dir(home)
	writeLocalKey(t, home, "fake-local-key")
	dir := emptyFolder(t)
	writeConfig(t, filepath.Join(dir, "config.json"), 18444, "fake-folder-key")
	var out, errOut bytes.Buffer
	code := runCLIWithInput([]string{"status", "--verbose", "--url", srv.URL}, strings.NewReader(""), &out, &errOut, h.getenv, false)
	if code != exitOK || n != 1 {
		t.Fatalf("status --verbose --url: %d, %d requests, %q", code, n, errOut.String())
	}
	mustContain(t, "status --verbose --url", errOut.String(), filepath.Join(dir, "config.json")+", in this folder, was not read: pass --config config.json to use it")
}
