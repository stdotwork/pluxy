package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/antigravity/agtest"
	"github.com/stdotwork/pluxy/next/extensions/claude/claudetest"
	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/extensions/xai/xaitest"
)

func TestCodexCatalogCoversEveryProviderOfThePool(t *testing.T) {
	t.Parallel()
	claude := claudetest.New(t)
	codex := codextest.New(t)
	xai := xaitest.New(t)
	ag := agtest.New(t)
	access, refresh := ag.Grant()
	base, _, logs := runCoreArgs(t, map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
		"extensions": map[string]any{
			"pluxy/claude": map[string]any{"accounts": []any{map[string]any{
				"id": "claude", "models": []string{"claude-opus-5-5"}, "settings": claude.Settings("/v1"),
				"credential": map[string]any{"kind": "api_key", "api_key": claude.IssueKey()},
			}}},
			"pluxy/codex": map[string]any{"accounts": []any{map[string]any{
				"id": "codex", "models": []string{"gpt-6.1-sol", "gpt-image-2"}, "settings": map[string]any{"base_url": codex.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": codex.IssueToken("text")},
			}}},
			"pluxy/xai": map[string]any{"accounts": []any{map[string]any{
				"id": "xai", "models": []string{"grok-4.6", "grok-imagine-image"}, "settings": map[string]any{"base_url": xai.URL + "/v1"},
				"credential": map[string]any{"kind": "api_key", "api_key": xai.Key()},
			}}},
			"pluxy/antigravity": map[string]any{"accounts": []any{map[string]any{
				"id": "ag", "models": []string{"gemini-3.8-flash-high"}, "settings": ag.Settings(),
				"credential": map[string]any{"kind": "oauth", "access_token": access, "refresh_token": refresh,
					"data": map[string]any{"project_id": agtest.Project}},
			}}},
		},
	}, "-bundled", bundledRegistry(t, map[string]string{
		"pluxy/claude":      filepath.Join("claude", "claude"),
		"pluxy/codex":       filepath.Join("codex", "codex"),
		"pluxy/xai":         filepath.Join("xai", "xai"),
		"pluxy/antigravity": filepath.Join("antigravity", "antigravity"),
	}))
	logs.waitFor(t, "config revision 1 active")
	installBundled(t, base, "pluxy/claude", "pluxy/codex", "pluxy/xai", "pluxy/antigravity")

	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models?client_version=0.174.0", nil)
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	var got struct{ Models []map[string]any }
	if err := json.Unmarshal(body, &got); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("catalog: status %d: %s", resp.StatusCode, body)
	}
	var slugs []string
	for _, m := range got.Models {
		slugs = append(slugs, m["slug"].(string))
		for _, field := range []string{"slug", "display_name", "supported_reasoning_levels", "shell_type", "visibility", "supported_in_api",
			"priority", "base_instructions", "truncation_policy", "support_verbosity", "experimental_supported_tools", "context_window"} {
			if _, ok := m[field]; !ok {
				t.Errorf("%v has no %s", m["slug"], field)
			}
		}
	}
	slices.Sort(slugs)
	if want := []string{"claude-opus-5-5", "gemini-3.8-flash-high", "gpt-6.1-sol", "grok-4.6"}; !slices.Equal(slugs, want) {
		t.Errorf("catalog slugs = %v, want %v (one chat model of each provider, no image models)", slugs, want)
	}
}
