package selfupdate

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallerAndUpdaterAgreeOnRelease(t *testing.T) {
	root := filepath.Join("..", "..")
	version := func(file string) string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(root, "desktop", file))
		if err != nil {
			t.Fatal(err)
		}
		var data map[string]any
		if err := json.Unmarshal(raw, &data); err != nil {
			t.Fatal(err)
		}
		v, _ := data["version"].(string)
		if !ReleaseVersion(v) {
			t.Fatalf("%s: invalid release version %q", file, v)
		}
		return v
	}
	version("src-tauri/tauri.conf.json")
	core := version("core-release.json")
	want, err := NewClient().download(core, SumsName)
	if err != nil {
		t.Fatal(err)
	}

	home := t.TempDir()
	curl := "#!/bin/sh\nprintf '%s\\n' \"$@\" >&2\nexit 1\n"
	if err := os.WriteFile(filepath.Join(home, "curl"), []byte(curl), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "sh", filepath.Join(root, "install.sh"),
		"--version", core, "--no-service", "--public-key", "fixture",
		"--bin-dir", filepath.Join(home, "bin"), "--data-dir", filepath.Join(home, "data"))
	cmd.Env = []string{"HOME=" + home, "TMPDIR=" + home, "PATH=" + home + ":/usr/bin:/bin"}
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "\n"+want+"\n") {
		t.Fatalf("want a failed download of %s, got %v: %s", want, err, out)
	}
}
