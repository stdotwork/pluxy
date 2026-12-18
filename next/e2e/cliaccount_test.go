package e2e

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func runCLIStdin(t *testing.T, env []string, stdin string, args ...string) cliResult {
	t.Helper()
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), args...)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return cliResult{stdout.String(), stderr.String(), code}
}

func TestCLIAccountCommands(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/account", "0.1.0")
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{}},
	})
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}

	deadline := time.Now().Add(15 * time.Second)
	for {
		r := runCLI(t, env, "account", "methods")
		if r.code == 0 && strings.Contains(r.stdout, "test/account") && strings.Contains(r.stdout, "browser") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the extension never offered a sign-in: %s", r)
		}
		time.Sleep(50 * time.Millisecond)
	}

	const id = "e2e-account"
	r := runCLIStdin(t, env, "", "account", "add", "test/account", "--id", id, "--method", "browser",
		"--input", "redirect_url=https://localhost:1455/auth/callback?code=ok")
	if r.code != 0 || !strings.Contains(r.stdout, "account Test account ("+id+") added") ||
		!strings.Contains(r.stderr, "https://login.example.test/authorize") {
		t.Fatalf("account add: %s", r)
	}

	r = runCLI(t, env, "account", "list")
	if r.code != 0 || !strings.Contains(r.stdout, id) || !strings.Contains(r.stdout, "Test account") || !strings.Contains(r.stdout, "NAME") {
		t.Fatalf("account list after adding: %s", r)
	}

	if r := runCLI(t, env, "account", "set", id, "label=Jane's laptop"); r.code != 0 || !strings.Contains(r.stdout, "account Jane's laptop ("+id+") changed") {
		t.Fatalf("account set label: %s", r)
	}
	if r := runCLI(t, env, "account", "list"); r.code != 0 || !strings.Contains(r.stdout, "Jane's laptop") {
		t.Fatalf("account list after renaming: %s", r)
	}

	if r := runCLI(t, env, "account", "refresh", id); r.code != 0 || !strings.Contains(r.stdout, "account Jane's laptop ("+id+") refreshed") {
		t.Fatalf("account refresh: %s", r)
	}

	if r := runCLI(t, env, "account", "clear", id); r.code != 0 || !strings.Contains(r.stdout, "account Jane's laptop ("+id+"): 0 cooldowns cleared") {
		t.Fatalf("account clear: %s", r)
	}

	r = runCLI(t, env, "account", "quota", id)
	if r.code != 0 || !strings.Contains(r.stdout, "58% left") || !strings.Contains(r.stdout, "Test plan") ||
		strings.Contains(r.stdout, "used_percent") {
		t.Fatalf("account quota: %s", r)
	}

	if r := runCLI(t, env, "account", "remove", id); r.code != 0 || !strings.Contains(r.stdout, "account "+id+" removed") {
		t.Fatalf("account remove: %s", r)
	}
	if r := runCLI(t, env, "account", "list"); r.code != 0 || strings.Contains(r.stdout, id) {
		t.Fatalf("account list after removing: %s", r)
	}
}
