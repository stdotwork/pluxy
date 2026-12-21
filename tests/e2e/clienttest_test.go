package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/management"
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
	cliEnv := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	if r := runCLI(t, cliEnv, "tool", "test", "claude-code"); r.code != 1 || !strings.Contains(r.stderr, "--key-id") {
		t.Errorf("test without add-on should explain the CLI override: %s", r)
	}
	installClientAddOns(t, base)

	r := runCLI(t, cliEnv, "tool", "connect", "claude-code", "--model", "claude-sonnet-5-5")
	if r.code != 0 {
		t.Fatalf("pluxy tool connect claude-code --model claude-sonnet-5-5: %s", r)
	}
	path := filepath.Join(home, ".claude", "settings.json")
	b, err := os.ReadFile(path)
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

	r = runCLI(t, cliEnv, "tool", "test", "claude-code")
	if r.code != 0 {
		t.Fatalf("pluxy tool test claude-code: %s", r)
	}
	lines := strings.Split(strings.TrimSuffix(r.stdout, "\n"), "\n")
	if len(lines) < 2 || !strings.HasPrefix(lines[0], "Claude Code: claude-sonnet-5-5 answered in ") || !strings.Contains(lines[0], " s through ") || !strings.HasSuffix(lines[0], ".") || strings.TrimSpace(lines[1]) == "" {
		t.Errorf("unexpected stdout:\n%s", r.stdout)
	}
	if strings.Contains(r.stdout+r.stderr, toolKey) {
		t.Errorf("CLI output contains raw client key:\n%s\n%s", r.stdout, r.stderr)
	}

	r = runCLI(t, cliEnv, "tool", "test", "claude-code", "--json")
	if r.code != 0 {
		t.Fatalf("pluxy tool test claude-code --json: %s", r)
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

	r = runCLI(t, cliEnv, "tool", "test", "claude-code", "--model", "no-such-model")
	if r.code != 1 {
		t.Errorf("failed test exit code = %d, want 1 (%s)", r.code, r)
	}
	if !strings.Contains(r.stderr, "Claude Code: the test request failed (") {
		t.Errorf("failed test stderr = %q", r.stderr)
	}

	for _, tc := range []struct{ name, field, value, want string }{
		{"changed address", "ANTHROPIC_BASE_URL", srv.URL, "address"},
		{"missing address", "ANTHROPIC_BASE_URL", "", "address"},
		{"invalid address", "ANTHROPIC_BASE_URL", "broken", "address"},
		{"inactive settings", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY", "0", "settings"},
		{"changed key", "ANTHROPIC_AUTH_TOKEN", toolKey + "-changed", "key"},
		{"missing key", "ANTHROPIC_AUTH_TOKEN", "", "key"},
		{"changed model", "model", "no-such-model", "model"},
		{"missing model", "model", "", "model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var saved map[string]any
			if err := json.Unmarshal(b, &saved); err != nil {
				t.Fatal(err)
			}
			if tc.field == "model" {
				saved[tc.field] = tc.value
			} else {
				saved["env"].(map[string]any)[tc.field] = tc.value
			}
			edited, err := json.Marshal(saved)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, edited, 0o600); err != nil {
				t.Fatal(err)
			}
			before := len(srv.ChatTokens())
			r := runCLI(t, cliEnv, "tool", "test", "claude-code")
			if strings.Contains(r.stdout+r.stderr, toolKey) {
				t.Fatal("test printed the client key")
			}
			if r.code != 1 || r.stdout != "" || !strings.Contains(r.stderr, tc.want) || !strings.Contains(r.stderr, "pluxy tool connect claude-code") || !strings.Contains(r.stderr, "restart Claude Code") {
				t.Errorf("want exit 1, %s error and reconnect command, got %s", tc.want, r)
			}
			if tc.value == srv.URL {
				for _, hint := range []string{"forwarder", "pluxy tool test claude-code", "--model", "--key-id"} {
					if !strings.Contains(r.stderr, hint) {
						t.Errorf("changed local address: missing %q in %q", hint, r.stderr)
					}
				}
			}
			if got := len(srv.ChatTokens()) - before; got != 0 {
				t.Errorf("requests with mismatched settings = %d, want 0", got)
			}

			checkOverride := func(flag, value string) {
				t.Helper()
				before := len(srv.ChatTokens())
				probe := runCLI(t, cliEnv, "tool", "test", "claude-code", flag, value)
				if probe.code != 0 || !strings.Contains(probe.stdout, "claude-sonnet-5-5 answered") || !strings.Contains(probe.stdout, "inside pluxy") {
					t.Errorf("diagnostic with %s: %s", flag, probe)
				}
				if got := len(srv.ChatTokens()) - before; got != 1 {
					t.Errorf("requests with %s = %d, want 1", flag, got)
				}
			}
			if tc.field != "model" {
				checkOverride("--key-id", reply.Result.KeyID)
			}
			if tc.field != "ANTHROPIC_AUTH_TOKEN" {
				checkOverride("--model", reply.Result.Model)
			}
		})
	}

	custom := strings.Replace(string(b), settings.Env["ANTHROPIC_BASE_URL"], "https://proxy.example.invalid/custom", 1)
	if custom == string(b) {
		t.Fatal("could not replace the saved address")
	}
	if err := os.WriteFile(path, []byte(custom), 0o600); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, cliEnv, "tool", "test", "claude-code")
	if r.code != 0 || !strings.Contains(r.stdout, "claude-sonnet-5-5 answered") || !strings.Contains(r.stdout, "inside pluxy") {
		t.Errorf("custom address should allow a test inside pluxy: %s", r)
	}

	t.Run("same local address without a connection record", func(t *testing.T) {
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
		if r := runCLI(t, cliEnv, "tool", "disconnect", "claude-code"); r.code != 0 {
			t.Fatalf("disconnect: %s", r)
		}
		manual := strings.NewReplacer(settings.Env["ANTHROPIC_BASE_URL"], srv.URL, toolKey, clientKey).Replace(string(b))
		if err := os.WriteFile(path, []byte(manual), 0o600); err != nil {
			t.Fatal(err)
		}
		r := runCLI(t, cliEnv, "tool", "test", "claude-code")
		if r.code != 0 || !strings.Contains(r.stdout, "claude-sonnet-5-5 answered") || !strings.Contains(r.stdout, "inside pluxy") {
			t.Errorf("same local address after manual setup: %s", r)
		}
	})
}
