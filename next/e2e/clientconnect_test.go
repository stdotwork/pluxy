package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/examples/oauth/oauthtest"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

func TestClientConnect(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	fakeBin := t.TempDir()
	writeFakeTool(t, fakeBin, "codex", "sleep 1\necho 0.1.0")
	env := isolatedSetupEnv(home, fakeBin)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":         "127.0.0.1:0",
		"client_keys":    []string{clientKey},
		"management_key": managementKeyHash,
	})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, logs, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	client := &mgmt.Client{URL: base, Key: managementKey}
	ctx := context.Background()
	installClientAddOns(t, base)

	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	original := "{\n  \"env\": {\n    \"ANTHROPIC_API_KEY\": \"sk-ant-made-up\"\n  },\n  \"theme\": \"dark\"\n}\n"
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	accepts := func(key string) int {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
		req.Header.Set("Authorization", "Bearer "+key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	var made []string
	secretFree := func(what, text string) {
		t.Helper()
		for _, k := range append([]string{managementKey, clientKey}, made...) {
			if strings.Contains(text, k) {
				t.Errorf("%s holds a key's value:\n%s", what, text)
			}
		}
	}

	cliEnv := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	r := runCLI(t, cliEnv, "client", "connect", "claude-code")
	if r.code != 6 || !strings.Contains(r.stderr, "pluxy serves no model yet, and Claude Code needs one to start with: add an account first") {
		t.Fatalf("pluxy client connect claude-code with no served model: %s", r)
	}
	if b, _ := os.ReadFile(settings); string(b) != original {
		t.Errorf("a refused connect changed Claude Code's settings:\n%s", b)
	}
	if err := os.Mkdir(filepath.Join(home, ".codex"), 0o700); err != nil {
		t.Fatal(err)
	}
	r = runCLI(t, cliEnv, "client", "connect", "codex")
	if r.code == 0 || !strings.Contains(r.stdout+r.stderr, "add an account first") {
		t.Fatalf("pluxy client connect codex with no served model: %s", r)
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "config.toml")); !os.IsNotExist(err) {
		t.Errorf("a refused connect wrote config.toml: %v", err)
	}
	var apiErr *mgmt.APIError
	if _, err := client.ConnectClient(ctx, "opencode", "", ""); !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnprocessableEntity {
		t.Errorf("connect opencode with no served model: %v", err)
	}
	if _, err := client.ConnectClient(ctx, "vim", "", ""); !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
		t.Errorf("connect vim: %v", err)
	}
	if keys, err := client.ClientKeys(ctx); err != nil || len(keys) != 1 {
		t.Errorf("client keys after refused connects: %+v %v", keys, err)
	}
	srv := oauthtest.New(t)
	var withAccount map[string]any
	if raw, err := os.ReadFile(cfgPath); err != nil || json.Unmarshal(raw, &withAccount) != nil {
		t.Fatalf("reading %s: %v", cfgPath, err)
	}
	withAccount["extension"] = map[string]any{
		"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
		"accounts": []any{map[string]any{
			"id": "walk", "models": []string{"claude-opus-5-5"},
			"settings":   map[string]string{"base_url": srv.URL},
			"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text")},
		}},
	}
	cfg, _ = json.Marshal(withAccount)
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Call(ctx, http.MethodPost, "/reload", nil, nil, nil); err != nil {
		t.Fatalf("reload with an account: %v", err)
	}

	conn, err := client.ConnectClient(ctx, "claude-code", "", "")
	if err != nil {
		t.Fatalf("connect claude-code: %v", err)
	}
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Model string            `json:"model"`
		Env   map[string]string `json:"env"`
		Theme string            `json:"theme"`
	}
	if err := json.Unmarshal(b, &file); err != nil {
		t.Fatalf("settings after connect: %v\n%s", err, b)
	}
	key := file.Env["ANTHROPIC_AUTH_TOKEN"]
	made = append(made, key)
	if file.Env["ANTHROPIC_BASE_URL"] != base || key == "" || file.Theme != "dark" || file.Model != "opus" {
		t.Errorf("settings after connect:\n%s", b)
	}
	if _, ok := file.Env["ANTHROPIC_API_KEY"]; ok {
		t.Errorf("settings still send the API key:\n%s", b)
	}
	if code := accepts(key); code != http.StatusOK {
		t.Errorf("core answers the key connect wrote with %d", code)
	}
	if !conn.KeyMade || conn.Key == nil || conn.Key.Label != "Claude Code" || conn.Model != "claude-opus-5-5" || conn.Client.State != mgmt.ClientStateConfigured || !conn.Client.ConnectedByPluxy {
		t.Errorf("connect reply = %+v", conn)
	}
	raw, _ := json.Marshal(conn)
	secretFree("the connect reply", string(raw))

	s := waitForSetupScan(t, client)
	i := slices.IndexFunc(s.Found.Clients, func(c mgmt.SetupClient) bool { return c.ID == "claude-code" })
	if i < 0 || s.Found.Clients[i].State != mgmt.ClientStateConfigured || !s.Found.Clients[i].ConnectedByPluxy || !s.Found.Clients[i].CanConnect {
		t.Errorf("GET /setup's claude-code after connect: %+v", s.Found.Clients)
	}

	off, err := client.DisconnectClient(ctx, "claude-code")
	if err != nil {
		t.Fatalf("disconnect claude-code: %v", err)
	}
	if b, _ := os.ReadFile(settings); string(b) != original {
		t.Errorf("settings after disconnect = %q, want them as they were", b)
	}
	if !off.KeyRemoved || off.Client.ConnectedByPluxy || off.Client.State != mgmt.ClientStateNotConfigured ||
		len(off.Files) != 1 || off.Files[0].Change != mgmt.ClientFileRestored {
		t.Errorf("disconnect reply = %+v", off)
	}
	for _, k := range made {
		if code := accepts(k); code != http.StatusUnauthorized {
			t.Errorf("a key connect made is answered with %d after disconnect, want 401", code)
		}
	}
	if code := accepts(clientKey); code != http.StatusOK {
		t.Errorf("the key core started with is answered with %d", code)
	}
	if _, err := client.DisconnectClient(ctx, "claude-code"); !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict {
		t.Errorf("disconnect again: %v", err)
	}
	logs.waitFor(t, "setup: disconnected Claude Code")
	for _, k := range made {
		if logs.contains(k) {
			t.Errorf("core's log holds a key connect made")
		}
	}
}

func TestClientConnectKeepsLineEndings(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := isolatedSetupEnv(home, t.TempDir())
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	srv := oauthtest.New(t)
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
	client := &mgmt.Client{URL: base, Key: managementKey}
	installClientAddOns(t, base)

	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	original := "{\r\n  \"env\": {\r\n    \"ANTHROPIC_API_KEY\": \"sk-ant-made-up\"\r\n  },\r\n  \"theme\": \"dark\"\r\n}\r\n"
	if err := os.WriteFile(settings, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := client.ConnectClient(context.Background(), "claude-code", "", ""); err != nil {
		t.Fatalf("connect claude-code: %v", err)
	}
	b, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "ANTHROPIC_AUTH_TOKEN") {
		t.Fatalf("settings after connect hold no key:\n%q", b)
	}
	if strings.Contains(strings.ReplaceAll(string(b), "\r\n", ""), "\n") {
		t.Errorf("connect put a bare line feed into a file that used CRLF:\n%q", b)
	}

	if _, err := client.DisconnectClient(context.Background(), "claude-code"); err != nil {
		t.Fatalf("disconnect claude-code: %v", err)
	}
	if b, _ := os.ReadFile(settings); string(b) != original {
		t.Errorf("settings after disconnect = %q, want them as they were: %q", b, original)
	}
}

func TestClientConnectWritesServedModel(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	env := isolatedSetupEnv(home, t.TempDir())
	srv := oauthtest.New(t)
	codex := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(codex.Close)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, _ := json.Marshal(map[string]any{
		"listen":          "127.0.0.1:0",
		"client_keys":     []string{clientKey},
		"management_key":  managementKeyHash,
		"credentials_dir": filepath.Join(t.TempDir(), "credentials"),
		"extension": map[string]any{
			"manifest": filepath.Join(binDir, "oauth", "pluxy-extension.json"),
			"accounts": []any{map[string]any{
				"id": "walk", "models": []string{"fake-gpt-1", "claude-sonnet-5-5", "gpt-6.1-sol"},
				"settings":   map[string]string{"base_url": srv.URL},
				"credential": map[string]any{"kind": "oauth", "access_token": srv.IssueToken("text")},
			}},
		},
		"extensions": map[string]any{
			"pluxy/codex": map[string]any{"accounts": []any{map[string]any{
				"id": "codex", "models": []string{"gpt-6-luna"}, "settings": map[string]any{"base_url": codex.URL},
				"credential": map[string]any{"kind": "api_key", "api_key": "sk-codex-walk-e2e"},
			}}},
		},
	})
	if err := os.WriteFile(cfgPath, cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	base, _, _, err := startCoreEnv(t, env, filepath.Join(binDir, "pluxy"), "serve", "-config", cfgPath,
		"-bundled", bundledRegistry(t, map[string]string{"pluxy/codex": filepath.Join("codex", "codex")}))
	if err != nil {
		t.Fatal(err)
	}
	client := &mgmt.Client{URL: base, Key: managementKey}
	ctx := context.Background()
	installBundled(t, base, "pluxy/codex")
	installClientAddOns(t, base)

	settings := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settings), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, []byte("{\n  \"model\": \"opus\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conn, err := client.ConnectClient(ctx, "claude-code", "", "")
	if err != nil {
		t.Fatalf("connect claude-code: %v", err)
	}
	if conn.Model != "claude-sonnet-5-5" {
		t.Errorf("connect claude-code started on %q, want the served Sonnet", conn.Model)
	}
	b, _ := os.ReadFile(settings)
	for _, want := range []string{`"model": "opus"`, `"ANTHROPIC_DEFAULT_OPUS_MODEL": "claude-sonnet-5-5"`, `"ANTHROPIC_DEFAULT_SONNET_MODEL": "claude-sonnet-5-5"`, `"ANTHROPIC_DEFAULT_HAIKU_MODEL": "claude-sonnet-5-5"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("claude settings lack %s:\n%s", want, b)
		}
	}
	var written struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(b, &written); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"OPUS", "SONNET", "HAIKU"} {
		resp := postPath(t, ctx, base, "/v1/messages", written.Env["ANTHROPIC_AUTH_TOKEN"],
			`{"model":"`+written.Env["ANTHROPIC_DEFAULT_"+role+"_MODEL"]+`","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("a request for the %s role's model: status %d: %s", role, resp.StatusCode, raw)
		}
	}
	edited := strings.Replace(string(b), "{\n", "{\n  \"theme\": \"dark\",\n", 1)
	if err := os.WriteFile(settings, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.DisconnectClient(ctx, "claude-code"); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(settings)
	if !strings.Contains(string(after), `"model": "opus"`) || strings.Contains(string(after), "ANTHROPIC_DEFAULT_") {
		t.Errorf("claude settings after disconnect:\n%s", after)
	}

	codexPath := filepath.Join(home, ".codex", "config.toml")
	if err := os.MkdirAll(filepath.Dir(codexPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexPath, []byte("model = \"gpt-5-old\"\n\n[projects.\"/w\"]\ntrust_level = \"trusted\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	conn, err = client.ConnectClient(ctx, "codex", "", "")
	if err != nil || conn.Model != "gpt-6-luna" {
		t.Fatalf("connect codex: %+v, %v", conn, err)
	}
	tb, _ := os.ReadFile(codexPath)
	if !strings.Contains(string(tb), `model = "gpt-6-luna"`) {
		t.Errorf("codex config lacks served model:\n%s", tb)
	}
	editedToml := strings.Replace(string(tb), `"trusted"`, `"untrusted"`, 1)
	if err := os.WriteFile(codexPath, []byte(editedToml), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := client.DisconnectClient(ctx, "codex"); err != nil {
		t.Fatal(err)
	}
	afterToml, _ := os.ReadFile(codexPath)
	if !strings.Contains(string(afterToml), `model = "gpt-5-old"`) || !strings.Contains(string(afterToml), `"untrusted"`) {
		t.Errorf("codex config after disconnect did not restore model:\n%s", afterToml)
	}

	cliEnv := append(slices.Clone(env), "PLUXY_URL="+base, "PLUXY_MANAGEMENT_KEY="+managementKey)
	r := runCLI(t, cliEnv, "client", "connect", "codex", "--model", "gpt-6.1-sol")
	if r.code != 0 || !strings.Contains(r.stdout, homeShown("~/.codex/config.toml")+": changed\n") || !strings.Contains(r.stdout, homeShown("~/.codex/pluxy-model-catalog.json")+": created\n") ||
		!strings.Contains(r.stdout, homeShown("~/.codex/auth.json")+": created\n") ||
		!strings.Contains(r.stdout, "pluxy client disconnect codex puts it back.") || !strings.Contains(r.stdout, "\nCodex starts with gpt-6.1-sol.\n") {
		t.Fatalf("pluxy client connect codex --model gpt-6.1-sol: %s", r)
	}
	for _, args := range [][]string{{"client", "connect", "gemini-cli", "--model", "nosuch"}, {"client", "show", "gemini-cli", "--model", "nosuch"}} {
		if r := runCLI(t, cliEnv, args...); r.code == 0 || r.stdout != "" || !strings.Contains(r.stderr, "pluxy does not serve nosuch: pluxy model list shows the models it serves") {
			t.Errorf("pluxy %s: %s", strings.Join(args, " "), r)
		}
	}
	tb, _ = os.ReadFile(codexPath)
	if !strings.Contains(string(tb), `model = "gpt-6.1-sol"`) || !strings.Contains(string(tb), "openai_base_url = \""+base+"/v1\"") ||
		strings.Contains(string(tb), "model_provider") {
		t.Errorf("codex config after --model gpt-6.1-sol:\n%s", tb)
	}
	signIn, _ := os.ReadFile(filepath.Join(home, ".codex", "auth.json"))
	var codexKeyFile struct {
		Mode string `json:"auth_mode"`
		Key  string `json:"OPENAI_API_KEY"`
	}
	_ = json.Unmarshal(signIn, &codexKeyFile)
	codexKey := codexKeyFile.Key
	if codexKey == "" || codexKeyFile.Mode != "apikey" || strings.Contains(r.stdout+r.stderr, codexKey) {
		t.Errorf("Codex's key is missing from its auth.json, or the CLI printed it: %s\n%s", r, signIn)
	}
	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+codexKey)
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusOK {
		t.Errorf("core answers the key written for Codex with %v %v", resp, err)
	} else {
		resp.Body.Close()
	}
	r = runCLI(t, cliEnv, "client", "list", "--json")
	type listedTool struct {
		ID               string `json:"id"`
		Connected        bool   `json:"connected"`
		ConnectedByPluxy bool   `json:"connected_by_pluxy"`
		Model            string `json:"model"`
		Config           string `json:"config"`
	}
	var listed struct {
		Clients []listedTool `json:"clients"`
	}
	if r.code != 0 || json.Unmarshal([]byte(r.stdout), &listed) != nil {
		t.Fatalf("pluxy client list --json: %s", r)
	}
	i := slices.IndexFunc(listed.Clients, func(c listedTool) bool { return c.ID == "codex" })
	if i < 0 || listed.Clients[i] != (listedTool{"codex", true, true, "gpt-6.1-sol", homeShown("~/.codex/config.toml")}) {
		t.Errorf("pluxy client list --json after connecting Codex: %s", r.stdout)
	}
	r = runCLI(t, cliEnv, "client", "disconnect", "codex")
	if r.code != 0 || !strings.Contains(r.stdout, homeShown("~/.codex/pluxy-model-catalog.json")+": removed\n") || !strings.Contains(r.stdout, "The client key pluxy made for it is removed.") {
		t.Errorf("pluxy client disconnect codex: %s", r)
	}
}
