package e2e

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/testenv"
)

type signInCore struct {
	base, home, credDir string
}

func startSignInCore(t *testing.T) signInCore {
	t.Helper()
	home := t.TempDir()
	fakeBin := testenv.Dir(t)
	writeFakeTool(t, fakeBin, "codex", "echo 0.1.0")
	credDir := filepath.Join(t.TempDir(), "credentials")
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": credDir,
		"proxy_url":       "http://127.0.0.1:9",
		"extension":       map[string]any{"manifest": filepath.Join(binDir, "codex", "pluxy-extension.json"), "accounts": []any{}},
	})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, _, err := startCoreEnv(t, isolatedSetupEnv(home, fakeBin), filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	return signInCore{base: base, home: home, credDir: credDir}
}

func fakeJWT(claims map[string]any) string {
	b, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." + base64.RawURLEncoding.EncodeToString(b) + ".sig"
}

func codexAuthJSON(access string) []byte { return codexAuthJSONOf("person@example.invalid", access) }

func codexAuthJSONOf(email, access string) []byte {
	b, _ := json.Marshal(map[string]any{
		"auth_mode":      "chatgpt",
		"OPENAI_API_KEY": nil,
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": email, "https://api.openai.com/auth": map[string]string{"chatgpt_account_id": "acct-1234567890"}}),
			"access_token":  fakeJWT(map[string]any{"exp": time.Now().Add(10 * 24 * time.Hour).Unix(), "sub": access}),
			"refresh_token": "rt-" + access,
			"account_id":    "acct-1234567890",
		},
	})
	return b
}

func (c signInCore) authPath() string { return filepath.Join(c.home, ".codex", "auth.json") }

func (c signInCore) writeAuth(t *testing.T, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(c.authPath()), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(c.authPath(), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (c signInCore) use(t *testing.T, from string) (int, map[string]any) {
	t.Helper()
	var out map[string]any
	code := manage(t, c.base, "POST", "/setup/sign-ins/"+from+"/use", nil, &out)
	return code, out
}

func (c signInCore) storedAccess(t *testing.T, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.credDir, id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Credential struct {
			AccessToken string `json:"access_token"`
		} `json:"credential"`
	}
	_ = json.Unmarshal(b, &s)
	return s.Credential.AccessToken
}

const usedSignInAccount = "codex-person_example.invalid-acct-123"

func TestUseCodexSignInMovesItIntoPluxy(t *testing.T) {
	t.Parallel()
	c := startSignInCore(t)
	installClientAddOns(t, c.base)
	file := codexAuthJSON("first")
	c.writeAuth(t, file)

	var setup struct {
		Found struct {
			SignIns []struct {
				From    string `json:"from"`
				Movable bool   `json:"movable"`
			} `json:"sign_ins"`
		} `json:"found"`
	}
	manage(t, c.base, "POST", "/setup/scan", nil, nil)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		manage(t, c.base, "GET", "/setup", nil, &setup)
		if len(setup.Found.SignIns) > 0 {
			break
		}
	}
	if len(setup.Found.SignIns) != 1 || setup.Found.SignIns[0].From != "codex" || !setup.Found.SignIns[0].Movable {
		t.Fatalf("sign_ins = %+v, want one movable codex sign-in", setup.Found.SignIns)
	}

	code, out := c.use(t, "codex")
	if code != http.StatusOK || out["account"] != usedSignInAccount || out["connected"] == nil || out["problem"] != nil {
		t.Fatalf("use = %d %v", code, out)
	}
	kept, err := os.ReadFile(c.authPath())
	var sign struct {
		AuthMode string `json:"auth_mode"`
		Key      string `json:"OPENAI_API_KEY"`
		Tokens   struct {
			Refresh string `json:"refresh_token"`
		} `json:"tokens"`
	}
	if err != nil || json.Unmarshal(kept, &sign) != nil || sign.AuthMode != "apikey" || !strings.HasPrefix(sign.Key, "sk-") || sign.Tokens.Refresh != "rt-first" {
		t.Errorf("auth.json = %q, %v; want pluxy's key in it and Codex's tokens kept beside it", kept, err)
	}
	toml, err := os.ReadFile(filepath.Join(c.home, ".codex", "config.toml"))
	if err != nil || !strings.Contains(string(toml), `openai_base_url = "`+c.base+`/v1"`) || strings.Contains(string(toml), "model_provider") {
		t.Errorf("config.toml = %q, %v; want Codex's own provider pointed at %s", toml, err, c.base)
	}
	var list struct {
		Accounts []struct{ ID, Extension, State string }
	}
	manage(t, c.base, "GET", "/accounts", nil, &list)
	if len(list.Accounts) != 1 || list.Accounts[0].ID != usedSignInAccount || list.Accounts[0].Extension != "pluxy/codex" || list.Accounts[0].State != "active" {
		t.Errorf("accounts = %+v", list.Accounts)
	}
	manage(t, c.base, "GET", "/setup", nil, &setup)
	if len(setup.Found.SignIns) != 0 {
		t.Errorf("sign_ins after the move = %+v, want none", setup.Found.SignIns)
	}
	if code, out := c.use(t, "codex"); code != http.StatusNotFound {
		t.Errorf("second press = %d %v, want 404", code, out)
	}

	time.Sleep(20 * time.Millisecond)
	newer := codexAuthJSON("second")
	c.writeAuth(t, newer)
	if code, out := c.use(t, "codex"); code != http.StatusOK || out["account"] != usedSignInAccount || out["problem"] != nil {
		t.Fatalf("press with a newer sign-in than pluxy's = %d %v", code, out)
	}
	if got := c.storedAccess(t, usedSignInAccount); got != accessOf(t, newer) {
		t.Error("a sign-in Codex wrote after pluxy's did not replace pluxy's")
	}

	c.writeAuth(t, codexAuthJSON("third"))
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(c.authPath(), old, old); err != nil {
		t.Fatal(err)
	}
	if code, out := c.use(t, "codex"); code != http.StatusOK || out["problem"] != nil {
		t.Fatalf("press with an older sign-in than pluxy's = %d %v", code, out)
	}
	if got := c.storedAccess(t, usedSignInAccount); got != accessOf(t, newer) {
		t.Error("a sign-in older than pluxy's replaced pluxy's")
	}
}

func accessOf(t *testing.T, file []byte) string {
	t.Helper()
	var f struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(file, &f); err != nil {
		t.Fatal(err)
	}
	return f.Tokens.AccessToken
}

func TestUseCodexSignInLeavesTheFileWhenItCannot(t *testing.T) {
	t.Parallel()
	c := startSignInCore(t)

	key, _ := json.Marshal(map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-made-up"})
	c.writeAuth(t, key)
	if code, out := c.use(t, "codex"); code != http.StatusBadRequest || !strings.Contains(jsonText(out), "invalid_codex_sign_in") {
		t.Errorf("an API-key sign-in = %d %v, want 400 invalid_codex_sign_in", code, out)
	}
	if b, err := os.ReadFile(c.authPath()); err != nil || string(b) != string(key) {
		t.Errorf("auth.json after a refused import = %q, %v; want it untouched", b, err)
	}

	target := filepath.Join(t.TempDir(), "elsewhere.json")
	file := codexAuthJSON("linked")
	if err := os.WriteFile(target, file, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(c.authPath()); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, c.authPath()); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if code, out := c.use(t, "codex"); code != http.StatusConflict {
		t.Errorf("a symlinked auth.json = %d %v, want 409", code, out)
	}
	if b, err := os.ReadFile(target); err != nil || string(b) != string(file) {
		t.Errorf("the symlink's target = %q, %v; want it untouched", b, err)
	}
	file = codexAuthJSON("unconnected")
	if err := os.Remove(c.authPath()); err != nil {
		t.Fatal(err)
	}
	c.writeAuth(t, file)
	code, out := c.use(t, "codex")
	if problem, _ := out["problem"].(string); code != http.StatusOK || out["account"] != usedSignInAccount || out["connected"] != nil ||
		!strings.Contains(problem, "could not point codex at pluxy") || !strings.Contains(problem, "stays") {
		t.Errorf("a press whose connect fails (no Codex add-on) = %d %v, want the account added, a problem, and the file left", code, out)
	}
	if b, err := os.ReadFile(c.authPath()); err != nil || string(b) != string(file) {
		t.Errorf("auth.json after a failed connect = %q, %v; want it untouched", b, err)
	}
	if code, out := c.use(t, "claude-code"); code != http.StatusConflict || !strings.Contains(jsonText(out), "unsupported") {
		t.Errorf("claude-code = %d %v, want 409 unsupported", code, out)
	}
}

func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestClaudeCodeSignInIsPointedOutAndNotTaken(t *testing.T) {
	t.Parallel()
	c := startSignInCore(t)
	claudeJSON := filepath.Join(c.home, ".claude.json")
	config := []byte(`{"numStartups":2,"oauthAccount":{"accountUuid":"fake-uuid","emailAddress":"person@example.invalid"},"projects":{}}`)
	if err := os.WriteFile(claudeJSON, config, 0o600); err != nil {
		t.Fatal(err)
	}

	var setup struct {
		Scanning  bool    `json:"scanning"`
		ScannedAt *string `json:"scanned_at"`
		Found     struct {
			SignIns []struct {
				Provider, From, Label string
				Movable               bool
			} `json:"sign_ins"`
		} `json:"found"`
	}
	manage(t, c.base, "POST", "/setup/scan", nil, nil)
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		manage(t, c.base, "GET", "/setup", nil, &setup)
		if setup.ScannedAt != nil && !setup.Scanning {
			break
		}
	}
	if setup.ScannedAt == nil || setup.Scanning {
		t.Fatal("the scan did not finish")
	}
	signIns := setup.Found.SignIns
	if runtime.GOOS == "darwin" {
		if len(signIns) != 1 || signIns[0].Provider != "pluxy/claude" || signIns[0].From != "claude-code" || signIns[0].Movable ||
			signIns[0].Label != "Claude Code is signed in on this computer, in the macOS Keychain, which pluxy does not read" {
			t.Errorf("sign_ins on macOS = %+v, want Claude Code's, pointed out as kept in the Keychain", signIns)
		}
	} else if len(signIns) != 0 {
		t.Errorf("sign_ins off macOS with no .credentials.json = %+v, want none", signIns)
	}

	code, out := c.use(t, "claude-code")
	text := jsonText(out)
	want := "pluxy cannot take claude-code's sign-in yet"
	if runtime.GOOS == "darwin" {
		want = "Claude Code keeps its sign-in in the macOS Keychain, which pluxy does not read: sign in to your Claude account in pluxy instead, with pluxy account add pluxy/claude"
	}
	if code != http.StatusConflict || !strings.Contains(text, "unsupported") || !strings.Contains(text, want) {
		t.Errorf("use claude-code = %d %s, want 409 unsupported saying %q", code, text, want)
	}
	if b, err := os.ReadFile(claudeJSON); err != nil || string(b) != string(config) {
		t.Errorf("~/.claude.json = %q, %v; want it untouched", b, err)
	}
}
