//go:build !windows

package examples

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const fakeCodex = `#!/bin/sh
if [ "$1 $2" = "login status" ] && [ $# = 2 ]; then
	[ -e "$CODEX_HOME/auth.json" ] && exit 0
	echo "Not logged in" >&2
	exit 1
fi
echo "home=$CODEX_HOME"
echo "keys=$CODEX_API_KEY$CODEX_ACCESS_TOKEN$CODEX_SQLITE_HOME$OPENAI_API_KEY$OPENAI_BASE_URL"
for arg in "$@"; do echo "arg=$arg"; done
`

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
}

func codexCloud(t *testing.T, home string, env []string, args ...string) (string, error) {
	t.Helper()
	cli := filepath.Join(t.TempDir(), "codex")
	write(t, cli, fakeCodex, 0o700)
	cmd := exec.Command("./codex-cloud", args...)
	cmd.Env = append([]string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "CODEX_CLOUD_CLI=" + cli}, env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestCodexCloudUsesItsOwnFolderAndSignIn(t *testing.T) {
	home := t.TempDir()
	regular, profile := filepath.Join(home, ".codex"), filepath.Join(home, ".codex-cloud")
	const settings = "openai_base_url = \"http://127.0.0.1:7589/v1\"\n"
	write(t, filepath.Join(regular, "config.toml"), settings, 0o600)
	write(t, filepath.Join(regular, "auth.json"), "{}", 0o600)
	inherited := []string{"CODEX_HOME=" + regular, "CODEX_API_KEY=a", "CODEX_ACCESS_TOKEN=b", "CODEX_SQLITE_HOME=c", "OPENAI_API_KEY=d", "OPENAI_BASE_URL=e"}

	out, err := codexCloud(t, home, inherited, "exec", "fix it")
	if err == nil || !strings.Contains(out, "codex-cloud login") || strings.Contains(out, "arg=") {
		t.Fatalf("before a sign-in of its own: %v\n%s", err, out)
	}
	if out, err = codexCloud(t, home, inherited, "login", "--device-auth"); err != nil || out != "home="+profile+"\nkeys=\narg=login\narg=--device-auth\n" {
		t.Fatalf("login: %v\n%s", err, out)
	}
	if info, err := os.Stat(profile); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("the folder that holds the sign-in: %v, %v", info, err)
	}

	write(t, filepath.Join(profile, "auth.json"), "{}", 0o600)
	if out, err = codexCloud(t, home, inherited, "exec", "fix it"); err != nil || out != "home="+profile+"\nkeys=\narg=--cloud\narg=exec\narg=fix it\n" {
		t.Fatalf("exec: %v\n%s", err, out)
	}
	if out, err = codexCloud(t, home, nil); err != nil || out != "home="+profile+"\nkeys=\narg=--cloud\n" {
		t.Fatalf("a session in the terminal: %v\n%s", err, out)
	}
	if got, err := os.ReadFile(filepath.Join(regular, "config.toml")); err != nil || string(got) != settings {
		t.Fatalf("the regular settings: %v\n%s", err, got)
	}
}

func TestCodexCloudRefusesTheRegularFolder(t *testing.T) {
	for _, kind := range []string{"symlink", "same path", "trailing slash"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			regular, profile := filepath.Join(home, ".codex"), filepath.Join(home, ".codex-cloud")
			write(t, filepath.Join(regular, "auth.json"), "{}", 0o600)
			var env []string
			switch kind {
			case "symlink":
				if err := os.Symlink(regular, profile); err != nil {
					t.Fatal(err)
				}
			case "same path":
				env = []string{"CODEX_HOME=" + profile}
			case "trailing slash":
				env = []string{"CODEX_HOME=" + profile + "/"}
			}
			if out, err := codexCloud(t, home, env, "login"); err == nil || strings.Contains(out, "arg=") {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
}

func TestCodexCloudReportsStartupErrors(t *testing.T) {
	home := t.TempDir()
	missing := filepath.Join(home, "missing-codex")
	out, err := codexCloud(t, home, []string{"CODEX_CLOUD_CLI=" + missing}, "exec", "task")
	if err == nil || !strings.Contains(out, missing) || strings.Contains(out, "codex-cloud login") {
		t.Fatalf("missing executable: %v\n%s", err, out)
	}
}

func TestCodexCloudChoosesCLI(t *testing.T) {
	home := t.TempDir()
	launcher, err := os.ReadFile("codex-cloud")
	if err != nil {
		t.Fatal(err)
	}
	packaged := filepath.Join(home, "packaged")
	path := filepath.Join(home, "codex-cloud")
	write(t, path, strings.Replace(string(launcher), "/usr/lib/openai-codex/bin/codex", packaged, 1), 0o700)
	write(t, filepath.Join(home, "codex"), "#!/bin/sh\necho fallback", 0o700)
	check := func(want string) {
		t.Helper()
		cmd := exec.Command(path, "login", "status")
		cmd.Env = []string{"HOME=" + home, "PATH=" + home + ":" + os.Getenv("PATH")}
		if out, err := cmd.CombinedOutput(); err != nil || strings.TrimSpace(string(out)) != want {
			t.Fatalf("want %s: %v\n%s", want, err, out)
		}
	}
	check("fallback")
	write(t, packaged, "#!/bin/sh\necho packaged", 0o700)
	check("packaged")
}
