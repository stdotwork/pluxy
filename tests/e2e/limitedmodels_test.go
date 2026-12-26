package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	mgmt "github.com/stdotwork/pluxy/management"
)

func TestNoModelListOrErrorNamesAModelTheKeyMayNotUse(t *testing.T) {
	t.Parallel()
	u := newWSUpstream(t)
	account := func(id, model string) map[string]any {
		return map[string]any{"id": id, "models": []string{model}, "settings": map[string]any{"base_url": u.URL + "/v1"},
			"credential": map[string]any{"kind": "api_key", "api_key": "sk-" + id}}
	}
	base := runCore(t, map[string]any{
		"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash,
		"chains": map[string]any{"theirs-chain": []any{map[string]any{"model": "gpt-theirs"}}},
		"extension": map[string]any{"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"),
			"accounts": []any{account("theirs-1", "gpt-theirs"), account("open-1", "gpt-open")}},
	})
	newKey := func(body map[string]any) (id, value string) {
		var made mgmt.NewClientKeyReply
		if code := manage(t, base, http.MethodPost, "/client-keys", body, &made); code != http.StatusCreated {
			t.Fatalf("POST /client-keys: %d", code)
		}
		return made.Key.ID, made.Value
	}
	_, listed := newKey(map[string]any{"accounts": []string{"open-1"}})
	keptID, kept := newKey(map[string]any{"label": "kept"})
	if code := manage(t, base, http.MethodPatch, "/accounts/theirs-1", map[string]any{"not_for": []string{keptID}}, nil); code != http.StatusOK {
		t.Fatalf("PATCH not_for: %d", code)
	}
	read := func(key, method, path, body string, headers ...string) (int, string) {
		req, _ := http.NewRequestWithContext(t.Context(), method, base+path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(headers); i += 2 {
			req.Header.Set(headers[i], headers[i+1])
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	lists := map[string][]string{
		"OpenAI":    {"/v1/models"},
		"Anthropic": {"/v1/models", "Anthropic-Version", "2023-06-01"},
		"Grok":      {"/v1/models", "User-Agent", "grok-shell/1"},
		"Codex":     {"/v1/models?client_version=0.174.0"},
		"Gemini":    {"/v1beta/models"},
		"Google":    {"/v1/models", "X-Goog-Api-Client", "x"},
	}
	for name, l := range lists {
		if _, all := read(clientKey, http.MethodGet, l[0], "", l[1:]...); !strings.Contains(all, "gpt-theirs") || !strings.Contains(all, "gpt-open") {
			t.Errorf("the %s list for a key without limits lacks a model: %.300s", name, all)
		}
	}
	for who, key := range map[string]string{"a key with a list": listed, "a key the account is kept from": kept} {
		for name, l := range lists {
			if status, got := read(key, http.MethodGet, l[0], "", l[1:]...); status != http.StatusOK || strings.Contains(got, "theirs") || !strings.Contains(got, "gpt-open") {
				t.Errorf("the %s list for %s: %d %.300s", name, who, status, got)
			}
		}
		for _, model := range []string{"gpt-theirs", "theirs-chain"} {
			for _, path := range []string{"/v1/models/", "/v1beta/models/"} {
				if status, got := read(key, http.MethodGet, path+model, ""); status != http.StatusNotFound {
					t.Errorf("GET %s%s for %s: %d %.200s", path, model, who, status, got)
				}
			}
		}
		body, _ := json.Marshal(map[string]any{"model": "nothing", "messages": []any{map[string]string{"role": "user", "content": "hi"}}})
		if _, got := read(key, http.MethodPost, "/v1/chat/completions", string(body)); strings.Contains(got, "theirs") {
			t.Errorf("the error of an unknown model for %s: %s", who, got)
		}
	}
	if _, got := read(listed, http.MethodPost, "/v1/chat/completions", `{"model":"gpt-theirs","messages":[{"role":"user","content":"hi"}]}`); strings.Contains(got, "theirs-1") {
		t.Errorf("the refusal names the account: %s", got)
	}
}
