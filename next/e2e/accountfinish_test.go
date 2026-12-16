package e2e

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func runShown(t *testing.T, env []string, args ...string) cliResult {
	t.Helper()
	r := runCLIStdin(t, env, "", args...)
	t.Logf("pluxy %s\nexit %d\nstdout:\n%sstderr:\n%s", strings.Join(args, " "), r.code, r.stdout, r.stderr)
	return r
}

func waitMethods(t *testing.T, env []string, extension string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		r := runCLI(t, env, "account", "methods")
		if r.code == 0 && strings.Contains(r.stdout, extension) && strings.Contains(r.stdout, "browser") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never offered a sign-in: %s", extension, r)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func leftWaiting(t *testing.T, r cliResult) mgmt.Login {
	t.Helper()
	var reply mgmt.LoginReply
	if err := json.Unmarshal([]byte(r.stdout), &reply); err != nil || r.code != 7 || reply.Login.ID == "" || reply.Login.Prompt == nil || reply.Login.Prompt.URL == "" {
		t.Fatalf("--no-wait --json: %v: %s", err, r)
	}
	if !reply.Login.FromThisComputer || !strings.Contains(r.stderr, "finish it with: pluxy account finish "+reply.Login.ID+` --input redirect_url="`) {
		t.Fatalf("--no-wait --json: %s", r)
	}
	return reply.Login
}

func accountShows(t *testing.T, env []string, id string) {
	t.Helper()
	if r := runShown(t, env, "account", "list"); r.code != 0 || !strings.Contains(r.stdout, id) {
		t.Fatalf("account list: %s", r)
	}
}

func TestCLIAccountAddNoWaitThenFinish(t *testing.T) {
	t.Parallel()
	pkg := testPackageID(t, "test/account", "0.1.0")
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension":       map[string]any{"manifest": filepath.Join(pkg, "pluxy-extension.json"), "accounts": []any{}},
	})
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	waitMethods(t, env, "test/account")

	const id = "added-later"
	login := leftWaiting(t, runShown(t, env, "account", "add", "test/account", "--id", id, "--method", "browser", "--no-wait", "--json"))
	r := runShown(t, env, "account", "finish", login.ID, "--input", "redirect_url=https://localhost:1455/auth/callback?code=ok")
	if r.code != 0 || !strings.Contains(r.stdout, "("+id+") added") {
		t.Fatalf("account finish: %s", r)
	}
	accountShows(t, env, id)

	if r := runShown(t, env, "account", "finish", "login-999"); r.code != 5 || !strings.Contains(r.stderr, "no such sign-in") {
		t.Fatalf("account finish of an unknown sign-in: %s", r)
	}
}

func TestCLIAccountFinishWithAProviderExtension(t *testing.T) {
	t.Parallel()
	srv := claudetest.New(t)
	base := startClaudeCore(t)
	env := []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}
	waitMethods(t, env, "pluxy/claude")

	const id = "claude-later"
	var started mgmt.LoginReply
	if code := manage(t, base, "POST", "/accounts", map[string]any{"id": id, "method": "subscription", "settings": srv.Settings("")}, &started); code != http.StatusAccepted || started.Login.Prompt == nil {
		t.Fatalf("starting the sign-in: %d %+v", code, started.Login)
	}
	r := runShown(t, env, "account", "finish", started.Login.ID, "--input", "redirect_url="+claudetest.SignIn(t, started.Login.Prompt.URL))
	if r.code != 0 || !strings.Contains(r.stdout, "added") {
		t.Fatalf("account finish: %s", r)
	}
	accountShows(t, env, id)

	login := leftWaiting(t, runShown(t, env, "account", "login", id, "--method", "subscription", "--no-wait", "--json"))
	if r := runShown(t, env, "account", "finish", login.ID, "--no-wait"); r.code != 7 {
		t.Fatalf("account finish --no-wait before the paste: %s", r)
	}
	redirect := claudetest.SignIn(t, login.Prompt.URL)
	r = runShown(t, env, "account", "finish", login.ID, "--input", "redirect_url="+redirect)
	if r.code != 0 || !strings.Contains(r.stdout, "signed in again") {
		t.Fatalf("account finish after account login: %s", r)
	}
}
