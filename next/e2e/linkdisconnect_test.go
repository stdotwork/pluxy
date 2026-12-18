package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

const claudeCodeAddOn = "pluxy/claude-code"

type linkedToolDevice struct {
	dev              linkCore
	settings, theirs string
}

func deviceWhoseHomeHasTheClaudeCodeAddOnOff(t *testing.T) linkedToolDevice {
	t.Helper()
	home := startLinkCore(t)
	installClientAddOns(t, home.base, "claude-code")
	dev, settings, original := startConnectedClaudeCodeDevice(t, nil, func(c linkCore) { installClientAddOns(t, c.base, "claude-code") })

	linkDevice(t, home, dev)
	enabled := func() bool {
		p, ok := devicePackage(t, dev.base, claudeCodeAddOn)
		return ok && p.Enabled
	}
	if r := home.cli(t, "ext", "disable", claudeCodeAddOn); r.code != 0 {
		t.Fatalf("pluxy ext disable %s on the home: %s", claudeCodeAddOn, r)
	}
	within(t, 30*time.Second, "the device turns off the add-on its home turned off", func() bool { return !enabled() })
	return linkedToolDevice{dev: dev, settings: settings, theirs: original}
}

func startConnectedClaudeCodeDevice(t *testing.T, registries []any, install func(linkCore)) (dev linkCore, settings, original string) {
	t.Helper()
	user := t.TempDir()
	env := isolatedSetupEnv(user, testenv.Dir(t))
	srv := oauthtest.New(t)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "walk", "models": []string{"claude-opus-5-5"},
				"settings":   map[string]string{"base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text")},
			}},
		},
	})
	if registries != nil {
		var withRegistries map[string]any
		_ = json.Unmarshal(cfg, &withRegistries)
		withRegistries["packages"] = map[string]any{"registries": registries}
		cfg, _ = json.Marshal(withRegistries)
	}
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dev = linkCore{base: base, state: filepath.Join(filepath.Dir(cfgPath), "state"),
		env: append(append([]string{}, env...), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)}
	install(dev)

	settings = filepath.Join(user, ".claude", "settings.json")
	original = "{\n  \"theme\": \"dark\"\n}\n"
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := dev.cli(t, "tool", "connect", "claude-code"); r.code != 0 {
		t.Fatalf("pluxy tool connect claude-code: %s", r)
	}
	return dev, settings, original
}

func TestADeviceDisconnectsAToolWhileItsHomeHasTheAddOnTurnedOff(t *testing.T) {
	t.Parallel()
	d := deviceWhoseHomeHasTheClaudeCodeAddOnOff(t)
	dev, settings, original := d.dev, d.settings, d.theirs

	r := dev.cli(t, "tool", "disconnect", "claude-code")
	if r.code != 0 {
		t.Fatalf("pluxy tool disconnect claude-code with the add-on turned off by the home: %s", r)
	}
	if b, _ := os.ReadFile(settings); string(b) != original {
		t.Errorf("settings after disconnect = %q, want them as they were", b)
	}
	if p, ok := devicePackage(t, dev.base, claudeCodeAddOn); !ok || p.Enabled {
		t.Errorf("disconnecting changed the home's add-on on the device: installed %v, enabled %v", ok, p.Enabled)
	}
}

func TestADeviceTakesAToolsAgentToolsOutWhileItsHomeHasTheAddOnTurnedOff(t *testing.T) {
	t.Parallel()
	d := deviceWhoseHomeHasTheClaudeCodeAddOnOff(t)
	dev, settings := d.dev, d.settings
	if b, _ := os.ReadFile(settings); !strings.Contains(string(b), "mcp__pluxy") {
		t.Fatalf("the control failed: connect did not add the agent tools to %s:\n%s", settings, b)
	}

	r := dev.cli(t, "tool", "agent-tools", "claude-code", "off")
	if r.code != 0 || !strings.Contains(r.stdout, "out of Claude Code") {
		t.Fatalf("pluxy tool agent-tools claude-code off with the add-on turned off by the home: %s", r)
	}
	if b, _ := os.ReadFile(settings); strings.Contains(string(b), "mcp__pluxy") || !strings.Contains(string(b), "ANTHROPIC_BASE_URL") {
		t.Errorf("settings after agent tools off:\n%s", b)
	}
	if p, ok := devicePackage(t, dev.base, claudeCodeAddOn); !ok || p.Enabled {
		t.Errorf("taking the agent tools out changed the home's add-on on the device: installed %v, enabled %v", ok, p.Enabled)
	}
}
