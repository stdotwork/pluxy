package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/toolenv"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

type connectCase struct {
	tool     string
	crate    string
	files    []string
	original map[string]string
}

var connectCases = []connectCase{
	{tool: "opencode", crate: "opencode", files: []string{".config/opencode/opencode.jsonc"},
		original: map[string]string{".config/opencode/opencode.jsonc": "{\n  // mine\n  \"theme\": \"tokyonight\"\n}\n"}},
	{tool: "pi", crate: "pi-setup", files: []string{".pi/agent/pluxy.json", ".pi/agent/settings.json", ".pi/agent/pluxy-models.json"},
		original: map[string]string{".pi/agent/settings.json": "{\n  \"theme\": \"dark\"\n}\n"}},
	{tool: "omp", crate: "omp-setup", files: []string{".omp/agent/models.yml", ".omp/agent/config.yml"},
		original: map[string]string{".omp/agent/config.yml": "theme: dark\n"}},
	{tool: "hermes", crate: "hermes-setup", files: []string{".hermes/config.yaml"},
		original: map[string]string{".hermes/config.yaml": "display:\n  skin: ares\n"}},
	{tool: "grok-build", crate: "grok-setup", files: []string{".grok/config.toml"},
		original: map[string]string{".grok/config.toml": "[ui]\ntheme = \"dark\"\n"}},
	{tool: "gemini-cli", crate: "gemini-setup", files: []string{".gemini/.env", ".gemini/settings.json"},
		original: map[string]string{".gemini/.env": "# mine\nFOO=bar\n", ".gemini/settings.json": "{\n  // mine\n  \"ui\": {\"theme\": \"Dracula\"}\n}\n"}},
	{tool: "aider", crate: "aider-setup", files: []string{".aider.conf.yml"},
		original: map[string]string{".aider.conf.yml": "# mine\ndark-mode: true\nmodel: gpt-4o\n"}},
	{tool: "crush", crate: "crush-setup", files: []string{".config/crush/crush.json"},
		original: map[string]string{".config/crush/crush.json": "{\n  \"options\": {\n    \"debug\": true\n  }\n}\n"}},
	{tool: "kilo", crate: "kilo-setup", files: []string{".config/kilo/kilo.jsonc"},
		original: map[string]string{".config/kilo/kilo.jsonc": "{\n  // mine\n  \"theme\": \"tokyonight\"\n}\n"}},
	{tool: "claude-desktop", crate: "claude-desktop", files: []string{".config/Claude-3p/claude_desktop_config.json", ".config/Claude-3p/configLibrary/00000000-0000-4000-8000-000000831700.json", ".config/Claude-3p/configLibrary/_meta.json"},
		original: map[string]string{".config/Claude-3p/claude_desktop_config.json": "{\n  \"theme\": \"dark\"\n}\n"}},
}

func readAll(t *testing.T, home string, rels []string) string {
	t.Helper()
	var all strings.Builder
	for _, rel := range rels {
		b, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
		if err == nil {
			all.Write(b)
		}
	}
	return all.String()
}

func TestToolConnectInputStartsOnItsOwnProvidersModel(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "claude-opus-5-5"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "claude-sonnet-5-5"}, Extension: "pluxy/claude"},
		{Model: protocol.Model{ID: "fake-gpt-1"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "grok-4.6"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "grok-code-fast-2"}, Extension: "pluxy/xai"},
		{Model: protocol.Model{ID: "gemini-3-pro"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "gemini-3.8-flash"}, Extension: "pluxy/gemini"},
	}
	preview := toolPreview{Config: json.RawMessage(`{"state":"not-configured"}`), Settings: json.RawMessage(`{"state":"not-configured"}`)}
	c := &Core{}
	for id, want := range map[string]string{
		"grok-build":     "grok-code-fast-2",
		"gemini-cli":     "gemini-3.8-flash",
		"claude-desktop": "claude-sonnet-5-5",
		"opencode":       "claude-sonnet-5-5",
		"pi":             "claude-sonnet-5-5",
		"omp":            "claude-sonnet-5-5",
		"hermes":         "claude-sonnet-5-5",
	} {
		t.Run(id, func(t *testing.T) {
			_, chosen, err := c.toolConnectInput(id, "", preview, served)
			if err != nil || chosen != want {
				t.Errorf("%s starts on %q (%v), want %q", id, chosen, err, want)
			}
		})
	}
}

func TestConnectDisconnectEveryTool(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	for _, tc := range connectCases {
		t.Run(tc.tool+"/fresh", func(t *testing.T) {
			home := connectHome(t)
			h, _ := startManagementCore(t, servingCore)
			installClientTools(t, h, tc.crate)

			code, reply, body := connectCall(t, h, "connect", tc.tool)
			if code != http.StatusOK {
				t.Fatalf("connect = %d %s", code, body)
			}
			if !reply.KeyMade || reply.Model == "" || reply.Client.State != stateConfigured || !reply.Client.ConnectedByPluxy || !reply.Client.CanConnect {
				t.Errorf("connect reply = %+v", reply)
			}
			written := readAll(t, home, tc.files)
			if !strings.Contains(written, reply.Model) || !strings.Contains(written, "sk-") || strings.Contains(body, "sk-") {
				t.Errorf("the model %q or a key is not in the files, or the reply shows a key:\n%s\n%s", reply.Model, written, body)
			}
			for _, f := range reply.Files {
				if f.Change != management.ClientFileCreated && f.Change != management.ClientFileUnchanged {
					t.Errorf("file %+v of a fresh connect", f)
				}
			}
			if code, again, body := connectCall(t, h, "connect", tc.tool); code != http.StatusOK || again.KeyMade || !slices.ContainsFunc(again.Files, func(f management.ClientConnectionFile) bool { return f.Change == management.ClientFileUnchanged }) {
				t.Errorf("connect again = %d %+v %s", code, again, body)
			}
			code, off, body := connectCall(t, h, "disconnect", tc.tool)
			if code != http.StatusOK || !off.KeyRemoved || off.Client.ConnectedByPluxy || off.Client.State != stateNotConfigured {
				t.Errorf("disconnect = %d %+v %s", code, off, body)
			}
			if left := readAll(t, home, tc.files); left != "" {
				t.Errorf("files left after disconnect:\n%s", left)
			}
		})
		t.Run(tc.tool+"/existing", func(t *testing.T) {
			home := connectHome(t)
			h, _ := startManagementCore(t, servingCore)
			installClientTools(t, h, tc.crate)
			for rel, content := range tc.original {
				p := filepath.Join(home, filepath.FromSlash(rel))
				writeTestFile(t, p, content)
				if err := os.Chmod(p, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if code, _, body := connectCall(t, h, "connect", tc.tool); code != http.StatusOK {
				t.Fatalf("connect = %d %s", code, body)
			}
			for rel, content := range tc.original {
				if now, _ := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel))); string(now) == content {
					t.Errorf("%s is unchanged after connect", rel)
				}
			}
			if code, _, body := connectCall(t, h, "disconnect", tc.tool); code != http.StatusOK {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			for rel, content := range tc.original {
				p := filepath.Join(home, filepath.FromSlash(rel))
				if now, _ := os.ReadFile(p); string(now) != content {
					t.Errorf("%s after disconnect = %q, want %q", rel, now, content)
				}
				if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o644 {
					t.Errorf("%s after disconnect has mode %v (%v), want -rw-r--r-- as it had", rel, fi.Mode().Perm(), err)
				}
			}
		})
	}
}

func TestConnectWithNoServedModelTouchesNothing(t *testing.T) {
	home := connectHome(t)
	h, cfgPath := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`)
	installClientTools(t, h, "opencode", "claude-desktop")
	for _, tool := range []string{"opencode", "claude-desktop"} {
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tool+"/connect", "")
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "account first") {
			t.Errorf("connect %s with no served model = %d %s, want a refusal asking for an account", tool, rec.Code, rec.Body)
		}
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after refused connects = %+v, want the one there was", keys)
	}
	for _, rel := range []string{".config/opencode", path.Dir(claudeDesktopFile("x"))} {
		if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel))); !os.IsNotExist(err) {
			t.Errorf("%s was made by a refused connect: %v", rel, err)
		}
	}
	if entries, err := os.ReadDir(filepath.Join(filepath.Dir(cfgPath), "state", "tools")); err == nil && len(entries) > 0 {
		t.Errorf("records after refused connects: %v", entries)
	}
}

func TestReconnectWithNoServedModelKeepsTheToolsModel(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	const model = "claude-custom-1"
	for _, tc := range connectCases {
		t.Run(tc.tool, func(t *testing.T) {
			connectHome(t)
			h, _ := startManagementCore(t, strings.Replace(servingCore, `"fake-gpt-1",`, `"`+model+`",`, 1))
			installClientTools(t, h, tc.crate)
			rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tc.tool+"/connect", `{"model":"`+model+`"}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("connect with a model = %d %s", rec.Code, rec.Body)
			}
			if !slices.ContainsFunc(servedModelsOf(t, h), func(m route.ServedModel) bool { return m.ID == model }) {
				t.Fatalf("core does not serve %s before the account is turned off", model)
			}
			if rec := manageCall(t, h, http.MethodPatch, "/accounts/acc-1", `{"disabled":true}`); rec.Code != http.StatusOK {
				t.Fatalf("turning the account off = %d %s", rec.Code, rec.Body)
			}
			if served := chatModels(servedModelsOf(t, h)); len(served) != 0 {
				t.Fatalf("core still serves %+v", served)
			}
			code, again, body := connectCall(t, h, "connect", tc.tool)
			if code != http.StatusOK || again.Model != model || again.KeyMade {
				t.Errorf("connect again with no served model = %d %+v %s, want the model %q kept", code, again, body, model)
			}
		})
	}
}

func servedModelsOf(t *testing.T, h http.Handler) []route.ServedModel {
	t.Helper()
	rec := manageCall(t, h, http.MethodGet, "/models", "")
	var reply struct {
		Models []route.ServedModel `json:"models"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		t.Fatalf("GET /models = %d %s", rec.Code, rec.Body)
	}
	return reply.Models
}

func TestConnectOpenCodeKeepsItsModelsAndTakesTheOneAsked(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h, "opencode")
	file := filepath.Join(home, ".config", "opencode", "opencode.jsonc")
	writeTestFile(t, file, `{"provider":{"pluxy":{"npm":"@ai-sdk/openai-compatible","options":{"baseURL":"http://elsewhere/v1","apiKey":"old"},"models":{"mine":{"name":"My model"}}}}}`)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/opencode/connect", `{"model":"gpt-6.1-sol"}`)
	var reply management.ClientConnection
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "gpt-6.1-sol" {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	b, _ := os.ReadFile(file)
	for _, want := range []string{`"mine"`, `"My model"`, `"gpt-6.1-sol"`, `"claude-sonnet-5-5"`, `"model": "pluxy/gpt-6.1-sol"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lacks %s:\n%s", want, b)
		}
	}
}

func TestConnectClaudeDesktopTakesOnlyClaudeModels(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h, "claude-desktop")
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-desktop/connect", "")
	var reply management.ClientConnection
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "claude-sonnet-5-5" {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	b := readAll(t, home, []string{claudeDesktopFile("configLibrary/00000000-0000-4000-8000-000000831700.json")})
	if !strings.Contains(b, "claude-sonnet-5-5") || strings.Contains(b, "gpt-") {
		t.Errorf("the gateway profile lists models other than the served Claude ones:\n%s", b)
	}
}

func claudeDesktopFile(rel string) string {
	switch runtime.GOOS {
	case "windows":
		return "AppData/Local/Claude-3p/" + rel
	case "darwin":
		return "Library/Application Support/Claude-3p/" + rel
	}
	return ".config/Claude-3p/" + rel
}

func TestDisconnectRemovesTheAddOnConnectInstalledAndKeepsOneYouInstalled(t *testing.T) {
	connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	for _, tool := range []string{"claude-code", "codex"} {
		if code, _, body := connectCall(t, h, "connect", tool); code != http.StatusOK {
			t.Fatalf("connect %s = %d %s", tool, code, body)
		}
		if code, _, body := connectCall(t, h, "disconnect", tool); code != http.StatusOK {
			t.Fatalf("disconnect %s = %d %s", tool, code, body)
		}
	}
	rec := manageCall(t, h, http.MethodGet, "/packages", "")
	for _, id := range []string{"pluxy/claude-code", "pluxy/codex-setup"} {
		if !strings.Contains(rec.Body.String(), id) {
			t.Errorf("%s, installed by hand, is gone after disconnect: %s", id, rec.Body)
		}
	}
}

func TestConnectGeminiCLIPrefersAGeminiModelAndRefusesANameItCannotWrite(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, strings.Replace(servingCore, `"fake-gpt-1"`, `"fake-gpt-1","gemini-3-pro","bad#model"`, 1))
	installClientTools(t, h, "gemini-setup")

	rec := manageCall(t, h, http.MethodPost, "/setup/clients/gemini-cli/connect", `{"model":"bad#model"}`)
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("connect with a model name the .env cannot hold = %d %s, want 422", rec.Code, rec.Body)
	}
	if got := readAll(t, home, []string{".gemini/.env", ".gemini/settings.json"}); got != "" {
		t.Errorf("a refused connect wrote files:\n%s", got)
	}
	if keys := clientKeys(t, h); len(keys) != 1 {
		t.Errorf("client keys after a refused connect = %+v, want the one there was", keys)
	}

	code, reply, body := connectCall(t, h, "connect", "gemini-cli")
	if code != http.StatusOK || reply.Model != "gemini-3-pro" {
		t.Fatalf("connect = %d %s, want the Gemini model", code, body)
	}
	env := readAll(t, home, []string{".gemini/.env"})
	for _, want := range []string{"GEMINI_API_KEY=sk-", "GOOGLE_GEMINI_BASE_URL=" + connectURL + "\n", "GEMINI_MODEL=gemini-3-pro\n"} {
		if !strings.Contains(env, want) {
			t.Errorf(".env lacks %q:\n%s", want, env)
		}
	}
	if settings := readAll(t, home, []string{".gemini/settings.json"}); !strings.Contains(settings, `"selectedType": "gemini-api-key"`) {
		t.Errorf("settings.json does not select the API key sign-in:\n%s", settings)
	}
}

func TestConnectCrushSelectsTheModelAndLeavesTheListToCrush(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h, "crush-setup")
	code, reply, body := connectCall(t, h, "connect", "crush")
	if code != http.StatusOK {
		t.Fatalf("connect = %d %s", code, body)
	}
	var cfg struct {
		Providers map[string]struct {
			BaseURL        string `json:"base_url"`
			Type           string `json:"type"`
			DiscoverModels bool   `json:"discover_models"`
			Models         []any  `json:"models"`
		} `json:"providers"`
		Models map[string]struct {
			Provider string `json:"provider"`
			Model    string `json:"model"`
		} `json:"models"`
	}
	if err := json.Unmarshal([]byte(readAll(t, home, []string{".config/crush/crush.json"})), &cfg); err != nil {
		t.Fatal(err)
	}
	p := cfg.Providers["pluxy"]
	if p.BaseURL != connectURL+"/v1" || p.Type != "openai-compat" || !p.DiscoverModels || len(p.Models) != 0 ||
		cfg.Models["large"].Model != reply.Model || cfg.Models["large"].Provider != "pluxy" || cfg.Models["small"].Model != reply.Model {
		t.Errorf("crush.json = %+v, want pluxy's /v1 address, discovery and %q as large and small", cfg, reply.Model)
	}
}

func TestDisconnectAToolPointedAtPluxyByHandSaysHowToStopIt(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h, "aider-setup")
	snip, _ := ClientSnippetFor("aider", connectURL, connectKey, "fake-gpt-1")
	writeTestFile(t, filepath.Join(home, ".aider.conf.yml"), snip.Files[0].Content)
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/aider/disconnect", "")
	want := "pluxy has nothing to undo for Aider: it never connected it. Aider points at pluxy through settings made outside pluxy; to stop that, change " + c.toolFilePath("aider") + " by hand"
	if rec.Code != http.StatusConflict || errorMessageOf(t, rec) != want {
		t.Errorf("disconnect Aider set up by hand = %d %s, want 409 saying %q", rec.Code, rec.Body, want)
	}
}

func TestConnectingEachToolWritesOnlyInsideTheTestHome(t *testing.T) {
	for _, tc := range connectCases {
		t.Run(tc.tool, func(t *testing.T) {
			home := connectHome(t)
			h, _ := startManagementCore(t, servingCore)
			installClientTools(t, h, tc.crate)
			rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tc.tool+"/connect", "")
			var reply management.ClientConnection
			if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil {
				t.Fatalf("connect %s = %d %s", tc.tool, rec.Code, rec.Body)
			}
			if len(reply.Files) == 0 {
				t.Fatalf("connect %s named no files", tc.tool)
			}
			for _, f := range reply.Files {
				written := shownPathOnDisk(home, f.Path)
				if rel, err := filepath.Rel(home, written); err != nil || !filepath.IsLocal(rel) {
					t.Errorf("connecting %s wrote %s (%s), outside the test home %s: a test run would change this computer's own tool settings", tc.tool, f.Path, written, home)
				}
			}
		})
	}
}

func shownPathOnDisk(home, shown string) string {
	if rest, ok := strings.CutPrefix(shown, "~/"); ok {
		return filepath.Join(home, filepath.FromSlash(rest))
	}
	for _, name := range []string{"USERPROFILE", "LOCALAPPDATA", "APPDATA"} {
		if rest, ok := strings.CutPrefix(shown, "%"+name+"%"); ok {
			return filepath.Join(os.Getenv(name), rest)
		}
	}
	return shown
}

func TestDisconnectAToolPluxyDidNotConnectNamesItsFile(t *testing.T) {
	connectHome(t)
	c, h := startConnectCore(t, servingCore)
	for _, tc := range connectCases {
		spec, _ := clientSpecByID(tc.tool)
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tc.tool+"/disconnect", "")
		want := "pluxy has nothing to undo for " + spec.name + ": it never connected it, so " + c.toolFilePath(tc.tool) + " stays as it is"
		if rec.Code != http.StatusConflict || errorMessageOf(t, rec) != want {
			t.Errorf("disconnect %s that pluxy never connected = %d %s, want 409 conflict saying %q", tc.tool, rec.Code, rec.Body, want)
		}
		if shown := c.toolFilePath(tc.tool); shown == "" || (spec.display != "" && shown != spec.display && !strings.Contains(shown, string(filepath.Separator))) {
			t.Errorf("toolFilePath(%s) = %q", tc.tool, shown)
		}
	}
}

func TestUsableModelsFollowWhatEachToolCanHold(t *testing.T) {
	for _, tc := range []struct {
		tool, id string
		want     bool
	}{
		{"gemini-cli", "gpt-6.1-sol", true},
		{"gemini-cli", "anthropic/claude-opus-5-5", true},
		{"gemini-cli", "qwen3:8b", true},
		{"gemini-cli", "a#b", false},
		{"gemini-cli", "a\"b", false},
		{"gemini-cli", "a$b", false},
		{"gemini-cli", "a b", false},
		{"kilo", "a#b", false},
		{"kilo", "a$b", true},
		{"aider", "a#b", true},
		{"crush", "a#b", true},
		{"crush", "", false},
	} {
		if got := usableModel(tc.tool, tc.id); got != tc.want {
			t.Errorf("usableModel(%q, %q) = %v, want %v", tc.tool, tc.id, got, tc.want)
		}
	}
}

type movedFolder struct {
	tool   string
	crate  string
	vars   map[string]string
	folder string
	exists bool
	main   string
}

func movedFolders(root, home string) []movedFolder {
	return []movedFolder{
		{tool: "opencode", crate: "opencode", vars: map[string]string{"XDG_CONFIG_HOME": filepath.Join(root, "xdg")},
			folder: filepath.Join(root, "xdg", "opencode"), main: "opencode.jsonc"},
		{tool: "pi", crate: "pi-setup", vars: map[string]string{"PI_CODING_AGENT_DIR": filepath.Join(root, "pi-agent")},
			folder: filepath.Join(root, "pi-agent"), exists: true, main: "settings.json"},
		{tool: "omp", crate: "omp-setup", vars: map[string]string{"PI_CODING_AGENT_DIR": filepath.Join(root, "omp-agent")},
			folder: filepath.Join(root, "omp-agent"), main: "models.yml"},
		{tool: "omp", crate: "omp-setup", vars: map[string]string{"PI_CONFIG_DIR": ".omp-work"},
			folder: filepath.Join(home, ".omp-work", "agent"), main: "models.yml"},
		{tool: "omp", crate: "omp-setup", vars: map[string]string{"OMP_PROFILE": "work"},
			folder: filepath.Join(home, ".omp", "profiles", "work", "agent"), main: "models.yml"},
		{tool: "hermes", crate: "hermes-setup", vars: map[string]string{"HERMES_HOME": filepath.Join(root, "hermes")},
			folder: filepath.Join(root, "hermes"), main: "config.yaml"},
		{tool: "grok-build", crate: "grok-setup", vars: map[string]string{"GROK_HOME": filepath.Join(root, "grok")},
			folder: filepath.Join(root, "grok"), main: "config.toml"},
		{tool: "gemini-cli", crate: "gemini-setup", vars: map[string]string{"GEMINI_CLI_HOME": filepath.Join(root, "gemini-home")},
			folder: filepath.Join(root, "gemini-home", ".gemini"), main: ".env"},
		{tool: "crush", crate: "crush-setup", vars: map[string]string{"CRUSH_GLOBAL_CONFIG": filepath.Join(root, "crush-global")},
			folder: filepath.Join(root, "crush-global"), main: "crush.json"},
		{tool: "crush", crate: "crush-setup", vars: map[string]string{"XDG_CONFIG_HOME": filepath.Join(root, "xdg")},
			folder: filepath.Join(root, "xdg", "crush"), main: "crush.json"},
		{tool: "kilo", crate: "kilo-setup", vars: map[string]string{"XDG_CONFIG_HOME": filepath.Join(root, "xdg")},
			folder: filepath.Join(root, "xdg", "kilo"), main: "kilo.jsonc"},
	}
}

func homeExpanded(home, p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(home, filepath.FromSlash(rest))
	}
	return p
}

func TestConnectFollowsTheFolderEachToolReads(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	shape, _ := filepath.EvalSymlinks(os.TempDir())
	for i := range movedFolders(shape, shape) {
		t.Run(movedFolders(shape, shape)[i].tool+"/"+strconv.Itoa(i), func(t *testing.T) {
			home := connectHome(t)
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			tc := movedFolders(root, home)[i]
			for k, v := range tc.vars {
				t.Setenv(k, v)
			}
			if tc.exists {
				if err := os.MkdirAll(tc.folder, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			c, h := startConnectCore(t, servingCore)
			installClientTools(t, h, tc.crate)
			spec, _ := clientSpecByID(tc.tool)
			if cfg := c.setup.inspectClient(context.Background(), spec, home, connectURL).config; !strings.HasPrefix(homeExpanded(home, cfg), tc.folder) {
				t.Errorf("before the connect, detection shows %q, want a file in %s", cfg, tc.folder)
			}

			code, reply, body := connectCall(t, h, "connect", tc.tool)
			if code != http.StatusOK || reply.Client.State != stateConfigured {
				t.Fatalf("connect = %d %s", code, body)
			}
			if len(reply.Files) == 0 {
				t.Fatalf("connect changed no file: %s", body)
			}
			for _, f := range reply.Files {
				if p := homeExpanded(home, f.Path); filepath.Dir(p) != tc.folder {
					t.Errorf("connect changed %s, not a file in %s", f.Path, tc.folder)
				}
			}
			if _, err := os.Stat(filepath.Join(tc.folder, tc.main)); err != nil {
				t.Errorf("%s was not written: %v", tc.main, err)
			}
			if got := homeExpanded(home, reply.Client.Config); filepath.Dir(got) != tc.folder {
				t.Errorf("client.config = %q, want a file in %s", reply.Client.Config, tc.folder)
			}
			for _, rel := range []string{".config/opencode", ".pi", ".omp/agent", ".hermes", ".grok", ".gemini", ".config/crush", ".config/kilo"} {
				if _, err := os.Stat(filepath.Join(home, filepath.FromSlash(rel))); !os.IsNotExist(err) {
					t.Errorf("~/%s exists although %v moved the folder: %v", rel, tc.vars, err)
				}
			}

			code, off, body := connectCall(t, h, "disconnect", tc.tool)
			if code != http.StatusOK || off.Client.State != stateNotConfigured {
				t.Fatalf("disconnect = %d %s", code, body)
			}
			if _, err := os.Stat(filepath.Join(tc.folder, tc.main)); !os.IsNotExist(err) {
				t.Errorf("%s after disconnect: %v", tc.main, err)
			}
		})
	}
}

func TestConnectFollowsTheToolsEnvSettingOverTheEnvironment(t *testing.T) {
	home := connectHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fromEnv, fromSetting := filepath.Join(root, "from-the-process"), filepath.Join(root, "from-the-setting")
	t.Setenv("CODEX_HOME", fromEnv)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	config := `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","tools":{"env":{"CODEX_HOME":` +
		strconvQuote(fromSetting) + `,"CLAUDE_CONFIG_DIR":` + strconvQuote(filepath.Join(root, "claude")) + `,"XDG_CONFIG_HOME":` + strconvQuote(filepath.Join(root, "xdg")) +
		`}},"extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":["fake-gpt-1","claude-sonnet-5-5","gpt-6.1-sol"],"credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`
	c, h := startConnectCore(t, config)
	installClientTools(t, h, "opencode")

	cases := []struct{ tool, want string }{
		{"codex", filepath.Join(fromSetting, "config.toml")},
		{"claude-code", filepath.Join(root, "claude", "settings.json")},
		{"opencode", filepath.Join(root, "xdg", "opencode", "opencode.jsonc")},
	}
	for _, tc := range cases {
		spec, _ := clientSpecByID(tc.tool)
		if got := c.setup.inspectClient(context.Background(), spec, home, connectURL); got.config != tc.want || got.state != stateNotConfigured {
			t.Errorf("before the connect, %s reads %+v, want %s %s", tc.tool, got, tc.want, stateNotConfigured)
		}
		code, reply, body := connectCall(t, h, "connect", tc.tool)
		if code != http.StatusOK || reply.Client.Config != tc.want || reply.Client.State != stateConfigured {
			t.Fatalf("connect %s = %d %s, want %s", tc.tool, code, body, tc.want)
		}
		if _, err := os.Stat(tc.want); err != nil {
			t.Errorf("%s: %v", tc.want, err)
		}
	}
	for _, p := range []string{fromEnv, filepath.Join(home, ".claude"), filepath.Join(home, ".codex"), filepath.Join(home, ".config", "opencode")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s exists although the setting named other folders: %v", p, err)
		}
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestToolsEnvSettingRefusesWhatNoToolReads(t *testing.T) {
	h, _ := startManagementCore(t, servingCore)
	for body, want := range map[string]string{
		`{"tools":{"env":{"PATH":"/bin"}}}`:               "PATH is not a variable",
		`{"tools":{"env":{"CODEX_HOME":"relative/dir"}}}`: "CODEX_HOME must be an absolute path",
		`{"tools":{"env":{"CODEX_HOME":""}}}`:             "CODEX_HOME is empty",
	} {
		rec := manageCall(t, h, http.MethodPatch, "/settings", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PATCH /settings %s = %d %s, want 400 naming %q", body, rec.Code, rec.Body, want)
		}
	}
	moved := strconvQuote(filepath.Join(t.TempDir(), "codex"))
	rec := manageCall(t, h, http.MethodPatch, "/settings", `{"tools":{"env":{"CODEX_HOME":`+moved+`}}}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"CODEX_HOME":`+moved) {
		t.Fatalf("PATCH /settings = %d %s", rec.Code, rec.Body)
	}
	rec = manageCall(t, h, http.MethodPatch, "/settings", `{"tools":{"env":{}}}`)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "CODEX_HOME") {
		t.Fatalf("PATCH /settings with an empty object = %d %s", rec.Code, rec.Body)
	}
}

func TestT3CodeHomeFollowsTheToolsEnvSetting(t *testing.T) {
	home := connectHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fromEnv, fromSetting := filepath.Join(root, "env-t3"), filepath.Join(root, "setting-t3")
	for _, dir := range []string{fromEnv, fromSetting} {
		if err := os.MkdirAll(filepath.Join(dir, "userdata"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("T3CODE_HOME", fromEnv)
	c, _ := startConnectCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","tools":{"env":{"T3CODE_HOME":`+strconvQuote(fromSetting)+`}}}`)
	if got := c.t3CodeState(); !got.Installed || got.Settings != filepath.Join(fromSetting, "userdata", "settings.json") {
		t.Errorf("T3 Code reads %+v, want the folder tools.env names", got)
	}
	if got := t3CodeHome(toolenv.New(nil)); got != fromEnv {
		t.Errorf("T3CODE_HOME of the process = %q, want %q", got, fromEnv)
	}
	if _, err := os.Stat(filepath.Join(home, ".t3")); !os.IsNotExist(err) {
		t.Errorf("~/.t3: %v", err)
	}
}

func TestPasteAndSetupRefreshFollowMovedToolFolders(t *testing.T) {
	home := connectHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	codexDir := filepath.Join(root, "codex-home")
	piDir := filepath.Join(root, "pi-agent")
	c, h := startConnectCore(t, servingCore)
	c.setup.mu.Lock()
	now := c.setup.scannedAt
	if now == nil {
		t0 := c.active.At
		c.setup.scannedAt = &t0
	}
	c.setup.found.Clients = []management.SetupClient{
		{ID: "codex", Name: "Codex", Installed: true, Config: "~/.codex/config.toml", State: stateNotConfigured},
		{ID: "pi", Name: "Pi", Installed: true, Config: "~/.pi/agent/pluxy.json", State: stateNotConfigured},
	}
	c.setup.mu.Unlock()

	rec := manageCall(t, h, http.MethodPatch, "/settings", `{"tools":{"env":{"CODEX_HOME":`+strconvQuote(codexDir)+`,"PI_CODING_AGENT_DIR":`+strconvQuote(piDir)+`}}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH /settings = %d %s", rec.Code, rec.Body)
	}
	_, _, _, found := c.setup.snapshot()
	for _, want := range []struct{ id, cfg string }{
		{"codex", filepath.Join(codexDir, "config.toml")},
		{"pi", filepath.Join(piDir, "pluxy.json")},
	} {
		i := slices.IndexFunc(found.Clients, func(cl management.SetupClient) bool { return cl.ID == want.id })
		if i < 0 || found.Clients[i].Config != want.cfg {
			t.Errorf("after PATCH tools.env, %s config = %+v, want %q", want.id, found.Clients, want.cfg)
		}
	}

	pasteRec := manageCall(t, h, http.MethodGet, "/setup/clients/codex/paste", "")
	var p management.ClientPaste
	if pasteRec.Code != http.StatusOK || json.Unmarshal(pasteRec.Body.Bytes(), &p) != nil {
		t.Fatalf("GET paste codex = %d %s", pasteRec.Code, pasteRec.Body)
	}
	if len(p.Files) < 2 || p.Files[0].Path != filepath.Join(codexDir, "config.toml") || p.Files[1].Path != filepath.Join(codexDir, "auth.json") {
		t.Errorf("codex paste files = %+v, want files in %s", p.Files, codexDir)
	}

	piPasteRec := manageCall(t, h, http.MethodGet, "/setup/clients/pi/paste", "")
	var pp management.ClientPaste
	if piPasteRec.Code != http.StatusOK || json.Unmarshal(piPasteRec.Body.Bytes(), &pp) != nil {
		t.Fatalf("GET paste pi = %d %s", piPasteRec.Code, piPasteRec.Body)
	}
	if len(pp.Files) < 2 || pp.Files[0].Path != filepath.Join(piDir, "pluxy.json") || !strings.Contains(pp.Note, filepath.Join(piDir, piAdapterFolder)) {
		t.Errorf("pi paste = %+v, want files and adapter note in %s", pp, piDir)
	}
	_ = home
}

func TestConnectRefusesAModelPluxyDoesNotServe(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("these are the files of the tools on Linux")
	}
	cases := append([]connectCase{{tool: "claude-code", files: []string{".claude/settings.json"}}, {tool: "codex", files: []string{".codex/config.toml"}}}, connectCases...)
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			home := connectHome(t)
			h, _ := startManagementCore(t, servingCore)
			if tc.crate != "" {
				installClientTools(t, h, tc.crate)
			}
			for _, model := range []string{"nosuch-model", "nosuch-model[1m]"} {
				rec := manageCall(t, h, http.MethodPost, "/setup/clients/"+tc.tool+"/connect", `{"model":"`+model+`"}`)
				if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "pluxy does not serve "+model+": pluxy model list shows the models it serves") {
					t.Errorf("connect with %s = %d %s, want 422 naming pluxy model list", model, rec.Code, rec.Body)
				}
				rec = manageCall(t, h, http.MethodGet, "/setup/clients/"+tc.tool+"/paste?model="+model, "")
				if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "pluxy model list") {
					t.Errorf("paste text for %s = %d %s, want 422 naming pluxy model list", model, rec.Code, rec.Body)
				}
			}
			if got := readAll(t, home, tc.files); got != "" {
				t.Errorf("a refused connect wrote files:\n%s", got)
			}
			if keys := clientKeys(t, h); len(keys) != 1 {
				t.Errorf("client keys after a refused connect = %+v, want the one there was", keys)
			}
		})
	}
}

func TestConnectClaudeCodeTakesTheAliasesItResolves(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h)
	for _, model := range []string{"opus", "Sonnet[1m]", "haiku", "opusplan", "claude-sonnet-5-5[1m]"} {
		rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-code/connect", `{"model":"`+model+`"}`)
		if rec.Code != http.StatusOK {
			t.Errorf("connect Claude Code with %s = %d %s", model, rec.Code, rec.Body)
			continue
		}
		if b := readAll(t, home, []string{".claude/settings.json"}); !strings.Contains(b, `"model": "`+model+`"`) {
			t.Errorf("settings.json after connect with %s:\n%s", model, b)
		}
		if rec := manageCall(t, h, http.MethodGet, "/setup/clients/claude-code/paste?model="+url.QueryEscape(model), ""); rec.Code != http.StatusOK {
			t.Errorf("paste text for %s = %d %s", model, rec.Code, rec.Body)
		}
	}
	for _, tool := range []string{"codex", "opencode"} {
		if rec := manageCall(t, h, http.MethodGet, "/setup/clients/"+tool+"/paste?model=opus", ""); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("paste text for %s with Claude Code's alias opus = %d %s, want 422", tool, rec.Code, rec.Body)
		}
	}
}

func TestConnectClaudeDesktopSaysHowToNameAnotherProvidersModel(t *testing.T) {
	home := connectHome(t)
	h, _ := startManagementCore(t, servingCore)
	installClientTools(t, h, "claude-desktop")
	rec := manageCall(t, h, http.MethodPost, "/setup/clients/claude-desktop/connect", `{"model":"gpt-6.1-sol"}`)
	for _, want := range []string{"gpt-6.1-sol is not one", "Accounts, acc-1, More options, Edit settings, Account model aliases, Add alias",
		`pluxy account set acc-1 'model_alias=[{\"name\":\"gpt-6.1-sol\",\"alias\":\"claude-sonnet-5-mine\",\"fork\":true}]'`,
		"pluxy tool connect claude-desktop --model claude-sonnet-5-mine"} {
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("connect Claude Desktop with gpt-6.1-sol = %d %s, want 422 with %q", rec.Code, rec.Body, want)
		}
	}
	if got := readAll(t, home, []string{claudeDesktopFile("claude_desktop_config.json")}); got != "" {
		t.Errorf("a refused connect wrote files:\n%s", got)
	}
	rec = manageCall(t, h, http.MethodPatch, "/accounts/acc-1", `{"model_alias":[{"name":"gpt-6.1-sol","alias":"claude-sonnet-5-mine","fork":true}]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("renaming gpt-6.1-sol = %d %s", rec.Code, rec.Body)
	}
	var reply management.ClientConnection
	rec = manageCall(t, h, http.MethodPost, "/setup/clients/claude-desktop/connect", `{"model":"claude-sonnet-5-mine"}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); rec.Code != http.StatusOK || err != nil || reply.Model != "claude-sonnet-5-mine" {
		t.Errorf("connect Claude Desktop with the new name = %d %s", rec.Code, rec.Body)
	}
}

func TestClaudeDesktopTakesTheNamesItsAddOnTakes(t *testing.T) {
	for id, want := range map[string]bool{
		"claude-sonnet-5-5":         true,
		"anthropic/claude-opus-5-5": true,
		"antigravity-demo-claude":   true,
		"sonnet-5":                  true,
		"my-opus":                   true,
		"gpt-6.1-sol":               false,
		"gemini-3-pro":              false,
		"claude sonnet":             false,
		"grok-code-fast-2":          false,
	} {
		if got := usableModel("claude-desktop", id); got != want {
			t.Errorf("usableModel(claude-desktop, %q) = %v, want %v", id, got, want)
		}
	}
}

func TestConnectNamesTheFilesAMovedConnectionLeft(t *testing.T) {
	home := t.TempDir()
	agent := filepath.Join(home, ".pi", "agent")
	if err := os.MkdirAll(agent, 0o755); err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(agent, name) }
	target := func(name string, existed bool) toolTarget {
		v := map[string]any{"target": at(name), "sha256": nil}
		if existed {
			v["sha256"] = "0000"
		}
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var tt toolTarget
		if err := json.Unmarshal(raw, &tt); err != nil {
			t.Fatal(err)
		}
		return tt
	}
	for _, name := range []string{"settings.json", "pluxy.json", "cliproxyapi-models.json"} {
		if err := os.WriteFile(at(name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	previewed := []toolTarget{target("cliproxyapi.json", true), target("settings.json", true), target("cliproxyapi-models.json", true)}
	out := toolOutcome{
		Changed: []string{at("cliproxyapi.json"), at("settings.json"), at("cliproxyapi-models.json"), at("pluxy.json")},
		Targets: []toolTarget{target("pluxy.json", false), target("settings.json", true), target("pluxy-models.json", false)},
	}
	got := connectedFiles(home, previewed, out)
	want := []management.ClientConnectionFile{
		{Path: "~/.pi/agent/pluxy.json", Change: management.ClientFileCreated},
		{Path: "~/.pi/agent/settings.json", Change: management.ClientFileChanged},
		{Path: "~/.pi/agent/pluxy-models.json", Change: management.ClientFileUnchanged},
		{Path: "~/.pi/agent/cliproxyapi.json", Change: management.ClientFileRemoved},
		{Path: "~/.pi/agent/cliproxyapi-models.json", Change: management.ClientFileRestored},
	}
	for i := range want {
		want[i].Path = displayPath(want[i].Path)
	}
	if !slices.Equal(got, want) {
		t.Errorf("files:\n got %+v\nwant %+v", got, want)
	}
	plain := connectedFiles(home, previewed[1:2], toolOutcome{Changed: []string{at("settings.json")}})
	if len(plain) != 1 || plain[0].Change != management.ClientFileChanged {
		t.Errorf("a connect that stays on its files: %+v", plain)
	}
}

func TestToolsWithNoProviderStartOnTheTopModelOfTheProviderWithMostAccounts(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "claude-opus-5-5"}, Extension: "pluxy/claude", Accounts: []string{"c1"}},
		{Model: protocol.Model{ID: "gpt-6.1-mini"}, Extension: "pluxy/codex", Accounts: []string{"x1", "x2"}},
		{Model: protocol.Model{ID: "gpt-6.1"}, Extension: "pluxy/codex", Accounts: []string{"x1", "x2"}},
		{Model: protocol.Model{ID: "gpt-6.2"}, Extension: "pluxy/codex", Accounts: []string{"x1"}},
		{Model: protocol.Model{ID: "gpt-6.2-pro"}, Extension: "pluxy/codex", Accounts: []string{"x2"}},
		{Model: protocol.Model{ID: "text-embedding-4"}, Extension: "pluxy/codex", Accounts: []string{"x1", "x2", "x3"}},
		{Model: protocol.Model{ID: "grok-5"}, Extension: "pluxy/xai", Accounts: []string{"g1"}},
	}
	for tool, want := range map[string]string{
		"opencode":   "gpt-6.2-pro",
		"hermes":     "gpt-6.2-pro",
		"gemini-cli": "gpt-6.2-pro",
		"grok-build": "grok-5",
	} {
		if got := suggestServed(tool, served); got != want {
			t.Errorf("%s starts on %q, want %q", tool, got, want)
		}
	}
	tie := []route.ServedModel{
		{Model: protocol.Model{ID: "alpha-chat"}, Extension: "pluxy/alpha", Accounts: []string{"a1"}},
		{Model: protocol.Model{ID: "grok-5"}, Extension: "pluxy/xai", Accounts: []string{"g1"}},
		{Model: protocol.Model{ID: "gpt-6.2"}, Extension: "pluxy/codex", Accounts: []string{"x1"}},
	}
	if got := suggestServed("opencode", tie); got != "gpt-6.2" {
		t.Errorf("a tie of accounts starts on %q, want the earlier big-four provider's gpt-6.2", got)
	}
}

func TestGeminiCLIHelperModelsGoToASmallServedModel(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "gpt-6.2"}, Extension: "pluxy/codex", Accounts: []string{"x1"}},
		{Model: protocol.Model{ID: "gpt-6.2-mini"}, Extension: "pluxy/codex", Accounts: []string{"x1"}},
		{Model: protocol.Model{ID: "gemini-3-pro-preview"}, Extension: "pluxy/fake", Accounts: []string{"f1"}},
		{Model: protocol.Model{ID: "gemini-3.1-flash-lite"}, Extension: "pluxy/fake", Accounts: []string{"f1"}},
		{Model: protocol.Model{ID: "grok-5"}, Extension: "pluxy/xai", Accounts: []string{"g1"}},
	}
	preview := toolPreview{Config: json.RawMessage(`{"state":"not-configured"}`), Settings: json.RawMessage(`{"state":"not-configured"}`)}
	input, chosen, err := (&Core{}).toolConnectInput("gemini-cli", "gpt-6.2", preview, served)
	if err != nil || chosen != "gpt-6.2" {
		t.Fatalf("connect gemini-cli: %q, %v", chosen, err)
	}
	want := []map[string]string{
		{"model": "flash-lite", "use": "gpt-6.2-mini"},
		{"model": "gemini-2.5-flash", "use": "gpt-6.2-mini"},
		{"model": "gemini-2.5-flash-lite", "use": "gpt-6.2-mini"},
		{"model": "gemini-2.5-pro", "use": "gpt-6.2-mini"},
		{"model": "gemini-3-flash-preview", "use": "gpt-6.2-mini"},
		{"model": "gemini-3-pro-preview", "use": "gpt-6.2-mini"},
	}
	if got := input["helpers"]; !reflect.DeepEqual(got, want) {
		t.Errorf("helpers = %v, want %v (the pool serves gemini-3.1-flash-lite itself, but not every model Gemini CLI may turn the 3 Pro preview into)", got, want)
	}
	all := append(slices.Clone(served),
		route.ServedModel{Model: protocol.Model{ID: "gemini-3.1-pro-preview"}, Extension: "pluxy/fake"},
		route.ServedModel{Model: protocol.Model{ID: "gemini-3.1-pro-preview-customtools"}, Extension: "pluxy/fake"},
		route.ServedModel{Model: protocol.Model{ID: "gemini-2.5-pro"}, Extension: "pluxy/fake"})
	input, _, _ = (&Core{}).toolConnectInput("gemini-cli", "gpt-6.2", preview, all)
	for _, row := range input["helpers"].([]map[string]string) {
		if row["model"] == "gemini-3-pro-preview" || row["model"] == "gemini-2.5-pro" {
			t.Errorf("a helper model the pool serves with every model it may become is mapped: %v", row)
		}
	}
	if got := input["helper_bases"]; !reflect.DeepEqual(got, geminiHelperBases()) {
		t.Errorf("helper_bases = %v", got)
	}
	input, _, _ = (&Core{}).toolConnectInput("gemini-cli", "grok-5", preview, served)
	if rows := input["helpers"].([]map[string]string); len(rows) != 6 || rows[0]["use"] != "grok-5" {
		t.Errorf("with no small model of its provider, the helpers use the chosen model: %v", rows)
	}
}

func TestGeminiCLIKeepsTheChosenModelForTheChat(t *testing.T) {
	served := []string{"gemini-3-flash-preview", "gemini-3.5-flash"}
	for _, row := range geminiHelpers("gemini-3-flash-preview", served, served) {
		if row["model"] == "gemini-3-flash-preview" {
			t.Errorf("the chosen model is sent elsewhere: %v", row)
		}
	}
}

func TestGrokBuildSearchesAndNamesSessionsWithModelsThePoolServes(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "gpt-6.2", ContextLength: 400000}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "gpt-6.2-mini"}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "local-coder", ContextLength: 64000}, Extension: "pluxy/openai-compatible"},
	}
	entries := `{"state":"configured","models":[{"model":"gpt-6.2","context_window":200000},{"model":"local-coder","context_window":32000}]}`
	preview := toolPreview{Config: json.RawMessage(entries), Settings: json.RawMessage(entries)}
	for _, tc := range []struct {
		name, model, search, titles string
		served                      []route.ServedModel
	}{
		{"a provider that searches", "gpt-6.2", "gpt-6.2", "gpt-6.2-mini", served},
		{"a provider that does not", "local-coder", "gpt-6.2", "local-coder", served},
		{"no provider that searches", "local-coder", "", "local-coder", served[2:]},
	} {
		input, _, err := (&Core{}).toolConnectInput("grok-build", tc.model, preview, tc.served)
		if err != nil || input["web_search"] != tc.search || input["session_summary"] != tc.titles {
			t.Errorf("%s: search with %q, titles from %q (%v), want %q and %q", tc.name, input["web_search"], input["session_summary"], err, tc.search, tc.titles)
		}
	}
	input, _, _ := (&Core{}).toolConnectInput("grok-build", "gpt-6.2", preview, served)
	windows := map[any]any{}
	for _, m := range input["models"].([]map[string]any) {
		windows[m["model"]] = m["context_window"]
	}
	if want := map[any]any{"gpt-6.2": 400000, "gpt-6.2-mini": 200000, "local-coder": 32000}; !reflect.DeepEqual(windows, want) {
		t.Errorf("windows = %v, want %v", windows, want)
	}
}

func TestGeminiCLIPasteMapsTheHelperModels(t *testing.T) {
	snip, _ := ClientSnippetForPool("gemini-cli", connectURL, connectKey, "gpt-6.2", []string{"gpt-6.2", "gpt-6.2-mini"})
	if len(snip.Files) != 2 || !strings.Contains(snip.Files[1].Content, `"customOverrides"`) ||
		!strings.Contains(snip.Files[1].Content, `"model": "flash-lite"`) || !strings.Contains(snip.Files[1].Content, `"model": "gpt-6.2-mini"`) {
		t.Errorf("paste:\n%+v", snip.Files)
	}
	snip, _ = ClientSnippetForPool("gemini-cli", connectURL, connectKey, "", nil)
	if strings.Contains(snip.Files[1].Content, "customOverrides") {
		t.Errorf("a paste with no model maps no helper:\n%s", snip.Files[1].Content)
	}
}

func TestOpenCodeModelsCarryLimitsReasoningAndEfforts(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "big", ContextLength: 400000, Capabilities: &protocol.ModelCapabilities{Reasoning: true, Vision: true,
			ReasoningLevels: []string{"none", "low", "high", "xhigh", "auto"}}}, MaxOutputTokens: 128000},
		{Model: protocol.Model{ID: "plain", ContextLength: 32000, Capabilities: &protocol.ModelCapabilities{Tools: true}}},
		{Model: protocol.Model{ID: "unknown"}},
	}
	got := openCodeModels([]json.RawMessage{json.RawMessage(`{"id":"plain","name":"Mine","attachment":true}`)}, served, "big")
	want := []map[string]any{
		{"id": "plain", "name": "Mine", "attachment": true, "reasoning": false},
		{"id": "big", "name": "", "attachment": true, "limit": map[string]int{"context": 400000, "output": 128000},
			"reasoning": true, "efforts": []string{"low", "high", "xhigh"}},
		{"id": "unknown", "name": "", "attachment": false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("openCodeModels =\n%v\nwant\n%v", got, want)
	}
}
