package e2e

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestEveryCodingToolConnectsAnswersAndDisconnects(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := isolatedSetupEnv(home, t.TempDir())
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
	installClientAddOns(t, base, slices.Sorted(maps.Keys(clientAddOnPackages))...)
	client := &mgmt.Client{URL: base, Key: managementKey}
	ctx := context.Background()
	address := strings.TrimPrefix(base, "http://")

	for _, tool := range []string{"claude-code", "claude-desktop", "codex", "opencode", "pi", "omp", "grok-build", "hermes", "gemini-cli", "aider", "crush", "kilo"} {
		conn, err := client.ConnectClient(ctx, tool, "", "")
		if err != nil {
			t.Errorf("connect %s: %v", tool, err)
			continue
		}
		if conn.Client.State != mgmt.ClientStateConfigured || conn.Key == nil || conn.Model != "claude-opus-5-5" || len(conn.Files) == 0 {
			t.Errorf("connect %s = %+v", tool, conn)
			continue
		}
		pointsAtCore := false
		var made []string
		for _, f := range conn.Files {
			if f.Change == mgmt.ClientFileUnchanged {
				continue
			}
			made = append(made, f.Path)
			b, err := os.ReadFile(expandHome(home, f.Path))
			if err != nil {
				t.Errorf("%s: reading %s, which connect wrote: %v", tool, f.Path, err)
			}
			pointsAtCore = pointsAtCore || strings.Contains(string(b), address)
		}
		if !pointsAtCore {
			t.Errorf("%s: none of %+v names core's address %s", tool, conn.Files, address)
		}
		var reply mgmt.ClientTestReply
		if _, err := client.Call(ctx, http.MethodPost, "/setup/clients/"+tool+"/test", nil, mgmt.ClientTestRequest{KeyID: conn.Key.ID}, &reply); err != nil ||
			!reply.Result.OK || reply.Result.Model != "claude-opus-5-5" {
			t.Errorf("client test %s with the key connect made: %+v %v", tool, reply.Result, err)
		}
		off, err := client.DisconnectClient(ctx, tool)
		if err != nil {
			t.Errorf("disconnect %s: %v", tool, err)
			continue
		}
		if !off.KeyRemoved || off.Client.ConnectedByPluxy {
			t.Errorf("disconnect %s = %+v", tool, off)
		}
		for _, f := range made {
			if _, err := os.Stat(expandHome(home, f)); !os.IsNotExist(err) {
				t.Errorf("%s: %s, which connect created, is still there after disconnect (%v)", tool, f, err)
			}
		}
	}
}

func expandHome(home, path string) string {
	for prefix, dir := range map[string]string{
		"~/":              home,
		`%USERPROFILE%\`:  home,
		`%LOCALAPPDATA%\`: filepath.Join(home, "AppData", "Local"),
	} {
		if rest, ok := strings.CutPrefix(path, prefix); ok {
			return filepath.Join(dir, filepath.FromSlash(rest))
		}
	}
	return path
}
