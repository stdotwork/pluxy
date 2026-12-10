package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestClientTestCLI(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := isolatedSetupEnv(home, t.TempDir())
	srv := oauthtest.New(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id":         "walk",
				"models":     []string{"claude-sonnet-5-5"},
				"settings":   map[string]string{"base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text")},
			}},
		},
	})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	installClientAddOns(t, base)
	cliEnv := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)

	r := runCLI(t, cliEnv, "client", "connect", "claude-code", "--model", "claude-sonnet-5-5")
	if r.code != 0 {
		t.Fatalf("pluxy client connect claude-code --model claude-sonnet-5-5: %s", r)
	}
	b, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	var settings struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(b, &settings); err != nil {
		t.Fatal(err)
	}
	toolKey := settings.Env["ANTHROPIC_AUTH_TOKEN"]
	if toolKey == "" {
		t.Fatalf("no key in settings.json:\n%s", b)
	}

	r = runCLI(t, cliEnv, "client", "test", "claude-code")
	if r.code != 0 {
		t.Fatalf("pluxy client test claude-code: %s", r)
	}
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "Claude Code: claude-sonnet-5-5 answered in ") || !strings.Contains(lines[0], " s through ") || !strings.HasSuffix(lines[0], ".") || strings.TrimSpace(lines[1]) == "" {
		t.Errorf("unexpected stdout:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, toolKey) {
		t.Errorf("CLI output contains raw client key:\n%s\n%s", r.stdout, r.stderr)
	}

	r = runCLI(t, cliEnv, "client", "test", "claude-code", "--json")
	if r.code != 0 {
		t.Fatalf("pluxy client test claude-code --json: %s", r)
	}
	if strings.Contains(r.stdout, toolKey) {
		t.Errorf("--json output contains raw client key:\n%s", r.stdout)
	}
	var reply mgmt.ClientTestReply
	if err := json.Unmarshal([]byte(r.stdout), &reply); err != nil {
		t.Fatalf("json %q: %v", r.stdout, err)
	}
	if !reply.Result.OK || reply.Result.Tool != "claude-code" || reply.Result.API != "messages" ||
		reply.Result.Model != "claude-sonnet-5-5" || reply.Result.Account == "" || reply.Result.Status != http.StatusOK || reply.Result.Reply == "" {
		t.Errorf("unexpected json result: %+v", reply.Result)
	}

	r = runCLI(t, cliEnv, "client", "test", "claude-code", "--model", "no-such-model")
	if r.code != 1 {
		t.Errorf("failed test exit code = %d, want 1 (%s)", r.code, r)
	}
	if !strings.Contains(r.stderr, "Claude Code: the test request failed (") {
		t.Errorf("failed test stderr = %q", r.stderr)
	}
}
