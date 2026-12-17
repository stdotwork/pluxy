package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func TestADeviceDisconnectsAToolWhileItsHomeHasTheAddOnTurnedOff(t *testing.T) {
	t.Parallel()
	const addon = "pluxy/claude-code"
	home := startLinkCore(t)
	installClientAddOns(t, home.base, "claude-code")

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
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	dev := linkCore{base: base, state: filepath.Join(filepath.Dir(cfgPath), "state"),
		env: append(append([]string{}, env...), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)}
	installClientAddOns(t, base, "claude-code")

	settings := filepath.Join(user, ".claude", "settings.json")
	original := "{\n  \"theme\": \"dark\"\n}\n"
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := dev.cli(t, "tool", "connect", "claude-code"); r.code != 0 {
		t.Fatalf("pluxy tool connect claude-code: %s", r)
	}

	linkDevice(t, home, dev)
	enabled := func() bool {
		p, ok := devicePackage(t, dev.base, addon)
		return ok && p.Enabled
	}
	if r := home.cli(t, "ext", "disable", addon); r.code != 0 {
		t.Fatalf("pluxy ext disable %s on the home: %s", addon, r)
	}
	within(t, 30*time.Second, "the device turns off the add-on its home turned off", func() bool { return !enabled() })

	r := dev.cli(t, "tool", "disconnect", "claude-code")
	if r.code != 0 {
		t.Fatalf("pluxy tool disconnect claude-code with the add-on turned off by the home: %s", r)
	}
	if b, _ := os.ReadFile(settings); string(b) != original {
		t.Errorf("settings after disconnect = %q, want them as they were", b)
	}
	if p, ok := devicePackage(t, dev.base, addon); !ok || p.Enabled {
		t.Errorf("disconnecting changed the home's add-on on the device: installed %v, enabled %v", ok, p.Enabled)
	}
}
