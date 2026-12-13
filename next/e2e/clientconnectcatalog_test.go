package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
)

func TestClientConnectCodexByTheCatalogURL(t *testing.T) {
	home := t.TempDir()
	fakeBin := t.TempDir()
	writeFakeTool(t, fakeBin, "codex", "codex-cli 0.170.0")
	env := isolatedSetupEnv(home, fakeBin)
	srv := codextest.New(t)
	entry := func(slug string, priority int) map[string]any {
		e := codextest.CatalogEntry(slug, priority)
		e["base_instructions"] = "Instructions of " + slug
		return e
	}
	srv.Catalog = []map[string]any{entry("gpt-6-luna", 30), entry("gpt-6.1-sol", 10)}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "codex", "settings": map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text"),
					"data": map[string]any{"id_token": codextest.IDToken(), "account_id": codextest.AccountID}},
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

	r := runCLI(t, cliEnv, "client", "connect", "codex", "--model", "gpt-6.1-sol")
	if r.code != 0 || !strings.Contains(r.stdout, homeShown("~/.codex/config.toml")+": created\n") {
		t.Fatalf("pluxy client connect codex: %s", r)
	}
	b, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	config := string(b)
	if !strings.Contains(config, "model_catalog_url = \""+base+"/v1/models\"") || strings.Contains(config, "model_catalog_json") {
		t.Fatalf("codex config:\n%s", config)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "pluxy-model-catalog.json")); !os.IsNotExist(err) {
		t.Errorf("a model list file was written: %v", err)
	}
	key := regexp.MustCompile(`experimental_bearer_token = "([^"]+)"`).FindStringSubmatch(config)
	if key == nil {
		t.Fatalf("no key in the codex config:\n%s", config)
	}

	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models?client_version=0.170.0", nil)
	req.Header.Set("Authorization", "Bearer "+key[1])
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var got struct{ Models []map[string]any }
	if err := json.Unmarshal(body, &got); err != nil || resp.StatusCode != http.StatusOK || len(got.Models) != 2 {
		t.Fatalf("the catalog at the URL written for Codex: %d %s", resp.StatusCode, body)
	}
	if got.Models[0]["slug"] != "gpt-6.1-sol" || got.Models[1]["slug"] != "gpt-6-luna" || got.Models[0]["base_instructions"] != "Instructions of gpt-6.1-sol" {
		t.Errorf("the catalog served for Codex: %s", body)
	}

	r = runCLI(t, cliEnv, "client", "disconnect", "codex")
	if r.code != 0 || !strings.Contains(r.stdout, homeShown("~/.codex/config.toml")+": removed\n") {
		t.Errorf("pluxy client disconnect codex: %s", r)
	}
}
