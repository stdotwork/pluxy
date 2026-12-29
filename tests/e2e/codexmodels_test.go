package e2e

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/extensions/codex/codextest"
)

func TestCodexClientModels(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	entry := func(slug string, priority int) map[string]any {
		e := codextest.CatalogEntry(slug, priority)
		e["supported_reasoning_levels"] = []any{
			map[string]any{"effort": "low", "description": "low"}, map[string]any{"effort": "medium", "description": "medium"},
			map[string]any{"effort": "high", "description": "high"}, map[string]any{"effort": "xhigh", "description": "xhigh"},
			map[string]any{"effort": "max", "description": "max"}, map[string]any{"effort": "ultra", "description": "ultra"},
		}
		e["default_reasoning_level"], e["context_window"] = "low", 500000
		e["minimal_client_version"] = "0.153.0"
		e["base_instructions"] = "Instructions of " + slug
		return e
	}
	srv.Catalog = []map[string]any{entry("gpt-6-luna", 30), entry("gpt-6.1-sol", 10), entry("gpt-6.1-terra", 20), entry("gpt-6-astra", 15)}
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"routing": map[string]any{"force_model_prefix": true},
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "codex", "settings": map[string]any{"base_url": srv.URL + "/backend-api/codex", "auth_base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text"),
					"data": map[string]any{"id_token": codextest.IDToken(), "account_id": codextest.AccountID}},
				"models":          []any{map[string]any{"name": "gpt-6.1-sol", "alias": "coding"}, "gpt-6-luna", "gpt-6-astra", "gpt-6.1-terra", "unknown-model"},
				"excluded_models": []string{"gpt-6-astra"}, "prefix": "team",
			}},
		},
	})
	if got := listModels(t, base); !slices.Equal(got, []string{"team/coding", "team/gpt-6-luna", "team/gpt-6.1-terra", "team/unknown-model"}) {
		t.Fatalf("normal model list = %v", got)
	}
	for _, query := range []string{"?client_version=0.153.0", "?client_version=0.143.0", "?client_version=", "?client_version"} {
		req, _ := http.NewRequest("GET", base+"/v1/models"+query, nil)
		req.Header.Set("Authorization", "Bearer "+clientKey)
		req.Header.Set("Anthropic-Version", "2023-06-01")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		var got struct{ Models []map[string]any }
		err = json.NewDecoder(resp.Body).Decode(&got)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 200 || len(got.Models) != 4 {
			t.Fatalf("%s: status %d, Codex models = %+v; want the three the extension has entries for in priority order, then the one its list lacks with an entry of core's own", query, resp.StatusCode, got.Models)
		}
		if got.Models[0]["slug"] != "team/coding" || got.Models[1]["slug"] != "team/gpt-6.1-terra" || got.Models[2]["slug"] != "team/gpt-6-luna" || got.Models[3]["slug"] != "team/unknown-model" {
			t.Fatalf("wrong priority order: %v, %v, %v", got.Models[0]["slug"], got.Models[1]["slug"], got.Models[2]["slug"])
		}
		m := got.Models[0]
		levels, _ := m["supported_reasoning_levels"].([]any)
		if m["slug"] != "team/coding" || m["context_window"] != float64(500000) || m["base_instructions"] != "Instructions of gpt-6.1-sol" || len(levels) == 0 {
			t.Fatalf("%s: Codex model slug=%v context=%v instructions=%v reasoning=%v", query, m["slug"], m["context_window"], m["base_instructions"], levels)
		}
		wantLevels := 6
		if query == "?client_version=0.143.0" {
			wantLevels = 4
		}
		if len(levels) != wantLevels || m["minimal_client_version"] != "0.153.0" || m["default_reasoning_level"] != "low" {
			t.Fatalf("%s: reasoning levels=%v minimum client=%v default=%v", query, levels, m["minimal_client_version"], m["default_reasoning_level"])
		}
	}
}

func TestCodexCatalogNoEnabledAccounts(t *testing.T) {
	t.Parallel()
	for _, disabled := range []bool{false, true} {
		t.Run(fmt.Sprint(disabled), func(t *testing.T) {
			srv := codextest.New(t)
			base := runCore(t, map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash, "credentials_dir": filepath.Join(t.TempDir(), "credentials"), "extension": map[string]any{"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"), "accounts": []any{}}})
			if disabled {
				var login loginReply
				if code := manage(t, base, "POST", "/accounts", map[string]any{"id": "off", "method": "api_key", "settings": map[string]any{"base_url": srv.URL}, "input": map[string]string{"api_key": srv.IssueToken("text")}}, &login); code != http.StatusAccepted {
					t.Fatalf("login status %d", code)
				}
				waitLogin(t, base, login, 100*time.Millisecond)
				if code := manage(t, base, "PATCH", "/accounts/off", map[string]any{"disabled": true}, nil); code != http.StatusOK {
					t.Fatalf("disable status %d", code)
				}
			}
			req, _ := http.NewRequest("GET", base+"/v1/models?client_version=0.153.0", nil)
			req.Header.Set("Authorization", "Bearer "+clientKey)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatal(err)
			}
			if resp.StatusCode != 200 || string(b) != `{"models":[]}` {
				t.Fatalf("no enabled accounts: status=%d body=%s", resp.StatusCode, b)
			}
		})
	}
}

func TestCodexAPIKeySignInChecksTheKey(t *testing.T) {
	t.Parallel()
	srv := codextest.New(t)
	base := runCore(t, map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash, "credentials_dir": filepath.Join(t.TempDir(), "credentials"), "extension": map[string]any{"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"), "accounts": []any{}}})
	add := func(id, key string) loginReply {
		var l loginReply
		body := map[string]any{"id": id, "method": "api_key", "input": map[string]string{"api_key": key, "base_url": srv.URL}}
		if code := manage(t, base, "POST", "/accounts", body, &l); code != http.StatusAccepted {
			t.Fatalf("login status %d", code)
		}
		for i := 0; l.Login.State == "pending" && i < 150; i++ {
			time.Sleep(100 * time.Millisecond)
			manage(t, base, "GET", "/logins/"+l.Login.ID, nil, &l)
		}
		return l
	}
	accounts := func() []string {
		var list struct {
			Accounts []struct {
				ID string `json:"id"`
			} `json:"accounts"`
		}
		if code := manage(t, base, "GET", "/accounts", nil, &list); code != http.StatusOK {
			t.Fatalf("accounts status %d", code)
		}
		var ids []string
		for _, a := range list.Accounts {
			ids = append(ids, a.ID)
		}
		return ids
	}

	bad := add("bad", "sk-test-not-issued")
	if bad.Login.State != "failed" || bad.Login.Error == nil || !strings.HasSuffix(bad.Login.Error.Message, " refused the key") {
		t.Fatalf("a refused key: login %s %+v, want failed saying the provider refused the key", bad.Login.State, bad.Login.Error)
	}
	if ids := accounts(); len(ids) != 0 {
		t.Fatalf("accounts after a refused key = %v, want none", ids)
	}
	if good := add("good", srv.IssueToken("text")); good.Login.State != "done" {
		t.Fatalf("a good key: login %s %+v, want done", good.Login.State, good.Login.Error)
	}
	var list struct {
		Accounts []struct {
			ID       string         `json:"id"`
			Settings map[string]any `json:"settings"`
		} `json:"accounts"`
	}
	if code := manage(t, base, "GET", "/accounts", nil, &list); code != http.StatusOK || len(list.Accounts) != 1 || list.Accounts[0].Settings["base_url"] != srv.URL {
		t.Fatalf("accounts = %+v (status %d), want base_url %s from the sign-in", list.Accounts, code, srv.URL)
	}
	if ids := accounts(); len(ids) != 1 || ids[0] != "good" {
		t.Fatalf("accounts after a good key = %v, want [good]", ids)
	}
}
