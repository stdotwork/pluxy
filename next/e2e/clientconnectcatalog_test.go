package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func TestClientConnectCodexKeepsItsProviderAndListsTheModelsFromAFile(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	fakeBin := testenv.Dir(t)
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

	r := runCLI(t, cliEnv, "tool", "connect", "codex", "--model", "gpt-6.1-sol")
	if r.code != 0 || !strings.Contains(r.stdout, homeShown("~/.codex/config.toml")+": created\n") || !strings.Contains(r.stdout, homeShown("~/.codex/auth.json")+": created\n") {
		t.Fatalf("pluxy tool connect codex: %s", r)
	}
	b, err := os.ReadFile(filepath.Join(home, ".codex", "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	config := string(b)
	if !strings.Contains(config, "openai_base_url = \""+base+"/v1\"") || !strings.Contains(config, `model_catalog_json = "pluxy-model-catalog.json"`) ||
		strings.Contains(config, "model_provider") || strings.Contains(config, "model_catalog_url") {
		t.Fatalf("codex config:\n%s", config)
	}
	var listed struct {
		Models []struct {
			Slug string `json:"slug"`
		} `json:"models"`
	}
	catalog, err := os.ReadFile(filepath.Join(home, ".codex", "pluxy-model-catalog.json"))
	if err != nil || json.Unmarshal(catalog, &listed) != nil {
		t.Fatalf("the model list file: %v\n%s", err, catalog)
	}
	var slugs []string
	for _, m := range listed.Models {
		slugs = append(slugs, m.Slug)
	}
	if !slices.Contains(slugs, "gpt-6.1-sol") || !slices.Contains(slugs, "gpt-6-luna") {
		t.Errorf("the model list file lists %v, want the models pluxy serves", slugs)
	}
	var sign struct {
		Mode string `json:"auth_mode"`
		Key  string `json:"OPENAI_API_KEY"`
	}
	signIn, _ := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	if json.Unmarshal(signIn, &sign) != nil || sign.Mode != "apikey" || sign.Key == "" {
		t.Fatalf("auth.json:\n%s", signIn)
	}

	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+sign.Key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("core refuses the key written for Codex: %d %s", resp.StatusCode, body)
	}

	r = runCLI(t, cliEnv, "tool", "disconnect", "codex")
	if r.code != 0 || !strings.Contains(r.stdout, homeShown("~/.codex/config.toml")+": removed\n") || !strings.Contains(r.stdout, homeShown("~/.codex/auth.json")+": removed\n") {
		t.Errorf("pluxy tool disconnect codex: %s", r)
	}
}
