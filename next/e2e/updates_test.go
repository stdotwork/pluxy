package e2e

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

const updaterID = "test/updater"

type updaterRelease struct {
	version string
	crashes bool
}

func updaterArchive(t *testing.T, r updaterRelease) []byte {
	t.Helper()
	prog, err := os.ReadFile(filepath.Join(binDir, testenv.Exe("testext")))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := json.Marshal(map[string]any{"manifest_version": 0, "id": updaterID, "version": r.version, "title": "Updater",
		"protocol": []int{0}, "programs": map[string]string{platform: testenv.Exe("testext")}})
	files := []struct {
		name string
		mode int64
		body []byte
	}{{"pluxy-extension.json", 0o644, m}, {testenv.Exe("testext"), 0o755, prog}}
	if r.crashes {
		files = append(files, struct {
			name string
			mode int64
			body []byte
		}{"crash-on-call", 0o644, nil})
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: f.mode, Size: int64(len(f.body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.body); err != nil {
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

func publishUpdater(t *testing.T, pack, key, dir string, releases ...updaterRelease) string {
	t.Helper()
	var listed []any
	for _, r := range releases {
		name := "updater-" + r.version + ".tar.gz"
		arc := updaterArchive(t, r)
		if err := os.WriteFile(filepath.Join(dir, name), arc, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(arc)
		listed = append(listed, map[string]any{"version": r.version, "protocol": []int{0},
			"artifacts": map[string]any{platform: map[string]any{"url": name, "sha256": hex.EncodeToString(sum[:]), "size": len(arc)}}})
	}
	index := filepath.Join(dir, "index.json")
	b, _ := json.Marshal(map[string]any{"registry_version": 1, "packages": map[string]any{updaterID: map[string]any{
		"title": "Updater", "kind": "provider", "tier": "verified", "permissions": []string{}, "releases": listed}}})
	if err := os.WriteFile(index, b, 0o644); err != nil {
		t.Fatal(err)
	}
	runTool(t, pack, "-sign", index, "-sign-key", key)
	return index
}

func updaterRow(t *testing.T, env []string) string {
	t.Helper()
	r := runCLI(t, env, "ext", "list")
	if r.code != 0 {
		t.Fatalf("ext list: %s", r)
	}
	return lineWith(r.stdout, updaterID)
}

func TestUpdateFromASignedRegistryAndRollBackAfterACrash(t *testing.T) {
	t.Parallel()
	pack := buildPackTool(t)
	work := t.TempDir()
	keyBase := filepath.Join(work, "test")
	runTool(t, pack, "-keygen", keyBase)
	registry := t.TempDir()
	v1, v2, v3 := updaterRelease{version: "1.0.0"}, updaterRelease{version: "2.0.0"}, updaterRelease{version: "3.0.0", crashes: true}
	index := publishUpdater(t, pack, keyBase+".key", registry, v1)

	cfg := trustCoreConfig(t, map[string]any{"name": "test", "url": index})
	cfg["extensions"] = map[string]any{updaterID: map[string]any{
		"accounts": []any{map[string]any{"id": "acct"}},
		"restart":  map[string]any{"quarantine_after": 1, "backoff_ms": 50},
	}}
	base, _, logs := runCoreArgs(t, cfg)
	env := trustCLIEnv(base)
	if r := runCLI(t, env, "ext", "keys", "add", "test", keyBase+".pub"); r.code != 0 {
		t.Fatalf("ext keys add: %s", r)
	}
	if r := runCLI(t, env, "ext", "install", updaterID); r.code != 0 || !strings.Contains(r.stdout, "1.0.0 installed from registry test") || !strings.Contains(r.stdout, "Verified by test") {
		t.Fatalf("ext install: %s", r)
	}
	if body := askOK(t, base, "fake-model"); !strings.Contains(body, "v=1.0.0") {
		t.Fatalf("1.0.0 answered %s", body)
	}
	if r := runCLI(t, env, "ext", "update", "--check"); r.code != 0 || lineWith(r.stdout, updaterID) != "" || !strings.Contains(r.stdout, "No updates") {
		t.Fatalf("ext update --check with nothing newer: %s", r)
	}

	publishUpdater(t, pack, keyBase+".key", registry, v2, v1)
	r := runCLI(t, env, "ext", "update", "--check")
	if row := lineWith(r.stdout, updaterID); r.code != 0 || !strings.Contains(row, "1.0.0") || !strings.Contains(row, "2.0.0") || !strings.Contains(row, "Verified by test") {
		t.Fatalf("ext update --check after publishing 2.0.0: %s", r)
	}
	if row := updaterRow(t, env); !strings.Contains(row, "(update: 2.0.0)") {
		t.Errorf("ext list with 2.0.0 offered: %q", row)
	}
	if r := runCLI(t, env, "ext", "update"); r.code != 0 || !strings.Contains(r.stdout, updaterID+" 2.0.0 installed from registry test") {
		t.Fatalf("ext update to 2.0.0: %s", r)
	}
	if body := askOK(t, base, "fake-model"); !strings.Contains(body, "v=2.0.0") {
		t.Fatalf("after the update the provider answered %s", body)
	}
	if pkgs := installedPackages(t, base); len(pkgs) != 1 || pkgs[0].Version != "2.0.0" || pkgs[0].Previous == nil || pkgs[0].Previous.Version != "1.0.0" {
		t.Fatalf("after the update: %+v", pkgs)
	}

	publishUpdater(t, pack, keyBase+".key", registry, v3, v2, v1)
	if r := runCLI(t, env, "ext", "update", updaterID); r.code != 0 || !strings.Contains(r.stdout, updaterID+" 3.0.0 installed") {
		t.Fatalf("ext update to 3.0.0: %s", r)
	}
	if code, body := ask(t, base, "fake-model"); code == 200 {
		t.Fatalf("3.0.0 answered %d %s, want it to crash", code, body)
	}
	logs.waitFor(t, "rolled back from 3.0.0 to 2.0.0")
	var row string
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if row = updaterRow(t, env); strings.Contains(row, "rolled back") || time.Now().After(deadline) {
			break
		}
	}
	for _, want := range []string{"2.0.0", "rolled back from 3.0.0", "quarantined", "1 crash in a row"} {
		if !strings.Contains(row, want) {
			t.Errorf("ext list after the crash: %q, want it to say %q", row, want)
		}
	}
	if strings.Contains(row, "update: 3.0.0") {
		t.Errorf("ext list after the rollback offers the version that crashed again: %q", row)
	}
	if r := runCLI(t, env, "ext", "update", "--check"); r.code != 0 || lineWith(r.stdout, updaterID) != "" {
		t.Errorf("ext update --check after the rollback: %s", r)
	}
	if body := askOK(t, base, "fake-model"); !strings.Contains(body, "v=2.0.0") {
		t.Errorf("after the rollback the provider answered %s", body)
	}
}
