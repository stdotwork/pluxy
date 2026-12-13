package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func quotaGet(t *testing.T, base, path, key string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

type t3Settings struct {
	Theme   string                     `json:"theme"`
	Sources map[string]json.RawMessage `json:"usageLimitSources"`
}

type t3Source struct {
	Kind          string `json:"kind"`
	Label         string `json:"label"`
	URL           string `json:"url"`
	ManagementKey string `json:"managementKey"`
	Enabled       bool   `json:"enabled"`
}

func readT3Settings(t *testing.T, path string) t3Settings {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s t3Settings
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatalf("%s: %v\n%s", path, err, b)
	}
	return s
}

func TestQuotaSourceForT3Code(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	settings := filepath.Join(home, ".t3", "userdata", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	other := `{"kind":"http","label":"Elsewhere","url":"https://quota.example/v1","managementKey":"","enabled":true}`
	if err := os.WriteFile(settings, []byte(`{"theme":"dark","usageLimitSources":{"other":`+other+`}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{"listen": "127.0.0.1:0", "client_keys": []string{clientKey}, "management_key": managementKeyHash})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, _, err := startCoreEnv(t, append(os.Environ(), testHomeEnv(home)...), filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	mg := func(want int, method, path string) []byte {
		t.Helper()
		code, b := mcall(t, base, managementKey, method, path, nil)
		if code != want {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, code, want, b)
		}
		return b
	}
	type state struct {
		URL   string `json:"url"`
		Tools []struct {
			ID        string `json:"id"`
			Installed bool   `json:"installed"`
			Connected bool   `json:"connected"`
			Settings  string `json:"settings"`
			Key       *struct {
				ID    string `json:"id"`
				Label string `json:"label"`
			} `json:"key"`
		} `json:"tools"`
	}
	var st state
	if err := json.Unmarshal(mg(http.StatusOK, http.MethodGet, "/setup/quota-source"), &st); err != nil {
		t.Fatal(err)
	}
	if st.URL != base+"/v0/quota" || len(st.Tools) != 1 || st.Tools[0].ID != "t3code" || !st.Tools[0].Installed || st.Tools[0].Connected {
		t.Fatalf("quota source = %+v", st)
	}

	var conn struct {
		Change  string `json:"change"`
		KeyMade bool   `json:"key_made"`
		Tool    struct {
			Connected bool   `json:"connected"`
			Settings  string `json:"settings"`
		} `json:"tool"`
	}
	if err := json.Unmarshal(mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/connect"), &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Change != "changed" || !conn.KeyMade || !conn.Tool.Connected || conn.Tool.Settings != "~/.t3/userdata/settings.json" {
		t.Errorf("connect = %+v", conn)
	}
	got := readT3Settings(t, settings)
	var src t3Source
	if err := json.Unmarshal(got.Sources["pluxy"], &src); err != nil {
		t.Fatalf("settings hold no pluxy source: %+v", got)
	}
	if got.Theme != "dark" || compactJSON(t, got.Sources["other"]) != other {
		t.Errorf("T3 Code's other settings changed: %+v", got)
	}
	if src.Kind != "http" || src.URL != base+"/v0/quota" || !src.Enabled || !strings.HasPrefix(src.ManagementKey, "pq-") {
		t.Errorf("source = %+v", src)
	}
	key := src.ManagementKey
	if strings.Contains(string(mg(http.StatusOK, http.MethodGet, "/quota-keys")), key) {
		t.Error("GET /quota-keys shows the key")
	}
	if b := mg(http.StatusOK, http.MethodGet, "/config"); strings.Contains(string(b), key) {
		t.Error("GET /config shows the quota key")
	}

	code, b := quotaGet(t, base, "/v0/quota", key)
	if code != http.StatusOK || strings.TrimSpace(string(b)) != `{"version":1,"accounts":[]}` {
		t.Errorf("GET /v0/quota with the quota key: %d %s", code, b)
	}
	if code, _ := quotaGet(t, base, "/v0/quota", clientKey); code != http.StatusOK {
		t.Errorf("GET /v0/quota with a client key: %d", code)
	}
	if code, _ := quotaGet(t, base, "/v0/quota", ""); code != http.StatusUnauthorized {
		t.Errorf("GET /v0/quota with no key: %d", code)
	}
	if code := chatStatus(t, base, key); code != http.StatusUnauthorized {
		t.Errorf("chat with the quota key: %d, want 401", code)
	}
	for _, path := range []string{"/v1/models", "/v1beta/models"} {
		if code, _ := quotaGet(t, base, path, key); code != http.StatusUnauthorized {
			t.Errorf("GET %s with the quota key: %d, want 401", path, code)
		}
	}
	if code, _ := mcall(t, base, key, http.MethodGet, "/status", nil); code != http.StatusUnauthorized {
		t.Errorf("management API with the quota key: %d, want 401", code)
	}

	stored := strings.Replace(mustRead(t, settings), key, "••••••", 1)
	if err := os.WriteFile(settings, []byte(stored), 0o600); err != nil {
		t.Fatal(err)
	}
	conn.KeyMade = false
	if err := json.Unmarshal(mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/connect"), &conn); err != nil {
		t.Fatal(err)
	}
	if conn.Change != "unchanged" || conn.KeyMade {
		t.Errorf("connect again after T3 Code stored the key: %+v", conn)
	}
	if mustRead(t, settings) != stored {
		t.Error("connect again rewrote T3 Code's settings")
	}

	var off struct {
		Change     string `json:"change"`
		KeyRemoved bool   `json:"key_removed"`
	}
	if err := json.Unmarshal(mg(http.StatusOK, http.MethodPost, "/setup/quota-source/t3code/disconnect"), &off); err != nil {
		t.Fatal(err)
	}
	if off.Change != "removed" || !off.KeyRemoved {
		t.Errorf("disconnect = %+v", off)
	}
	got = readT3Settings(t, settings)
	if _, ok := got.Sources["pluxy"]; ok || compactJSON(t, got.Sources["other"]) != other || got.Theme != "dark" {
		t.Errorf("after disconnect: %+v", got)
	}
	if code, _ := quotaGet(t, base, "/v0/quota", key); code != http.StatusUnauthorized {
		t.Errorf("GET /v0/quota with the removed key: %d", code)
	}
	mg(http.StatusConflict, http.MethodPost, "/setup/quota-source/t3code/disconnect")
	mg(http.StatusNotFound, http.MethodPost, "/setup/quota-source/cursor/connect")

	if err := os.RemoveAll(filepath.Join(home, ".t3")); err != nil {
		t.Fatal(err)
	}
	b = mg(http.StatusUnprocessableEntity, http.MethodPost, "/setup/quota-source/t3code/connect")
	if errorCode(t, b) != "refused" {
		t.Errorf("connect with no T3 Code: %s", b)
	}
	if strings.Contains(string(mg(http.StatusOK, http.MethodGet, "/quota-keys")), `"id"`) {
		t.Error("a refused connect left a quota key")
	}
}

func TestQuotaKeysByHand(t *testing.T) {
	t.Parallel()
	for _, f := range formats() {
		t.Run(f.name, func(t *testing.T) {
			c := startManaged(t, f.yaml)
			var made struct {
				Key struct {
					ID     string `json:"id"`
					Masked string `json:"masked"`
					Label  string `json:"label"`
				} `json:"key"`
				Value string `json:"value"`
			}
			if err := json.Unmarshal(c.expect(t, http.StatusCreated, http.MethodPost, "/quota-keys", map[string]string{"label": "Laptop"}), &made); err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(made.Value, "pq-") || made.Key.Label != "Laptop" || made.Key.Masked != mask(made.Value) {
				t.Errorf("made = %+v", made)
			}
			if !strings.Contains(c.file(t), made.Value) {
				t.Errorf("the key is not in the config file:\n%s", c.file(t))
			}
			if code, _ := quotaGet(t, c.base, "/v0/quota", made.Value); code != http.StatusOK {
				t.Errorf("GET /v0/quota: %d", code)
			}
			if code := chatStatus(t, c.base, made.Value); code != http.StatusUnauthorized {
				t.Errorf("chat with the quota key: %d", code)
			}
			if strings.Contains(string(c.expect(t, http.StatusOK, http.MethodGet, "/client-keys", nil)), made.Key.ID) {
				t.Error("the quota key is listed as a client key")
			}
			shown := c.expect(t, http.StatusOK, http.MethodPost, "/quota-keys/"+made.Key.ID+"/reveal", nil)
			if !strings.Contains(string(shown), made.Value) {
				t.Errorf("reveal: %s", shown)
			}
			c.expect(t, http.StatusOK, http.MethodPatch, "/quota-keys/"+made.Key.ID, map[string]any{"label": "Desk"})
			if !strings.Contains(string(c.expect(t, http.StatusOK, http.MethodGet, "/quota-keys", nil)), `"label":"Desk"`) {
				t.Error("rename did not take")
			}
			c.expect(t, http.StatusBadRequest, http.MethodPost, "/quota-keys", map[string]string{"label": clientKey})
			c.expect(t, http.StatusNoContent, http.MethodDelete, "/quota-keys/"+made.Key.ID, nil)
			if code, _ := quotaGet(t, c.base, "/v0/quota", made.Value); code != http.StatusUnauthorized {
				t.Errorf("GET /v0/quota with the removed key: %d", code)
			}
			if strings.Contains(c.file(t), "quota_keys") || strings.Contains(c.file(t), made.Value) {
				t.Errorf("the removed key left its list in the file:\n%s", c.file(t))
			}
			c.expect(t, http.StatusNotFound, http.MethodDelete, "/quota-keys/"+made.Key.ID, nil)
			c.expect(t, http.StatusNotFound, http.MethodPost, "/quota-keys/"+made.Key.ID+"/reveal", nil)
		})
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func compactJSON(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		t.Fatal(err)
	}
	return b.String()
}
