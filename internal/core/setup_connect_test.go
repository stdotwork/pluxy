package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/host"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	connectURL = "http://127.0.0.1:8317"
	connectKey = "sk-test-client-key"
)

var (
	clientToolsOnce  sync.Once
	clientToolsBuilt string
	clientToolsErr   error
	clientToolsEnv   = os.Environ()
)

func clientToolPrograms(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cargo"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("cargo is not on PATH, so the coding-tool add-ons cannot be built")
		}
		t.Skip("cargo is not on PATH, so the coding-tool add-ons cannot be built")
	}
	clientToolsOnce.Do(func() {
		workspace, err := filepath.Abs(filepath.Join("..", "..", "coding-tools"))
		if err != nil {
			clientToolsErr = err
			return
		}
		target := filepath.Join(workspace, "target")
		profile := testenv.AddonProfile()
		cmd := exec.Command("cargo", "build", "--profile", profile, "--locked", "-p", "codex-setup", "-p", "claude-code", "-p", "opencode", "-p", "pi-setup", "-p", "omp-setup", "-p", "hermes-setup", "-p", "grok-setup", "-p", "claude-desktop", "-p", "gemini-setup", "-p", "aider-setup", "-p", "crush-setup", "-p", "kilo-setup")
		cmd.Dir = workspace
		cmd.Env = append(clientToolsEnv, "CARGO_TARGET_DIR="+target)
		if out, err := cmd.CombinedOutput(); err != nil {
			clientToolsErr = err
			clientToolsBuilt = string(out)
			return
		}
		clientToolsBuilt = filepath.Join(target, profile)
	})
	if clientToolsErr != nil {
		t.Fatalf("building the coding-tool add-ons: %v\n%s", clientToolsErr, clientToolsBuilt)
	}
	return clientToolsBuilt
}

func clientToolPackage(t *testing.T, crate string) string {
	t.Helper()
	built := clientToolPrograms(t)
	dir := t.TempDir()
	manifest, err := os.ReadFile(filepath.Join("..", "..", "coding-tools", crate, host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, host.ManifestFile), string(manifest))
	var m struct {
		App struct {
			Programs map[string]string `json:"programs"`
		} `json:"app"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	prog, ok := m.App.Programs[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		t.Skipf("%s has no program for %s/%s", crate, runtime.GOOS, runtime.GOARCH)
	}
	b, err := os.ReadFile(filepath.Join(built, filepath.Base(prog)))
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, filepath.FromSlash(prog))
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func installClientTools(t *testing.T, h http.Handler, more ...string) {
	t.Helper()
	for _, crate := range append([]string{"claude-code", "codex"}, more...) {
		body, _ := json.Marshal(map[string]any{
			"source":           map[string]string{"kind": "folder", "path": clientToolPackage(t, crate)},
			"allow_unverified": true,
			"enable":           true,
		})
		if rec := manageCall(t, h, http.MethodPost, "/packages", string(body)); rec.Code != http.StatusOK && rec.Code != http.StatusCreated {
			t.Fatalf("installing the %s add-on = %d %s", crate, rec.Code, rec.Body)
		}
	}
}

var inspectNoAddons clientInspector = (&setupManager{}).inspectClient

var tokenInFile = regexp.MustCompile(`(?:ANTHROPIC_AUTH_TOKEN"\s*:\s*"|"OPENAI_API_KEY"\s*:\s*")([^"]+)"`)

func writtenToken(b []byte) string {
	if m := tokenInFile.FindSubmatch(b); m != nil {
		return string(m[1])
	}
	return ""
}

func startConnectCore(t *testing.T, config string) (*Core, http.Handler) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	return c, c.Management()
}

func connectHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("APPDATA", filepath.Join(home, "AppData", "Roaming"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	isolateToolFolders(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	fakeCodex(t, "0.165.0")
	return home
}

func fakeCodex(t *testing.T, version string) {
	t.Helper()
	dir := testenv.Dir(t)
	testenv.Program(t, dir, "codex", "CORETEST_TOOL_SAYS=codex-cli "+version)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func connectCall(t *testing.T, h http.Handler, verb, tool string) (int, management.ClientConnection, string) {
	t.Helper()
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/"+verb, "")
	var reply management.ClientConnection
	if rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
			t.Fatalf("%s %s reply %s: %v", verb, tool, rec.Body, err)
		}
	}
	return rec.Code, reply, rec.Body.String()
}

func clientKeys(t *testing.T, h http.Handler) []management.ClientKey {
	t.Helper()
	rec := manageCall(t, h, http.MethodGet, "/client-keys", "")
	var r management.ClientKeysReply
	if err := json.Unmarshal(rec.Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	return r.Keys
}

const servingCore = `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":["fake-gpt-1","claude-sonnet-5-5","gpt-6.1-sol","gpt-6-luna"],"credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`

func TestConnectDisconnectClaudeCode(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startManagementCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	original := "{\n  \"theme\": \"dark\"\n}\n"
	writeTestFile(t, settings, original)

	before := clientKeys(t, h)
	code, reply, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	if !reply.KeyMade || reply.Key == nil || reply.Key.Label != "Claude Code" || reply.Client.State != stateConfigured || !reply.Client.ConnectedByPluxy || !reply.Client.CanConnect {
		t.Errorf("connect reply = %+v", reply)
	}
	if len(reply.Files) != 1 || reply.Files[0] != (management.ClientConnectionFile{Path: displayPath("~/.claude/settings.json"), Change: management.ClientFileChanged}) {
		t.Errorf("connect files = %+v", reply.Files)
	}
	if reply.Client.KeyID == "" || reply.Client.KeyID != reply.Key.ID || reply.Client.Model != reply.Model {
		t.Errorf("connect client = %+v, want key %s and model %s", reply.Client, reply.Key.ID, reply.Model)
	}
	if reply.Model != "claude-sonnet-5-5" {
		t.Errorf("connect model = %q, want the served Sonnet, which Opus takes as the nearest served tier", reply.Model)
	}
	if keys := clientKeys(t, h); len(keys) != 2 {
		t.Fatalf("client keys after connect = %+v, want the old one and one for Claude Code", keys)
	}
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	token := writtenToken(b)
	cfg, _ := os.ReadFile(cfgPath)
	if token == "" || !strings.Contains(string(cfg), token) || strings.Contains(body, token) {
		t.Errorf("the file's key %q is not a key in the config, or the reply shows it: %s", token, body)
	}
	for _, role := range []string{"OPUS", "SONNET", "HAIKU"} {
		if want := `"ANTHROPIC_DEFAULT_` + role + `_MODEL": "claude-sonnet-5-5"`; !strings.Contains(string(b), want) {
			t.Errorf("settings after connect lack %s:\n%s", want, b)
		}
	}
	if !strings.Contains(string(b), `"theme": "dark"`) || !strings.Contains(string(b), `"ANTHROPIC_BASE_URL": "http://127.0.0.1:8317"`) {
		t.Errorf("settings after connect:\n%s", b)
	}
	recPath := filepath.Join(filepath.Dir(cfgPath), "state", "tools", "claude-code.json")
	if _, err := os.Stat(recPath); err != nil {
		t.Fatalf("no record of the connect: %v", err)
	}

	code, again, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || again.KeyMade || again.Files[0].Change != management.ClientFileUnchanged || len(clientKeys(t, h)) != 2 {
		t.Errorf("connect again = %d %+v %s", code, again, body)
	}
	if after, _ := os.ReadFile(settings); string(after) != string(b) {
		t.Errorf("settings changed on connect again:\n%s", after)
	}

	code, off, body := connectCall(t, h, "disconnect", "claude-code")
	if code != http.StatusOK || !off.KeyRemoved || off.Files[0].Change != management.ClientFileRestored || off.Client.ConnectedByPluxy || off.Client.State != stateNotConfigured {
		t.Errorf("disconnect = %d %+v %s", code, off, body)
	}
	if b, _ := os.ReadFile(settings); string(b) != original {
		t.Errorf("settings after disconnect = %q, want %q", b, original)
	}
	if keys := clientKeys(t, h); len(keys) != 1 || keys[0].ID != before[0].ID {
		t.Errorf("client keys after disconnect = %+v, want the old one alone", keys)
	}
	if _, err := os.Stat(recPath); !os.IsNotExist(err) {
		t.Errorf("the record is still there after disconnect: %v", err)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusConflict {
		t.Errorf("disconnect with nothing kept = %d %s, want 409", code, body)
	}
}

const codexServingCore = `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":["fake-gpt-1","claude-sonnet-5-5","gpt-6.1-sol"],"credential":{"kind":"api_key","api_key":"fake-0"}}]},"pluxy/codex":{"accounts":[{"id":"acc-2","models":["gpt-6-luna"],"credential":{"kind":"api_key","api_key":"fake-1"}}]}}}`

const claudeServingCore = `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":["claude-opus-5-5","claude-sonnet-5-5","claude-haiku-5-5","gpt-6-luna"],"credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`

func TestConnectClaudeCodeStartsOnTheModelAskedAndKeepsEachTierItsOwnModel(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, claudeServingCore)
	installClientTools(t, h)
	path := filepath.Join(home, ".claude", "settings.json")
	original := "{\n  \"model\": \"opus\"\n}\n"
	writeTestFile(t, path, original)
	settings := func() (model string, env map[string]string) {
		var got struct {
			Model string            `json:"model"`
			Env   map[string]string `json:"env"`
		}
		b, _ := os.ReadFile(path)
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatalf("settings.json: %v\n%s", err, b)
		}
		return got.Model, got.Env
	}

	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/connect", `{"model":"claude-sonnet-5-5"}`)
	var reply management.ClientConnection
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "claude-sonnet-5-5" {
		t.Fatalf("connect with a model asked = %d %s", rec.Code, rec.Body)
	}
	model, env := settings()
	if model != "claude-sonnet-5-5" {
		t.Errorf("the model Claude Code starts with = %q, want the one asked although the file named another", model)
	}
	for tier, want := range map[string]string{"OPUS": "claude-opus-5-5", "SONNET": "claude-sonnet-5-5", "HAIKU": "claude-haiku-5-5"} {
		if got := env["ANTHROPIC_DEFAULT_"+tier+"_MODEL"]; got != want {
			t.Errorf("the %s tier = %q, want %q: asking for a model must not collapse the tiers", tier, got, want)
		}
	}

	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/connect", `{"model":"claude-haiku-5-5"}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "claude-haiku-5-5" {
		t.Fatalf("connect again with another model = %d %s", rec.Code, rec.Body)
	}
	model, env = settings()
	if model != "claude-haiku-5-5" || env["ANTHROPIC_DEFAULT_OPUS_MODEL"] != "claude-opus-5-5" || env["ANTHROPIC_DEFAULT_SONNET_MODEL"] != "claude-sonnet-5-5" {
		t.Errorf("after connecting again: model %q, tiers %v", model, env)
	}

	rec = manageCall(t, h, http.MethodGet, "/setup/clients/claude-code/paste", "")
	var paste management.ClientPaste
	if err := json.Unmarshal(rec.Body.Bytes(), &paste); rec.Code != http.StatusOK || err != nil || paste.Model != "claude-haiku-5-5" {
		t.Errorf("the preview of a connected tool = %d %s, want the model it starts with, claude-haiku-5-5", rec.Code, rec.Body)
	}

	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if b, _ := os.ReadFile(path); string(b) != original {
		t.Errorf("settings.json after disconnect = %q, want it as it was: %q", b, original)
	}
}

func TestConnectDisconnectCodex(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, codexServingCore)
	installClientTools(t, h)
	if rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", `{"label":"fake-client-key-1"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("connect with a key as the label = %d %s, want 400", rec.Code, rec.Body)
	}
	dir := filepath.Join(home, ".codex")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", `{"label":"Codex"}`)
	var reply management.ClientConnection
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil ||
		len(reply.Files) != 3 || reply.Files[0] != (management.ClientConnectionFile{Path: displayPath("~/.codex/config.toml"), Change: management.ClientFileCreated}) ||
		reply.Files[2] != (management.ClientConnectionFile{Path: displayPath("~/.codex/auth.json"), Change: management.ClientFileCreated}) ||
		reply.Key == nil || reply.Key.Label != "Codex" || reply.Model != "gpt-6-luna" {
		t.Fatalf("connect = %d %+v %s", rec.Code, reply, rec.Body)
	}
	if reply.Client.State != stateConfigured {
		t.Errorf("config after connect reads %q", reply.Client.State)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
	if !strings.Contains(string(b), `model = "gpt-6-luna"`) || !strings.Contains(string(b), `openai_base_url = "`+connectURL+`/v1"`) ||
		strings.Contains(string(b), "model_provider") || strings.Contains(string(b), "experimental_bearer_token") {
		t.Errorf("config after connect:\n%s", b)
	}
	if sign, _ := os.ReadFile(filepath.Join(dir, "auth.json")); !strings.HasPrefix(writtenToken(sign), "sk-") || !strings.Contains(string(sign), `"auth_mode": "apikey"`) {
		t.Errorf("auth.json after connect:\n%s", sign)
	}
	if code, again, body := connectCall(t, h, "connect", "codex"); code != http.StatusOK || again.KeyMade || again.Files[0].Change != management.ClientFileUnchanged {
		t.Errorf("connect again = %d %+v %s", code, again, body)
	}
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", `{"model":"gpt-6.1-sol"}`)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Model != "gpt-6.1-sol" {
		t.Fatalf("connect with a model asked = %d %s", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "config.toml")); !strings.Contains(string(b), `model = "gpt-6.1-sol"`) {
		t.Errorf("config with the model asked:\n%s", b)
	}
	code, off, body := connectCall(t, h, "disconnect", "codex")
	if code != http.StatusOK || off.Files[0].Change != management.ClientFileRemoved || !off.KeyRemoved {
		t.Errorf("disconnect = %d %+v %s", code, off, body)
	}
	for _, name := range []string{"config.toml", "auth.json"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s is still there after disconnect: %v", name, err)
		}
	}
}

const chatGPTSignIn = `{
  "auth_mode": "chatgpt",
  "OPENAI_API_KEY": null,
  "tokens": {
    "id_token": "i",
    "access_token": "a",
    "refresh_token": "r",
    "account_id": "acct-1"
  },
  "last_refresh": "2026-12-13T00:00:00Z"
}
`

func TestConnectCodexKeepsItsBuiltInProviderAndItsSignInAndDisconnectGivesBackEveryFile(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	dir := filepath.Join(home, ".codex")
	original := "# mine\nmodel = \"gpt-5.5\" # default\nmodel_provider = \"ollama\"\n\n[model_providers.ollama]\nname = \"Ollama\"\nbase_url = \"http://localhost:11434/v1\"\n"
	writeTestFile(t, filepath.Join(dir, "config.toml"), original)
	writeTestFile(t, filepath.Join(dir, "auth.json"), chatGPTSignIn)

	code, reply, body := connectCall(t, h, "connect", "codex")
	if code != http.StatusOK || len(reply.Files) != 3 ||
		reply.Files[0].Change != management.ClientFileChanged || reply.Files[1].Change != management.ClientFileCreated ||
		reply.Files[2] != (management.ClientConnectionFile{Path: displayPath("~/.codex/auth.json"), Change: management.ClientFileChanged}) ||
		reply.Client.State != stateConfigured {
		t.Fatalf("connect = %d %s", code, body)
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, "config.toml"))
	if !strings.Contains(string(cfg), `model_provider = "openai"`) || !strings.Contains(string(cfg), "[model_providers.ollama]") || !strings.Contains(string(cfg), "# mine") {
		t.Errorf("config after connect:\n%s", cfg)
	}
	var sign struct {
		AuthMode string `json:"auth_mode"`
		Key      string `json:"OPENAI_API_KEY"`
		Tokens   struct {
			Refresh string `json:"refresh_token"`
		} `json:"tokens"`
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err := json.Unmarshal(raw, &sign); err != nil || sign.AuthMode != "apikey" || !strings.HasPrefix(sign.Key, "sk-") || sign.Tokens.Refresh != "r" {
		t.Errorf("auth.json after connect: %v\n%s", err, raw)
	}

	code, off, body := connectCall(t, h, "disconnect", "codex")
	if code != http.StatusOK || len(off.Files) != 3 || off.Files[0].Change != management.ClientFileRestored ||
		off.Files[1].Change != management.ClientFileRemoved || off.Files[2].Change != management.ClientFileRestored || !off.KeyRemoved {
		t.Fatalf("disconnect = %d %+v %s", code, off, body)
	}
	for name, want := range map[string]string{"config.toml": original, "auth.json": chatGPTSignIn} {
		if got, _ := os.ReadFile(filepath.Join(dir, name)); string(got) != want {
			t.Errorf("%s after disconnect = %q, want it as it was: %q", name, got, want)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "pluxy-model-catalog.json")); !os.IsNotExist(err) {
		t.Errorf("the model list file after disconnect: %v", err)
	}
}

func TestConnectCodexRefusesWhereCodexKeepsItsSignInInTheKeychain(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	config := "cli_auth_credentials_store = \"keyring\"\n"
	writeTestFile(t, filepath.Join(home, ".codex", "config.toml"), config)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", "")
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "ignores auth.json") {
		t.Errorf("connect with the keychain store = %d %s, want 422 saying auth.json is ignored", rec.Code, rec.Body)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".codex", "config.toml")); string(b) != config {
		t.Errorf("config.toml changed: %q", b)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "auth.json")); !os.IsNotExist(err) {
		t.Errorf("auth.json was made: %v", err)
	}
}

func TestConnectCodexKeepsTheModelsAskedAndRefusesOthers(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", `{"model":"not-served"}`)
	if rec.Code != http.StatusUnprocessableEntity && rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "does not serve not-served: pluxy model list shows the models it serves") {
		t.Errorf("connect with a model not served = %d %s", rec.Code, rec.Body)
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after a refused connect = %+v", keys)
	}
	var reply management.ClientConnection
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", `{"model":"fake-gpt-1"}`)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Model != "fake-gpt-1" {
		t.Fatalf("connect with a served model = %d %s", rec.Code, rec.Body)
	}
}

func TestConnectCodexWithNoServedModelLeavesNoKey(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	installClientTools(t, h)
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/codex/connect", "")
	if rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "add an account first") {
		t.Errorf("connect with no served model = %d %s, want a refusal asking for an account", rec.Code, rec.Body)
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after a refused connect = %+v, want the one there was", keys)
	}
	if entries, err := os.ReadDir(filepath.Join(filepath.Dir(cfgPath), "state", "tools")); err == nil && len(entries) > 0 {
		t.Errorf("records after a refused connect: %v", entries)
	}
}

func TestConnectWithoutItsAddOn(t *testing.T) {
	connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/connect", "")
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "pluxy ext install pluxy/claude-code") {
		t.Errorf("connect with no add-on and none bundled = %d %s, want 409 naming the install", rec.Code, rec.Body)
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after a refused connect = %+v, want the one there was", keys)
	}
	if rec := manageCall(t, h, http.MethodPost, "/setup/clients/opencode/connect", ""); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "pluxy ext install pluxy/opencode") {
		t.Errorf("connect opencode with no add-on = %d %s, want 409 naming the install", rec.Code, rec.Body)
	}
	if rec := manageCall(t, h, http.MethodPost, "/setup/clients/vim/connect", ""); rec.Code != http.StatusNotFound {
		t.Errorf("connect vim = %d %s, want 404: pluxy has no add-on for it", rec.Code, rec.Body)
	}
}

func TestConnectWritesWhereALinkPoints(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("making links needs a privilege on Windows")
	}
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	elsewhere := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(elsewhere, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, ".claude", "settings.json")
	if err := os.Mkdir(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	target, err := filepath.EvalSymlinks(elsewhere)
	if err != nil {
		t.Fatal(err)
	}
	code, conn, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || len(conn.Files) != 1 || conn.Files[0].Path != target || conn.Files[0].Change != "changed" {
		t.Fatalf("connect through a link = %d %s, want the file it points to changed", code, body)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the link after connect: %v, %v; want it kept", fi, err)
	}
	if b, _ := os.ReadFile(elsewhere); writtenToken(b) == "" {
		t.Errorf("the file the link points to has no key after connect:\n%s", b)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	if b, _ := os.ReadFile(elsewhere); string(b) != "{}\n" {
		t.Errorf("the file the link points to after disconnect = %q, want it as it was", b)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link after disconnect: %v, %v; want it kept", fi, err)
	}
}

func TestConnectRefusedFileLeavesNoKey(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startManagementCore(t, servingCore)
	installClientTools(t, h)
	files := map[string]string{
		"claude-code": filepath.Join(home, ".claude", "settings.json"),
		"codex":       filepath.Join(home, ".codex", "config.toml"),
	}
	refused := map[string]string{
		"claude-code": `{"env": `,
		"codex":       "cli_auth_credentials_store = \"keyring\"\n",
	}
	for tool, p := range files {
		writeTestFile(t, p, refused[tool])
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/connect", "")
		if rec.Code != http.StatusUnprocessableEntity || errorCodeOf(t, rec) != "refused" {
			t.Errorf("connect %s on a file it cannot change = %d %s, want 422 refused", tool, rec.Code, rec.Body)
		}
		if b, _ := os.ReadFile(p); string(b) != refused[tool] {
			t.Errorf("%s's file changed on a refused connect: %q", tool, b)
		}
		if keys := clientKeys(t, h); len(keys) != 1 {
			t.Errorf("client keys after a refused connect of %s = %+v, want the one there was", tool, keys)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(filepath.Dir(cfgPath), "state", "tools")); err == nil && len(entries) > 0 {
		t.Errorf("records after refused connects: %v", entries)
	}
}

func ownAddr(t *testing.T) string {
	t.Helper()
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			return n.IP.String()
		}
	}
	t.Skip("this machine has no address but loopback")
	return ""
}

func TestAtCore(t *testing.T) {
	own := ownAddr(t)
	own4 := netip.MustParseAddr(own).Unmap().Is4()
	ownURL := "http://" + net.JoinHostPort(own, "8317")
	every4, every6, one := coreAddress("0.0.0.0:8317", false), coreAddress("[::]:8317", false), coreAddress("10.0.0.2:8317", false)
	type match struct {
		address, core string
		want          bool
	}
	check := func(t *testing.T, cases []match) {
		t.Helper()
		for _, c := range cases {
			if got := atCore(c.address, c.core); got != c.want {
				t.Errorf("atCore(%q, %q) = %v, want %v", c.address, c.core, got, c.want)
			}
		}
	}
	dualStack := func(t *testing.T, both bool) {
		was := wildcardDualStack
		wildcardDualStack = func() bool { return both }
		t.Cleanup(func() { wildcardDualStack = was })
	}

	for _, both := range []bool{false, true} {
		dualStack(t, both)
		check(t, []match{
			{"http://127.0.0.1:8317", every4, true},
			{"http://127.0.0.2:8317", every4, true},
			{"http://[::1]:8317", every6, true},
			{ownURL, every4, own4 || both},
			{ownURL, every6, !own4 || both},
			{ownURL, coreAddress(":8317", false), own4 || both},
			{"http://198.51.100.9:8317", every4, false},
			{"http://[2001:db8::9]:8317", every6, false},
			{"http://127.0.0.1:8318", every4, false},
			{"https://127.0.0.1:8317", every4, false},
			{"http://127.0.0.1:8317/", every4, false},
			{"http://127.0.0.1", every4, false},
			{"http://10.0.0.2:8317", one, true},
			{"http://127.0.0.1:8317", one, false},
			{"http://localhost:8317", coreAddress("127.0.0.1:8317", false), false},
			{"https://127.0.0.1:8317", coreAddress("127.0.0.1:8317", true), true},
			{"http://anything", "", false},
			{"http://127.0.0.1:8317", "", false},
		})
	}
	dualStack(t, false)
	check(t, []match{
		{"http://[::1]:8317", every4, false},
		{"http://[::1]:8317", coreAddress(":8317", false), false},
		{"http://127.0.0.1:8317", every6, false},
		{"http://localhost:8317", every4, false},
		{"http://localhost:8317", every6, false},
	})
	dualStack(t, true)
	check(t, []match{
		{"http://[::1]:8317", every4, true},
		{"http://127.0.0.1:8317", every6, true},
		{"http://localhost:8317", every4, true},
		{"http://localhost:8317", every6, true},
		{"http://[::ffff:127.0.0.1]:8317", every4, true},
	})
	if !atCoreV1("http://127.0.0.1:8317/v1", every4) || atCoreV1("http://127.0.0.1:8317", every4) {
		t.Error("atCoreV1 does not want /v1 after core's address")
	}
	if atCoreV1("http://127.0.0.1:8317/v1", "") {
		t.Error("atCoreV1 matches an address when core's is not known")
	}
}

func TestWildcardDualStack(t *testing.T) {
	if runtime.GOOS == "windows" && os.Getenv("CI") == "" {
		t.Skip("a listener on 0.0.0.0 makes Windows Firewall ask the user to allow it; CI's Windows runners do not ask")
	}
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Skip(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	c, err := net.DialTimeout("tcp", net.JoinHostPort("::1", port), 5*time.Second)
	if c != nil {
		c.Close()
	}
	if reached := err == nil; wildcardDualStack() != reached {
		t.Errorf("wildcardDualStack() = %v, but a connection to [::1]:%s reached a listener on 0.0.0.0: %v (%v)", wildcardDualStack(), port, reached, err)
	}
}

func piPluginFiles() map[string]string {
	const dir = ".pi/agent/" + piAdapterFolder + "/"
	return map[string]string{
		dir + ".pluxy-adapter.json": `{"package":"pluxy/pi-setup","version":"1"}`,
		dir + "package.json":        `{"name":"pluxy-pi-provider","pi":{"extensions":["./extensions/index.ts"]}}`,
		dir + "extensions/index.ts": "export default function () {}\n",
	}
}

func writePiPlugin(t *testing.T, home string) {
	t.Helper()
	for path, contents := range piPluginFiles() {
		writeTestFile(t, filepath.Join(home, path), contents)
	}
}

func TestConnectedAtEveryInterface(t *testing.T) {
	own := ownAddr(t)
	if !netip.MustParseAddr(own).Unmap().Is4() && !wildcardDualStack() {
		t.Skipf("this machine's address %s is IPv6, which a listener on 0.0.0.0 does not take here", own)
	}
	core := coreAddress("0.0.0.0:8317", false)
	reached := "http://" + net.JoinHostPort(own, "8317")
	home := connectHome(t)
	c, h := startConnectCore(t, strings.Replace(servingCore, `"listen":"127.0.0.1:8317"`, `"listen":"0.0.0.0:8317"`, 1))
	installClientTools(t, h, "opencode", "pi-setup", "omp-setup")
	for _, tool := range []string{"opencode", "pi", "omp"} {
		snip, _ := ClientSnippetFor(tool, reached, connectKey, "")
		for _, f := range snip.Files {
			rest, ok := homeRelative(f.Path)
			if !ok {
				t.Logf("%s keeps %q outside the home folder on this system", tool, f.Path)
				continue
			}
			writeTestFile(t, filepath.Join(home, rest), f.Content)
		}
		if tool == "pi" {
			writePiPlugin(t, home)
		}
		spec, _ := clientSpecByID(tool)
		if state := c.inspectAddon(context.Background(), spec, home, core).state; state != stateConfigured {
			t.Errorf("%s at %s reads %q against %s", tool, reached, state, core)
		}
	}

	code, reply, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || reply.Client.State != stateConfigured {
		t.Fatalf("connect with listen 0.0.0.0 = %d %s", code, body)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".claude", "settings.json")); !strings.Contains(string(b), `"ANTHROPIC_BASE_URL": "http://127.0.0.1:8317"`) {
		t.Errorf("connect with listen 0.0.0.0 wrote:\n%s", b)
	}
}

func TestDisconnectKeepsAnEditMadeSinceTheConnect(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, settings, "{\n  \"theme\": \"dark\"\n}\n")
	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	b, _ := os.ReadFile(settings)
	writeTestFile(t, settings, strings.Replace(string(b), `"theme": "dark"`, `"theme": "light"`, 1))
	code, off, body := connectCall(t, h, "disconnect", "claude-code")
	if code != http.StatusOK || off.Files[0].Change != management.ClientFileMerged {
		t.Fatalf("disconnect after an edit = %d %s, want merged", code, body)
	}
	if b, _ := os.ReadFile(settings); !strings.Contains(string(b), `"theme": "light"`) || strings.Contains(string(b), "ANTHROPIC_AUTH_TOKEN") {
		t.Errorf("settings after disconnect:\n%s", b)
	}
}

func TestDisconnectWithNothingToPutBack(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startManagementCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, settings, "{}\n")
	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	if err := os.RemoveAll(filepath.Join(filepath.Dir(cfgPath), "state", "tool-data")); err != nil {
		t.Fatal(err)
	}
	connected, _ := os.ReadFile(settings)
	code, _, body := connectCall(t, h, "disconnect", "claude-code")
	if code != http.StatusConflict || !strings.Contains(body, "Change "+strings.ReplaceAll(displayPath("~/.claude/settings.json"), `\`, `\\`)+" by hand") {
		t.Fatalf("disconnect with the add-on's copy lost = %d %s, want 409 saying what to change", code, body)
	}
	if b, _ := os.ReadFile(settings); string(b) != string(connected) {
		t.Errorf("a disconnect with nothing to put back changed the file:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(cfgPath), "state", "tools", "claude-code.json")); !os.IsNotExist(err) {
		t.Errorf("the record is still there: %v", err)
	}
	if keys := clientKeys(t, h); len(keys) != 2 {
		t.Errorf("client keys = %+v, want the key the file still sends kept", keys)
	}
	if code, _, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusConflict || !strings.Contains(body, "pluxy has nothing to undo for Claude Code") {
		t.Errorf("disconnect again = %d %s", code, body)
	}
}

func TestConnectCodexBeforeItsFirstRun(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	code, reply, body := connectCall(t, h, "connect", "codex")
	if code != http.StatusOK || len(reply.Files) != 3 ||
		reply.Files[0] != (management.ClientConnectionFile{Path: displayPath("~/.codex/config.toml"), Change: management.ClientFileCreated}) ||
		reply.Files[1] != (management.ClientConnectionFile{Path: displayPath("~/.codex/pluxy-model-catalog.json"), Change: management.ClientFileCreated}) ||
		reply.Files[2] != (management.ClientConnectionFile{Path: displayPath("~/.codex/auth.json"), Change: management.ClientFileCreated}) {
		t.Fatalf("connect with no ~/.codex = %d %s", code, body)
	}
	if reply.Client.State != stateConfigured {
		t.Errorf("config after connect reads %q", reply.Client.State)
	}
	code, off, body := connectCall(t, h, "disconnect", "codex")
	if code != http.StatusOK || len(off.Files) != 3 || off.Files[0].Change != management.ClientFileRemoved || off.Files[1].Change != management.ClientFileRemoved || off.Files[2].Change != management.ClientFileRemoved {
		t.Fatalf("disconnect = %d %s", code, body)
	}
	for _, name := range []string{"config.toml", "pluxy-model-catalog.json", "auth.json"} {
		if _, err := os.Stat(filepath.Join(home, ".codex", name)); !os.IsNotExist(err) {
			t.Errorf("%s after disconnect: %v", name, err)
		}
	}
	if fi, err := os.Stat(filepath.Join(home, ".codex")); err != nil || !fi.IsDir() {
		t.Errorf("~/.codex after disconnect: %v, want the folder kept", err)
	}
}

func TestDetectionReadsThroughTheAddOns(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	state := func(tool string) string {
		spec, _ := clientSpecByID(tool)
		got := c.inspectAddon(context.Background(), spec, home, connectURL).state
		return got
	}
	claudeEnv := func(base string) string {
		return `{"env": {"ANTHROPIC_BASE_URL": "` + base + `", "ANTHROPIC_AUTH_TOKEN": "sk-client", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1", "CLAUDE_CODE_AUTO_MODE_SERVER": "0"}}`
	}
	claude := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, claude, claudeEnv(connectURL))
	if got := state("claude-code"); got != stateNotConfigured {
		t.Errorf("a configured file with the add-on not installed reads %q, want %q", got, stateNotConfigured)
	}
	installClientTools(t, h)

	for _, step := range []struct {
		name, file, want string
	}{
		{"no file", "", stateNotConfigured},
		{"empty file", " \n", stateNotConfigured},
		{"no base URL", `{"env": {"OTHER": "x"}}`, stateNotConfigured},
		{"configured", claudeEnv(connectURL), stateConfigured},
		{"localhost is another address", claudeEnv("http://localhost:8317"), stateNeedsUpdate},
		{"a final slash is another address", claudeEnv(connectURL + "/"), stateNeedsUpdate},
		{"another port", claudeEnv("http://127.0.0.1:9999"), stateNeedsUpdate},
		{"flags missing", `{"env": {"ANTHROPIC_BASE_URL": "http://127.0.0.1:8317", "ANTHROPIC_AUTH_TOKEN": "sk"}}`, stateNeedsUpdate},
		{"not JSON", `{"env": `, stateRefused},
		{"a number in env", `{"env": {"ANTHROPIC_BASE_URL": "` + connectURL + `", "ANTHROPIC_AUTH_TOKEN": "sk", "CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": 1, "CLAUDE_CODE_AUTO_MODE_SERVER": 0}}`, stateConfigured},
		{"an object in env", `{"env": {"ANTHROPIC_BASE_URL": {}}}`, stateRefused},
		{"not an object", `[]`, stateRefused},
	} {
		if step.file == "" {
			os.Remove(claude)
		} else {
			writeTestFile(t, claude, step.file)
		}
		if got := state("claude-code"); got != step.want {
			t.Errorf("claude-code, %s: state %q, want %q", step.name, got, step.want)
		}
	}

	codex := filepath.Join(home, ".codex", "config.toml")
	codexAuth := filepath.Join(home, ".codex", "auth.json")
	const pointed = "openai_base_url = \"http://127.0.0.1:8317/v1\"\nmodel_catalog_json = \"pluxy-model-catalog.json\"\n"
	const earlier = "model_provider = \"pluxy\"\n[model_providers.pluxy]\nname = \"pluxy\"\nbase_url = \"http://127.0.0.1:8317/v1\"\nwire_api = \"responses\"\nexperimental_bearer_token = \"sk-client\"\n"
	writeTestFile(t, codexAuth, `{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-client"}`)
	for _, step := range []struct {
		name, file, want string
	}{
		{"no file", "", stateNotConfigured},
		{"not pointed at pluxy", "model = \"x\"\n", stateNotConfigured},
		{"pointed at pluxy", pointed, stateConfigured},
		{"pointed with no model list", "openai_base_url = \"http://127.0.0.1:8317/v1\"\n", stateConfigured},
		{"another address", strings.Replace(pointed, "8317", "9999", 1), stateNeedsUpdate},
		{"another provider chosen", "model_provider = \"ollama\"\n" + pointed, stateNeedsUpdate},
		{"the provider an earlier pluxy wrote", earlier, stateNeedsUpdate},
		{"the keychain", "cli_auth_credentials_store = \"keyring\"\n" + pointed, stateRefused},
		{"not TOML", "model = \n", stateRefused},
	} {
		if step.file == "" {
			os.Remove(codex)
		} else {
			writeTestFile(t, codex, step.file)
		}
		if got := state("codex"); got != step.want {
			t.Errorf("codex, %s: state %q, want %q", step.name, got, step.want)
		}
	}

	writeTestFile(t, codex, pointed)
	writeTestFile(t, codexAuth, chatGPTSignIn)
	if got := state("codex"); got != stateNeedsUpdate {
		t.Errorf("codex pointed at pluxy but signed in with ChatGPT reads %q, want %q", got, stateNeedsUpdate)
	}
	os.Remove(codex)
	os.Remove(codexAuth)
	code, reply, body := connectCall(t, h, "connect", "codex")
	if code != http.StatusOK || reply.Client.State != stateConfigured || state("codex") != stateConfigured {
		t.Fatalf("connect codex = %d %s, state %q", code, body, state("codex"))
	}
	b, _ := os.ReadFile(codex)
	writeTestFile(t, codex, strings.Replace(string(b), "127.0.0.1:8317", "localhost:8317", 1))
	if got := state("codex"); got != stateNeedsUpdate {
		t.Errorf("codex pointed at localhost reads %q, want %q", got, stateNeedsUpdate)
	}
}

func TestClientSnippetsReadThroughTheAddOns(t *testing.T) {
	const model = "claude-sonnet-5-5"
	tools := []struct{ tool, crate string }{{"claude-code", ""}}
	for _, tc := range connectCases {
		tools = append(tools, struct{ tool, crate string }{tc.tool, tc.crate})
	}
	for _, tc := range tools {
		t.Run(tc.tool, func(t *testing.T) {
			home := connectHome(t)
			c, h := startConnectCore(t, servingCore)
			if tc.crate == "" {
				installClientTools(t, h)
			} else {
				installClientTools(t, h, tc.crate)
			}
			snip, ok := ClientSnippetFor(tc.tool, connectURL, connectKey, model)
			if !ok || len(snip.Files) == 0 {
				t.Fatalf("no paste text for %s", tc.tool)
			}
			for _, f := range snip.Files {
				rest, ok := homeRelative(f.Path)
				if !ok {
					t.Skipf("%s keeps %s outside the home folder on this system", tc.tool, f.Path)
				}
				writeTestFile(t, filepath.Join(home, rest), f.Content)
			}
			if tc.tool == "pi" {
				writePiPlugin(t, home)
			}
			spec, _ := clientSpecByID(tc.tool)
			if got := c.inspectAddon(context.Background(), spec, home, connectURL).state; got != stateConfigured {
				t.Errorf("%s's paste text reads %q, want %q:\n%+v", tc.tool, got, stateConfigured, snip.Files)
			}
		})
	}
}

func TestEveryConnectableToolHasPasteText(t *testing.T) {
	for _, id := range connectableTools() {
		if !slices.Contains(ClientSnippetTools, id) {
			t.Errorf("%s can be connected but is not in ClientSnippetTools", id)
		}
		if snip, ok := ClientSnippetFor(id, connectURL, connectKey, ""); !ok || snip.Tool != id || len(snip.Files) == 0 {
			t.Errorf("%s has no paste text: %+v", id, snip)
		}
	}
	for _, id := range ClientSnippetTools {
		if !connectable(id) {
			t.Errorf("%s has paste text but pluxy cannot connect it", id)
		}
	}
}

func TestConnectHonoursTheFolderVariablesOfTheTools(t *testing.T) {
	home := connectHome(t)
	elsewhere, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claudeDir, codexDir := filepath.Join(elsewhere, "claude"), filepath.Join(elsewhere, "codex")
	t.Setenv("CLAUDE_CONFIG_DIR", claudeDir)
	t.Setenv("CODEX_HOME", codexDir)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)

	code, reply, body := connectCall(t, h, "connect", "claude-code")
	want := filepath.Join(claudeDir, "settings.json")
	if code != http.StatusOK || len(reply.Files) != 1 || reply.Files[0] != (management.ClientConnectionFile{Path: want, Change: management.ClientFileCreated}) || reply.Client.State != stateConfigured {
		t.Fatalf("connect claude-code = %d %s, want %s created", code, body, want)
	}
	if reply.Client.Config != want {
		t.Errorf("client.config = %q, want %q", reply.Client.Config, want)
	}
	if _, err := os.Stat(filepath.Join(home, ".claude")); !os.IsNotExist(err) {
		t.Errorf("~/.claude exists although CLAUDE_CONFIG_DIR names another folder: %v", err)
	}

	code, reply, body = connectCall(t, h, "connect", "codex")
	wantCodex := filepath.Join(codexDir, "config.toml")
	if code != http.StatusOK || len(reply.Files) != 3 || reply.Files[0] != (management.ClientConnectionFile{Path: wantCodex, Change: management.ClientFileCreated}) ||
		reply.Files[2] != (management.ClientConnectionFile{Path: filepath.Join(codexDir, "auth.json"), Change: management.ClientFileCreated}) || reply.Client.State != stateConfigured {
		t.Fatalf("connect codex = %d %s", code, body)
	}
	if reply.Client.Config != wantCodex {
		t.Errorf("codex client.config = %q, want %q", reply.Client.Config, wantCodex)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Errorf("~/.codex exists although CODEX_HOME names another folder: %v", err)
	}

	for _, tool := range []string{"claude-code", "codex"} {
		if code, _, body := connectCall(t, h, "disconnect", tool); code != http.StatusOK {
			t.Fatalf("disconnect %s = %d %s", tool, code, body)
		}
	}
	for _, p := range []string{filepath.Join(claudeDir, "settings.json"), filepath.Join(codexDir, "config.toml"), filepath.Join(codexDir, "auth.json")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s after disconnect: %v", p, err)
		}
	}
}

func TestHomePathKeepsNativeSeparatorsOutsideHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "AppData", "Local"))
	inHome := filepath.Join(home, ".claude", "settings.json")
	if got := homePath(home, inHome); got != displayPath("~/.claude/settings.json") {
		t.Errorf("homePath(inHome) = %q, want %q", got, displayPath("~/.claude/settings.json"))
	}
	outside := filepath.Join(t.TempDir(), "claude", "settings.json")
	if got := homePath(home, outside); got != outside {
		t.Errorf("homePath(outside) = %q, want %q", got, outside)
	}
	if got := homePath(home, `\\?\`+outside); got != outside {
		t.Errorf("homePath(extended) = %q, want %q", got, outside)
	}
}

func TestHomePathNamesLocalAppDataOnWindows(t *testing.T) {
	home := t.TempDir()
	local := filepath.Join(home, "AppData", "Local")
	hermes := filepath.Join(local, "hermes", "config.yaml")
	for _, tc := range []struct{ goos, local, want string }{
		{"windows", local, `%LOCALAPPDATA%\hermes\config.yaml`},
		{"windows", " " + local + " ", `%LOCALAPPDATA%\hermes\config.yaml`},
		{"windows", "", `%USERPROFILE%\AppData\Local\hermes\config.yaml`},
		{"windows", filepath.Join("AppData", "Local"), `%USERPROFILE%\AppData\Local\hermes\config.yaml`},
		{"linux", local, "~/AppData/Local/hermes/config.yaml"},
	} {
		if got := homePathOn(tc.goos, home, tc.local, hermes); got != tc.want {
			t.Errorf("homePathOn(%s, LOCALAPPDATA=%q) = %q, want %q", tc.goos, tc.local, got, tc.want)
		}
	}
	inside := filepath.Join(local, "Temp", "home")
	if got, want := homePathOn("windows", inside, local, filepath.Join(inside, ".pi", "agent", "pluxy.json")), `%USERPROFILE%\.pi\agent\pluxy.json`; got != want {
		t.Errorf("homePathOn(a home inside LOCALAPPDATA) = %q, want %q", got, want)
	}
}

func TestDisconnectKeepsTheIndentOfAFile(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	writeTestFile(t, settings, "{\n    \"theme\": \"dark\",\n    \"permissions\": {\n        \"allow\": [\"Bash(ls)\"]\n    }\n}\n")
	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	b, _ := os.ReadFile(settings)
	writeTestFile(t, settings, strings.Replace(string(b), `"theme": "dark"`, `"theme": "light"`, 1))
	if code, off, body := connectCall(t, h, "disconnect", "claude-code"); code != http.StatusOK || off.Files[0].Change != management.ClientFileMerged {
		t.Fatalf("disconnect after an edit = %d %s, want merged", code, body)
	}
	want := "{\n    \"theme\": \"light\",\n    \"permissions\": {\n        \"allow\": [\n            \"Bash(ls)\"\n        ]\n    }\n}\n"
	if got, _ := os.ReadFile(settings); string(got) != want {
		t.Errorf("settings after disconnect:\n%s\nwant\n%s", got, want)
	}
}

func TestInspectionSeparatesARefusedFileFromAnAddOnThatCannotRun(t *testing.T) {
	for _, c := range []struct {
		code    string
		unknown bool
		refuses bool
	}{
		{"refused", false, true},
		{"invalid_request", false, true},
		{"permission", false, true},
		{"extension_unavailable", false, false},
		{"extension_crashed", false, false},
		{"incompatible", false, false},
		{"refused", true, false},
	} {
		err := fmt.Errorf("add-on: %w", &host.AppToolError{Code: c.code, Unknown: c.unknown})
		if got := refusesTheFile(err); got != c.refuses {
			t.Errorf("refusesTheFile(%s, unknown %v) = %v, want %v", c.code, c.unknown, got, c.refuses)
		}
	}
}

func TestConnectNamesCodexByItsProductName(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, reply, body := connectCall(t, h, "connect", "codex")
	if code != http.StatusOK || reply.Client.Name != "Codex" || reply.Key == nil || reply.Key.Label != "Codex" {
		t.Errorf("connect codex = %d %s, want Codex as its name and its key's label", code, body)
	}
	if name := ClientToolName("codex-cli"); name != "Codex" {
		t.Errorf("ClientToolName(codex-cli) = %q, want Codex", name)
	}
}

func TestConnectClaudeCodeWithNoModelServedRefusesAndWritesNothing(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	code, _, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusUnprocessableEntity || !strings.Contains(body, "pluxy serves no model yet, and Claude Code needs one to start with: add an account first") {
		t.Errorf("connect with no model served = %d %s, want 422 saying to add an account", code, body)
	}
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/connect", `{"model":"opus"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "add an account first") {
		t.Errorf("connect with the opus alias and no model served = %d %s, want 422 saying to add an account", rec.Code, rec.Body)
	}
	if _, err := os.Stat(settings); !os.IsNotExist(err) {
		t.Errorf("connect with no model served wrote %s (%v)", settings, err)
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after a refused connect = %+v, want the old one alone", keys)
	}
}

func TestReconnectClaudeCodeReplacesOnlyTheModelsPluxyDoesNotServe(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	settings := filepath.Join(home, ".claude", "settings.json")
	if code, _, body := connectCall(t, h, "connect", "claude-code"); code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	served := `"ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-sonnet-5-5"`
	if !strings.Contains(string(b), served) {
		t.Fatalf("settings after connect lack %s:\n%s", served, b)
	}
	writeTestFile(t, settings, strings.Replace(string(b), served, `"ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-opus-5-5"`, 1))

	code, again, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK {
		t.Fatalf("connect again = %d %s", code, body)
	}
	want := []management.ClientModelChange{{What: "opus", From: "claude-opus-5-5", To: "claude-sonnet-5-5"}}
	if !reflect.DeepEqual(again.Replaced, want) {
		t.Errorf("connect again replaced %+v, want %+v", again.Replaced, want)
	}
	after, _ := os.ReadFile(settings)
	for _, role := range []string{"OPUS", "SONNET", "HAIKU"} {
		if want := `"ANTHROPIC_DEFAULT_` + role + `_MODEL": "claude-sonnet-5-5"`; !strings.Contains(string(after), want) {
			t.Errorf("settings after connect again lack %s:\n%s", want, after)
		}
	}

	code, third, body := connectCall(t, h, "connect", "claude-code")
	if code != http.StatusOK || len(third.Replaced) != 0 || third.Files[0].Change != management.ClientFileUnchanged {
		t.Errorf("a connect with every model served = %d %+v %s, want nothing replaced and the file unchanged", code, third, body)
	}
}

func TestClaudeCodeModelsAnswersWhatConnectWouldPickWithoutTheAddOn(t *testing.T) {
	h, _ := startManagementCore(t, servingCore)
	ask := func(tool, body string) (int, management.ClaudeCodeModels, string) {
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/models", body)
		var got management.ClaudeCodeModels
		_ = json.Unmarshal(rec.Body.Bytes(), &got)
		return rec.Code, got, rec.Body.String()
	}

	code, got, body := ask("claude-code", `{"settings":{"state":"not-configured"}}`)
	want := management.ClaudeCodeModels{
		Models:           map[string]string{"opus": "claude-sonnet-5-5", "sonnet": "claude-sonnet-5-5", "haiku": "claude-sonnet-5-5", "fable": ""},
		StartupModel:     "opus",
		Preselected:      "claude-sonnet-5-5",
		MaxContextTokens: 1000000,
	}
	if code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("a file Claude Code has not written = %d %s, want %+v", code, body, want)
	}

	code, got, body = ask("claude", `{"settings":{"state":"configured","opus":"claude-opus-5-5","sonnet":"claude-sonnet-5-5","haiku":"claude-sonnet-5-5","sonnet_1m":true,"startup_model":"claude-opus-5-5 [1m]","subagent_model":"haiku"}}`)
	want = management.ClaudeCodeModels{
		Models:        map[string]string{"opus": "claude-sonnet-5-5", "sonnet": "claude-sonnet-5-5", "haiku": "claude-sonnet-5-5", "fable": ""},
		StartupModel:  "opus [1m]",
		SubagentModel: "haiku",
		Replaced: []management.ClientModelChange{
			{What: "opus", From: "claude-opus-5-5", To: "claude-sonnet-5-5"},
			{What: "startup", From: "claude-opus-5-5 [1m]", To: "opus [1m]"},
		},
		MaxContextTokens: 1000000,
	}
	if code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("a configured file naming a model pluxy does not serve = %d %s, want %+v", code, body, want)
	}

	code, got, body = ask("claude-code", `{"settings":{"state":"needs-update","opus":"opus","sonnet":"opus","haiku":"opus","startup_model":"opus"}}`)
	want = management.ClaudeCodeModels{
		Models:       map[string]string{"opus": "claude-sonnet-5-5", "sonnet": "claude-sonnet-5-5", "haiku": "claude-sonnet-5-5", "fable": ""},
		StartupModel: "opus",
		Replaced: []management.ClientModelChange{
			{What: "opus", From: "opus", To: "claude-sonnet-5-5"},
			{What: "sonnet", From: "opus", To: "claude-sonnet-5-5"},
			{What: "haiku", From: "opus", To: "claude-sonnet-5-5"},
		},
		MaxContextTokens: 1000000,
	}
	if code != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("a file at another address whose tiers hold an alias = %d %s, want %+v", code, body, want)
	}

	if code, _, body := ask("claude-code", `{"settings":{"state":"refused","reason":"not ours"}}`); code != http.StatusUnprocessableEntity || !strings.Contains(body, "not ours") {
		t.Errorf("a refused file = %d %s, want 422 with the reason", code, body)
	}
	if code, _, body := ask("claude-code", `{}`); code != http.StatusBadRequest {
		t.Errorf("no settings = %d %s, want 400", code, body)
	}
	if code, _, body := ask("codex", `{"settings":{"state":"not-configured"}}`); code != http.StatusNotFound {
		t.Errorf("another tool = %d %s, want 404", code, body)
	}
}

func TestClaudeCodeModelsTakeTheNearestTierThePoolServes(t *testing.T) {
	ask := func(t *testing.T, models, settings string) management.ClaudeCodeModels {
		t.Helper()
		h, _ := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":`+
			models+`,"credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`)
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/models", `{"settings":`+settings+`}`)
		var got management.ClaudeCodeModels
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil {
			t.Fatalf("models = %d %s", rec.Code, rec.Body)
		}
		return got
	}
	t.Run("a tier filled from another tier is not a served tier", func(t *testing.T) {
		got := ask(t, `["claude-fable-5-1","claude-haiku-4-5"]`, `{"state":"needs-update","sonnet":"sonnet"}`)
		want := management.ClaudeCodeModels{
			Models:           map[string]string{"opus": "claude-fable-5-1", "sonnet": "claude-haiku-4-5", "haiku": "claude-haiku-4-5", "fable": "claude-fable-5-1"},
			Replaced:         []management.ClientModelChange{{What: "sonnet", From: "sonnet", To: "claude-haiku-4-5"}},
			Preselected:      "claude-fable-5-1",
			MaxContextTokens: 1000000,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v: Haiku is one tier from Sonnet, Fable two", got, want)
		}
	})
	t.Run("an alias the pool serves in another letter case", func(t *testing.T) {
		got := ask(t, `["opus","claude-haiku-4-5"]`, `{"state":"configured","opus":"OPUS","sonnet":"OPUS","haiku":"claude-haiku-4-5","startup_model":"opus"}`)
		want := management.ClaudeCodeModels{
			Models:           map[string]string{"opus": "OPUS", "sonnet": "OPUS", "haiku": "claude-haiku-4-5", "fable": ""},
			StartupModel:     "opus",
			MaxContextTokens: 200000,
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v, want %+v: pluxy serves OPUS as opus", got, want)
		}
	})
}

func TestClaudeCodeTiersPassOverModelsThatDoNotAnswerChat(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "claude-fable-5-1", OutputModalities: []string{"audio"}}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "claude-haiku-4-5"}, Extension: "pluxy/fake"},
	}
	ids, own := claudeCodeServed(served)
	choice, err := claudeCodeChoice(claudeCodeFirstRun, ids, own, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range claudeRoles {
		if m := choice.models[r]; m == "claude-fable-5-1" {
			t.Errorf("the %s tier = %s, a model that does not answer chat", r, m)
		}
	}
	if choice.models["opus"] != "claude-haiku-4-5" {
		t.Errorf("the Opus tier = %q, want claude-haiku-4-5, the only chat model", choice.models["opus"])
	}
}
