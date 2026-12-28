package core

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
	"github.com/stdotwork/pluxy/internal/route"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/internal/toolenv"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func homeEnv(home string) map[string]string {
	xdg := filepath.Join(home, ".xdg")
	return map[string]string{
		"HOME":              home,
		"USERPROFILE":       home,
		"XDG_CONFIG_HOME":   filepath.Join(home, ".config"),
		"XDG_DATA_HOME":     filepath.Join(xdg, "data"),
		"XDG_STATE_HOME":    filepath.Join(xdg, "state"),
		"XDG_CACHE_HOME":    filepath.Join(xdg, "cache"),
		"CODEX_HOME":        filepath.Join(home, ".codex"),
		"CLAUDE_CONFIG_DIR": filepath.Join(home, ".claude"),
		"APPDATA":           filepath.Join(home, "AppData", "Roaming"),
		"LOCALAPPDATA":      filepath.Join(home, "AppData", "Local"),
		"PLUXY_TAILSCALE":   filepath.Join(home, "no-tailscale"),
	}
}

func setTestHome(t *testing.T) string {
	t.Helper()
	return useTestHome(t, t.TempDir())
}

func useTestHome(t *testing.T, home string) string {
	t.Helper()
	isolateToolFolders(t)
	for k, v := range homeEnv(home) {
		t.Setenv(k, v)
	}
	return home
}

func isolateToolFolders(t *testing.T) {
	t.Helper()
	for _, name := range toolenv.Names {
		t.Setenv(name, "")
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func treeOf(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			out[p] = "dir"
			return nil
		}
		b, err := os.ReadFile(p)
		out[p] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSetupAndPasteAgreeOnTheConfigBeforeInstallingTheAddon(t *testing.T) {
	for _, id := range []string{"opencode", "kilo"} {
		t.Run(id, func(t *testing.T) {
			home := setTestHome(t)
			xdg := t.TempDir()
			t.Setenv("XDG_CONFIG_HOME", xdg)
			dir := filepath.Join(xdg, id)
			spec, _ := clientSpecByID(id)
			snip, _ := ClientSnippetFor(id, "http://127.0.0.1:9000", "", "test-model")
			check := func(want string) {
				t.Helper()
				before := treeOf(t, xdg)
				got := inspectNoAddons(t.Context(), spec, home, "")
				paste := clientSnippetIn(snip, toolenv.New(nil), home, runtime.GOOS)
				if got.config != want || paste.Files[0].Path != want || got.state != stateNotConfigured {
					t.Errorf("setup shows %q (%s), paste shows %q, want %q and not configured", got.config, got.state, paste.Files[0].Path, want)
				}
				if !maps.Equal(before, treeOf(t, xdg)) {
					t.Error("looking for the config changed the files")
				}
			}

			jsonc, plain := filepath.Join(dir, id+".jsonc"), filepath.Join(dir, id+".json")
			check(jsonc)
			writeTestFile(t, plain, `{"model":"example/test"}`)
			check(plain)
			writeTestFile(t, jsonc, `{"model":"example/other",}`)
			check(jsonc)
		})
	}
}

func TestOpenCodeKeepsTheJSONCPathWhenItsLinkTargetIsMissing(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "opencode.json"), "{}")
	link := filepath.Join(dir, "opencode.jsonc")
	testenv.Symlink(t, "missing", link)
	if got := clientConfigPath(dir, "opencode.jsonc"); got != link {
		t.Errorf("config path = %q, want %q", got, link)
	}
}

func TestOpenCodePiAndOmpAreReadThroughTheirAddOns(t *testing.T) {
	const coreURL = connectURL
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h, "opencode", "pi-setup", "omp-setup")
	type step struct {
		name  string
		files map[string]string
		want  string
	}
	run := func(t *testing.T, tool string, steps []step) {
		for _, dir := range []string{".config/opencode", ".pi", ".omp"} {
			if err := os.RemoveAll(filepath.Join(home, dir)); err != nil {
				t.Fatal(err)
			}
		}
		spec, _ := clientSpecByID(tool)
		for _, s := range steps {
			for p, c := range s.files {
				if c == "" {
					os.RemoveAll(filepath.Join(home, p))
					continue
				}
				writeTestFile(t, filepath.Join(home, p), c)
			}
			if got := c.inspectAddon(context.Background(), spec, home, coreURL).state; got != s.want {
				t.Errorf("%s: state %q, want %q", s.name, got, s.want)
			}
		}
	}
	const (
		nc  = management.ClientStateNotConfigured
		ok  = management.ClientStateConfigured
		nu  = management.ClientStateNeedsUpdate
		ref = management.ClientStateRefused
	)

	t.Run("opencode", func(t *testing.T) {
		const jsonc, json = ".config/opencode/opencode.jsonc", ".config/opencode/opencode.json"
		configured := `{
			// JSONC comment
			"$schema": "https://opencode.ai/config.json",
			"provider": {
				"pluxy": {
					"npm": "@ai-sdk/openai-compatible",
					"options": {"baseURL": "http://127.0.0.1:8317/v1", "apiKey": "sk-client",},
					"models": {"claude-opus-5-5": {"name": "Claude"},},
				},
			},
			"model": "pluxy/claude-opus-5-5",
		}`
		run(t, "opencode", []step{
			{"no file", nil, nc},
			{"opencode.json alone", map[string]string{json: configured}, ok},
			{"opencode.jsonc wins", map[string]string{jsonc: `{"model": "openai/gpt"}`}, nc},
			{"configured", map[string]string{jsonc: configured}, ok},
			{"model as an object", map[string]string{jsonc: strings.Replace(configured, `"pluxy/claude-opus-5-5"`, `{"providerID": "pluxy", "model": "claude-opus-5-5"}`, 1)}, ok},
			{"default model not listed", map[string]string{jsonc: strings.Replace(configured, `"pluxy/claude-opus-5-5"`, `"pluxy/other"`, 1)}, nu},
			{"another address", map[string]string{jsonc: strings.Replace(configured, "8317/v1", "8318/v1", 1)}, nu},
			{"OpenCode 2's providers.pluxy", map[string]string{jsonc: strings.Replace(configured, `"model":`, `"providers": {"pluxy": {}}, "model":`, 1)}, nu},
			{"OpenCode 2's providers.pluxy alone", map[string]string{jsonc: `{"providers": {"pluxy": {}}}`}, nu},
			{"byte-order mark", map[string]string{jsonc: "\xEF\xBB\xBF" + configured}, ref},
			{"a key twice", map[string]string{jsonc: `{"provider": {"pluxy": {"npm": "a", "npm": "b"}}}`}, ref},
			{"another schema", map[string]string{jsonc: `{"$schema": "https://example.com/s.json"}`}, ref},
			{"options not an object", map[string]string{jsonc: `{"provider": {"pluxy": {"options": []}}}`}, ref},
			{"a model not an object", map[string]string{jsonc: `{"provider": {"pluxy": {"models": {"m": 1}}}}`}, ref},
			{"model neither text nor an object", map[string]string{jsonc: `{"model": 1}`}, ref},
			{"not JSON", map[string]string{jsonc: `{"provider": `}, ref},
			{"unclosed block comment", map[string]string{jsonc: configured + "\n/* the rest"}, ref},
		})
	})

	t.Run("pi", func(t *testing.T) {
		const settings, cfg, marker = ".pi/agent/settings.json", ".pi/agent/pluxy.json", ".pi/agent/pluxy-provider/.pluxy-adapter.json"
		const registered = `{"packages": ["./pluxy-provider"], "defaultProvider": "pluxy", "defaultModel": "gpt-6.1-sol"}`
		const oldNames = `{"packages": ["./pluxy-cliproxyapi-provider"], "defaultProvider": "cliproxyapi", "defaultModel": "gpt-6.1-sol"}`
		run(t, "pi", []step{
			{"no files", nil, nc},
			{"the plugin folder an earlier pluxy named, alone", map[string]string{settings: `{"packages": ["./pluxy-cliproxyapi-provider"]}`}, nu},
			{"adapter not listed", map[string]string{settings: `{"packages": ["npm:other"]}`}, nc},
			{"listed, no address", map[string]string{settings: registered}, nu},
			{"listed with an address, no adapter", map[string]string{cfg: `{"baseUrl": "http://127.0.0.1:8317", "apiKey": "sk"}`}, nu},
			{"only the plugin marker", map[string]string{marker: `{"package": "pluxy/pi-setup", "version": "1"}`}, nu},
			{"configured", piPluginFiles(), ok},
			{"/v1 is the same address", map[string]string{cfg: `{"baseUrl": "http://127.0.0.1:8317/v1/", "apiKey": "sk"}`}, ok},
			{"another provider ID", map[string]string{cfg: `{"baseUrl": "http://127.0.0.1:8317", "apiKey": "sk", "providerId": "mine"}`}, nu},
			{"marker of another package", map[string]string{cfg: `{"baseUrl": "http://127.0.0.1:8317", "apiKey": "sk"}`, marker: `{"package": "someone/else"}`}, nu},
			{"packages not a list", map[string]string{marker: `{"package": "pluxy/pi-setup"}`, settings: `{"packages": "x"}`}, ref},
			{"empty settings file", map[string]string{settings: " "}, ref},
			{"byte-order mark", map[string]string{settings: "\xEF\xBB\xBF" + registered}, ref},
			{"key not text", map[string]string{settings: registered, cfg: `{"apiKey": 1}`}, ref},
			{"set up under the names an earlier pluxy gave it", map[string]string{settings: oldNames, cfg: `{}`, ".pi/agent/cliproxyapi.json": `{"baseUrl": "http://127.0.0.1:8317", "apiKey": "sk"}`}, nu},
		})
	})

	t.Run("omp", func(t *testing.T) {
		const models, config = ".omp/agent/models.yaml", ".omp/agent/config.yaml"
		const provider = "providers:\n  pluxy:\n    baseUrl: http://127.0.0.1:8317/v1\n    apiKey: sk-client\n    api: openai-responses\n    discovery:\n      type: openai-models-list\n"
		run(t, "omp", []step{
			{"no files", nil, nc},
			{"provider, no default role", map[string]string{models: provider}, nu},
			{"configured", map[string]string{config: "modelRoles:\n  default: pluxy/gpt-6.1-sol\n"}, ok},
			{"default role a list", map[string]string{config: "modelRoles:\n  default: [pluxy/a, pluxy/b]\n"}, nu},
			{"another address", map[string]string{config: "modelRoles:\n  default: pluxy/gpt-6.1-sol\n", models: strings.Replace(provider, "8317", "9999", 1)}, nu},
			{"two documents", map[string]string{models: provider + "---\na: 1\n"}, ref},
			{"provider not a mapping", map[string]string{models: "providers:\n  pluxy: text\n"}, ref},
			{"a key twice", map[string]string{models: "providers: {}\nproviders: {}\n"}, ref},
			{"default role a number", map[string]string{models: provider, config: "modelRoles:\n  default: 3\n"}, ref},
			{"top level a list", map[string]string{config: "- a\n"}, ref},
			{"not moved to YAML yet", map[string]string{models: "", config: "modelRoles:\n  default: pluxy/x\n", ".omp/agent/models.json": "{}"}, ref},
		})
	})
}

func TestClientSnippetsNameTheModel(t *testing.T) {
	const coreURL = "http://127.0.0.1:8317"
	const model = "fake-gpt-1"
	for _, tool := range ClientSnippetTools {
		t.Run(tool, func(t *testing.T) {
			home := setTestHome(t)
			snip, _ := ClientSnippetFor(tool, coreURL, "<client-key>", model)
			var all strings.Builder
			for _, f := range snip.Files {
				all.WriteString(f.Content + "\n")
				writeTestFile(t, filepath.Join(home, strings.TrimPrefix(f.Path, "~/")), f.Content)
			}
			if strings.Contains(all.String(), ModelPlaceholder) || !strings.Contains(all.String(), model) {
				t.Errorf("the text does not name %s:\n%s", model, all.String())
			}
			bare, _ := ClientSnippetFor(tool, coreURL, "<client-key>", "")
			var bareText strings.Builder
			for _, f := range bare.Files {
				bareText.WriteString(f.Content + "\n")
			}
			if !strings.Contains(bareText.String(), ModelPlaceholder) {
				t.Errorf("the text with no model holds no placeholder:\n%+v", bare.Files)
			}
		})
	}
	snip, _ := ClientSnippetFor("claude-code", coreURL, "k", model)
	var got struct {
		Model string
		Env   map[string]string
	}
	if err := json.Unmarshal([]byte(snip.Files[0].Content), &got); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"model": got.Model, "opus": got.Env["ANTHROPIC_DEFAULT_OPUS_MODEL"],
		"sonnet": got.Env["ANTHROPIC_DEFAULT_SONNET_MODEL"], "haiku": got.Env["ANTHROPIC_DEFAULT_HAIKU_MODEL"],
		"fable": got.Env["ANTHROPIC_DEFAULT_FABLE_MODEL"]} {
		if v != model {
			t.Errorf("Claude Code's %s is %q, want %q", k, v, model)
		}
	}
}

func TestCodexSnippetKeepsTheBuiltInProviderAndPutsTopLevelKeysBeforeTables(t *testing.T) {
	const coreURL = "http://127.0.0.1:8317"
	snip, _ := ClientSnippetFor("codex", coreURL, "k", "fake-gpt-1")
	if len(snip.Files) != 2 || !strings.HasSuffix(snip.Files[0].Path, "config.toml") || !strings.HasSuffix(snip.Files[1].Path, "auth.json") {
		t.Fatalf("the snippet is not config.toml and auth.json: %+v", snip.Files)
	}
	text := snip.Files[0].Content
	if strings.Contains(text, "model_provider") || strings.Contains(text, "[") ||
		!strings.Contains(text, `openai_base_url = "http://127.0.0.1:8317/v1"`) || !strings.Contains(text, `model = "fake-gpt-1"`) {
		t.Errorf("config.toml does not point the built-in provider at pluxy with top-level keys only:\n%s", text)
	}
	var sign map[string]string
	if err := json.Unmarshal([]byte(snip.Files[1].Content), &sign); err != nil || sign["auth_mode"] != "apikey" || sign["OPENAI_API_KEY"] != "k" {
		t.Errorf("auth.json is not an API key sign-in with the key: %v %s", err, snip.Files[1].Content)
	}
	for _, want := range []string{"above the first table", "belongs to that table", "model_provider", "auth_mode"} {
		if !strings.Contains(snip.Note, want) {
			t.Errorf("the note does not mention %q: %q", want, snip.Note)
		}
	}

	const existing = "[projects.\"/work\"]\ntrust_level = \"trusted\"\n"
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h)
	pointed := func(config string) string {
		writeTestFile(t, filepath.Join(home, ".codex", "config.toml"), config)
		prog, err := c.clientTool(context.Background(), "codex", "Codex", home, false)
		if err != nil {
			t.Fatal(err)
		}
		p, err := previewTool(context.Background(), prog, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		var read struct {
			BaseURL string `json:"base_url"`
		}
		if err := json.Unmarshal(p.Settings, &read); err != nil {
			t.Fatal(err)
		}
		return read.BaseURL
	}
	if got := pointed(text + "\n" + existing); got != coreURL+"/v1" {
		t.Errorf("a config that follows the note points Codex at %q, want %s/v1", got, coreURL)
	}
	if got := pointed(existing + "\n" + text + "\n"); got != "" {
		t.Errorf("the text appended after a table points Codex at %q, but its keys are in that table", got)
	}
}

func TestSuggestClientModel(t *testing.T) {
	for _, c := range []struct {
		name  string
		tool  string
		names []string
		own   []string
		want  string
	}{
		{"nothing served", "claude-code", nil, nil, ""},
		{"another service's models", "claude-code", []string{"fake-gpt-1", "fake-gpt-mini"}, nil, "fake-gpt-1"},
		{"Claude Code takes a Claude model, Opus first", "claude-code", []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5", "gpt-6.1-sol"}, nil, "claude-opus-5-5"},
		{"Claude Code with only Sonnet and Haiku", "claude-code", []string{"claude-haiku-5-5", "gpt-6.1-sol", "claude-sonnet-5-5"}, nil, "claude-sonnet-5-5"},
		{"Codex passes over its reviewer for the newest GPT model", "codex", []string{"codex-auto-review", "gpt-5.3-codex", "gpt-6.1-sol"}, []string{"codex-auto-review", "gpt-5.3-codex", "gpt-6.1-sol"}, "gpt-6.1-sol"},
		{"Codex takes a GPT model", "codex", []string{"claude-opus-5-5", "gpt-6.1-sol"}, nil, "gpt-6.1-sol"},
		{"claude alias takes a Claude model", "claude", []string{"alpha-chat", "claude-sonnet-5-5", "gpt-6.1-codex"}, nil, "claude-sonnet-5-5"},
		{"Claude-Code mixed case takes a Claude model", "Claude-Code", []string{"alpha-chat", "claude-sonnet-5-5", "gpt-6.1-codex"}, nil, "claude-sonnet-5-5"},
		{"pluxy/claude-code package ID takes a Claude model", "pluxy/claude-code", []string{"alpha-chat", "claude-sonnet-5-5", "gpt-6.1-codex"}, nil, "claude-sonnet-5-5"},
		{"codex-cli alias takes a Codex model", "codex-cli", []string{"alpha-chat", "claude-sonnet-5-5", "gpt-6.1-codex"}, nil, "gpt-6.1-codex"},
		{"pluxy/codex-setup package ID takes a Codex model", "pluxy/codex-setup", []string{"alpha-chat", "claude-sonnet-5-5", "gpt-6.1-codex"}, nil, "gpt-6.1-codex"},
		{"models that are no chat model are passed over", "opencode", []string{"text-embedding-3", "gpt-image-2", "fake-gpt-1"}, nil, "fake-gpt-1"},
		{"only models that are no chat model", "codex", []string{"text-embedding-3"}, nil, ""},
		{"Codex takes its own provider's model over an earlier GPT name of another", "codex", []string{"fake-gpt-1", "gpt-6-luna"}, []string{"gpt-6-luna"}, "gpt-6-luna"},
		{"Codex takes its own provider's first chat model when none is a GPT name", "codex", []string{"alpha-chat", "zeta-chat", "gpt-6.1-sol"}, []string{"zeta-chat"}, "zeta-chat"},
		{"Claude Code takes its own provider's Sonnet over another provider's Opus", "claude-code", []string{"claude-opus-5-5", "claude-sonnet-5-5"}, []string{"claude-sonnet-5-5"}, "claude-sonnet-5-5"},
		{"the alias of a tool finds its own provider", "pluxy/codex-setup", []string{"fake-gpt-1", "gpt-6-luna"}, []string{"gpt-6-luna"}, "gpt-6-luna"},
		{"a tool with no provider of its own takes the pool's newest chat model", "opencode", []string{"alpha-chat", "gpt-6-luna"}, nil, "gpt-6-luna"},
		{"a high tier comes before a newer version", "opencode", []string{"gpt-7-mini", "gemini-4-pro", "gpt-6.2"}, nil, "gemini-4-pro"},
		{"a low tier comes last", "pi", []string{"gpt-7-mini", "grok-5-fast", "alpha-chat"}, nil, "alpha-chat"},
		{"its own provider serves nothing, so the pool rule decides", "codex", []string{"gpt-6.1-sol", "gpt-6-luna"}, nil, "gpt-6.1-sol"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := SuggestClientModel(c.tool, c.names, c.own); got != c.want {
				t.Errorf("SuggestClientModel(%q, %q, %q) = %q, want %q", c.tool, c.names, c.own, got, c.want)
			}
		})
	}
}

func TestOwnModels(t *testing.T) {
	served := []route.ServedModel{
		{Model: protocol.Model{ID: "claude-sonnet-5-5"}, Extension: "pluxy/claude"},
		{Model: protocol.Model{ID: "text-embedding-3"}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "gpt-6-luna"}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "gpt-image-2"}, Extension: "pluxy/codex"},
		{Model: protocol.Model{ID: "fake-gpt-1"}, Extension: "pluxy/fake"},
		{Model: protocol.Model{ID: "grok-4.6"}, Extension: "pluxy/xai"},
		{Model: protocol.Model{ID: "gemini-3.8-flash"}, Extension: "pluxy/gemini"},
	}
	for tool, want := range map[string][]string{
		"codex":          {"gpt-6-luna"},
		"codex-cli":      {"gpt-6-luna"},
		"claude-code":    {"claude-sonnet-5-5"},
		"claude-desktop": {"claude-sonnet-5-5"},
		"grok-build":     {"grok-4.6"},
		"gemini-cli":     {"gemini-3.8-flash"},
		"opencode":       nil,
		"aider":          nil,
		"crush":          nil,
		"kilo":           nil,
		"pi":             nil,
		"omp":            nil,
		"hermes":         nil,
	} {
		if got := ownModels(tool, served); !slices.Equal(got, want) {
			t.Errorf("ownModels(%q) = %q, want %q", tool, got, want)
		}
	}
}

func TestClientPasteStartsAToolOnItsOwnProvidersModel(t *testing.T) {
	setTestHome(t)
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{`+
		`"pluxy/fake":{"accounts":[{"id":"acc-1","models":["claude-opus-5-5","fake-gpt-1","grok-4.6"],"credential":{"kind":"api_key","api_key":"fake-0"}}]},`+
		`"pluxy/codex":{"accounts":[{"id":"acc-2","models":["gpt-6-luna"],"credential":{"kind":"api_key","api_key":"fake-1"}}]},`+
		`"pluxy/claude":{"accounts":[{"id":"acc-3","models":["claude-sonnet-5-5"],"credential":{"kind":"api_key","api_key":"fake-2"}}]},`+
		`"pluxy/xai":{"accounts":[{"id":"acc-4","models":["grok-code-fast-2"],"credential":{"kind":"api_key","api_key":"fake-3"}}]}}}`)
	for tool, want := range map[string]string{
		"codex":       "gpt-6-luna",
		"claude-code": "claude-sonnet-5-5",
		"opencode":    "claude-sonnet-5-5",
		"pi":          "claude-sonnet-5-5",
		"omp":         "claude-sonnet-5-5",
	} {
		t.Run(tool, func(t *testing.T) {
			rec := manageCall(t, h, http.MethodGet, "/setup/clients/"+tool+"/paste", "")
			var p management.ClientPaste
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Model != want {
				t.Errorf("paste %s = %d, model %q, want %q: %s", tool, rec.Code, p.Model, want, rec.Body)
			}
		})
	}
}

func TestClientPasteStartsEachToolOnItsBestMatchNotItsFirstName(t *testing.T) {
	account := func(ext, id string, models ...string) string {
		b, _ := json.Marshal(models)
		return fmt.Sprintf(`%q:{"accounts":[{"id":%q,"models":%s,"credential":{"kind":"api_key","api_key":"fake-%s"}}]}`, ext, id, b, id)
	}
	for _, pool := range []struct {
		name     string
		accounts []string
		want     map[string]string
	}{
		{
			name: "stand-in providers, Antigravity's names first by name",
			accounts: []string{
				account("demo/claude", "c1", "claude-demo-sonnet", "claude-demo-haiku"),
				account("demo/codex", "x1", "gpt-demo-large", "gpt-demo-mini"),
				account("demo/gemini", "g1", "gemini-demo-pro", "gemini-demo-flash"),
				account("demo/antigravity", "a1", "antigravity-demo-gemini", "antigravity-demo-claude"),
				account("demo/xai", "k1", "grok-demo"),
			},
			want: map[string]string{
				"claude-code":    "claude-demo-sonnet",
				"claude-desktop": "claude-demo-sonnet",
				"gemini-cli":     "gemini-demo-pro",
				"codex":          "gpt-demo-large",
				"grok-build":     "grok-demo",
			},
		},
		{
			name: "each provider serves older versions beside the newest",
			accounts: []string{
				account("pluxy/claude", "c1", "claude-opus-4-1-20250805", "claude-opus-4-6", "claude-opus-5-5", "claude-sonnet-4-6", "claude-sonnet-5-5", "claude-haiku-5-5"),
				account("pluxy/gemini", "g1", "gemini-2.5-flash", "gemini-2.5-pro", "gemini-3.1-pro-preview", "gemini-3.5-flash"),
				account("pluxy/antigravity", "a1", "claude-opus-4-6-thinking", "gemini-3-pro"),
				account("pluxy/xai", "k1", "grok-4.3", "grok-4.6"),
			},
			want: map[string]string{
				"claude-code":    "claude-opus-5-5",
				"claude-desktop": "claude-opus-5-5",
				"gemini-cli":     "gemini-3.1-pro-preview",
				"grok-build":     "grok-4.6",
			},
		},
		{
			name: "a served Fable model is the nearest tier to Opus",
			accounts: []string{
				account("pluxy/claude", "c1", "claude-fable-5-1", "claude-haiku-4-5"),
			},
			want: map[string]string{
				"claude-code":    "claude-fable-5-1",
				"claude-desktop": "claude-fable-5-1",
			},
		},
		{
			name: "no Claude model served, so Claude Code keeps to the main provider",
			accounts: []string{
				account("pluxy/codex", "x1", "gpt-6.1"),
				account("pluxy/xai", "k1", "grok-5-pro"),
			},
			want: map[string]string{
				"claude-code": "gpt-6.1",
				"opencode":    "gpt-6.1",
			},
		},
	} {
		t.Run(pool.name, func(t *testing.T) {
			setTestHome(t)
			h, _ := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{`+
				strings.Join(pool.accounts, ",")+`}}`)
			for tool, want := range pool.want {
				rec := manageCall(t, h, http.MethodGet, "/setup/clients/"+tool+"/paste", "")
				var p management.ClientPaste
				if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Model != want {
					t.Errorf("paste %s = %d, model %q, want %q", tool, rec.Code, p.Model, want)
				}
			}
		})
	}
}

func TestPastedOpenCodeSettingsReachClaudeAndGPTModelsOverTheirOwnAPIs(t *testing.T) {
	models := openCodeSnippetModels("claude-opus-5-5", []string{"gpt-6.1-sol", "gpt-oss-120b", "gemini-4-pro"})
	for id, want := range map[string]any{
		"claude-opus-5-5": map[string]string{"npm": "@ai-sdk/anthropic"},
		"gpt-6.1-sol":     map[string]string{"npm": "@ai-sdk/openai"},
		"gpt-oss-120b":    nil,
		"gemini-4-pro":    nil,
	} {
		if got := models[id].(map[string]any)["provider"]; !reflect.DeepEqual(got, want) {
			t.Errorf("%s uses provider %v, want %v", id, got, want)
		}
	}
}

func TestClientPasteGivesClaudeCodesTiersServedModelsForAnAlias(t *testing.T) {
	setTestHome(t)
	h, _ := startManagementCore(t, claudeServingCore)
	for _, asked := range []string{"opus", "sonnet", "Haiku", "opus[1m]", "best", "opusplan", "fable"} {
		t.Run(asked, func(t *testing.T) {
			rec := manageCall(t, h, http.MethodGet, "/setup/clients/claude-code/paste?model="+strings.ReplaceAll(asked, "[1m]", "%5B1m%5D"), "")
			var p management.ClientPaste
			if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Model != asked {
				t.Fatalf("paste with %s = %d %s", asked, rec.Code, rec.Body)
			}
			var got struct {
				Model string
				Env   map[string]string
			}
			if err := json.Unmarshal([]byte(p.Files[0].Content), &got); err != nil {
				t.Fatal(err)
			}
			if got.Model != asked {
				t.Errorf("Claude Code starts on %q, want the alias asked, %q", got.Model, asked)
			}
			for tier, want := range map[string]string{"OPUS": "claude-opus-5-5", "SONNET": "claude-sonnet-5-5", "HAIKU": "claude-haiku-5-5", "FABLE": "claude-sonnet-5-5"} {
				if m := got.Env["ANTHROPIC_DEFAULT_"+tier+"_MODEL"]; m != want {
					t.Errorf("the %s tier = %q, want the served %s: Claude Code sends a tier's model as it is written", tier, m, want)
				}
			}
		})
	}
}

func TestClientPasteAliasTiersFollowWhatThePoolServes(t *testing.T) {
	tiers := func(t *testing.T, config, asked string) (string, map[string]string) {
		t.Helper()
		setTestHome(t)
		h, _ := startManagementCore(t, config)
		rec := manageCall(t, h, http.MethodGet, "/setup/clients/claude-code/paste?model="+asked, "")
		var p management.ClientPaste
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &p) != nil {
			t.Fatalf("paste with %s = %d %s", asked, rec.Code, rec.Body)
		}
		var got struct {
			Model string
			Env   map[string]string
		}
		if err := json.Unmarshal([]byte(p.Files[0].Content), &got); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, tier := range []string{"OPUS", "SONNET", "HAIKU", "FABLE"} {
			out[tier] = got.Env["ANTHROPIC_DEFAULT_"+tier+"_MODEL"]
		}
		return got.Model, out
	}
	serving := func(models ...string) string {
		b, _ := json.Marshal(models)
		return `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":` +
			string(b) + `,"credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`
	}
	t.Run("a served Fable model", func(t *testing.T) {
		model, got := tiers(t, serving("claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-fable-5-2"), "fable")
		want := map[string]string{"OPUS": "claude-opus-5-5", "SONNET": "claude-sonnet-5-5", "HAIKU": "claude-haiku-5-5", "FABLE": "claude-fable-5-2"}
		if model != "fable" || !maps.Equal(got, want) {
			t.Errorf("fable starts on %q with tiers %v, want fable with %v", model, got, want)
		}
	})
	t.Run("a model served under the alias's own name", func(t *testing.T) {
		model, got := tiers(t, serving("opus", "claude-haiku-5-5"), "opus")
		want := map[string]string{"OPUS": "opus", "SONNET": "opus", "HAIKU": "opus", "FABLE": "opus"}
		if model != "opus" || !maps.Equal(got, want) {
			t.Errorf("opus starts on %q with tiers %v, want opus in every tier, which the pool serves", model, got)
		}
	})
	t.Run("no model served", func(t *testing.T) {
		model, got := tiers(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key"}`, "opus")
		want := map[string]string{"OPUS": ModelPlaceholder, "SONNET": ModelPlaceholder, "HAIKU": ModelPlaceholder, "FABLE": ModelPlaceholder}
		if model != "opus" || !maps.Equal(got, want) {
			t.Errorf("opus with nothing served starts on %q with tiers %v, want %v", model, got, want)
		}
	})
}

func TestClientPasteAliasesPickToolModel(t *testing.T) {
	setTestHome(t)
	h, _ := startManagementCore(t, `{"listen":"127.0.0.1:8317","client_keys":["fake-client-key-1"],"management_key":"mgmt-key","extensions":{"pluxy/fake":{"accounts":[{"id":"acc-1","models":["alpha-chat","claude-sonnet-5-5","gpt-6.1-codex"],"credential":{"kind":"api_key","api_key":"fake-0"}}]}}}`)
	for _, tc := range []struct {
		segment   string
		wantTool  string
		wantModel string
	}{
		{"claude-code", "claude-code", "claude-sonnet-5-5"},
		{"claude", "claude-code", "claude-sonnet-5-5"},
		{"Claude-Code", "claude-code", "claude-sonnet-5-5"},
		{"CLAUDE", "claude-code", "claude-sonnet-5-5"},
		{"pluxy%2Fclaude-code", "claude-code", "claude-sonnet-5-5"},
		{"%20claude%20", "claude-code", "claude-sonnet-5-5"},
		{"%20pluxy%2Fclaude-code%20", "claude-code", "claude-sonnet-5-5"},
		{"codex", "codex", "gpt-6.1-codex"},
		{"codex-cli", "codex", "gpt-6.1-codex"},
		{"Codex-CLI", "codex", "gpt-6.1-codex"},
		{"pluxy%2Fcodex-setup", "codex", "gpt-6.1-codex"},
		{"%20codex-cli%20", "codex", "gpt-6.1-codex"},
		{"opencode", "opencode", "gpt-6.1-codex"},
		{"pluxy%2Fopencode", "opencode", "gpt-6.1-codex"},
		{"gemini", "gemini-cli", "gpt-6.1-codex"},
		{"kilo-cli", "kilo", "gpt-6.1-codex"},
		{"pluxy%2Faider-setup", "aider", "gpt-6.1-codex"},
		{"crush", "crush", "gpt-6.1-codex"},
	} {
		t.Run(tc.segment, func(t *testing.T) {
			rec := manageCall(t, h, http.MethodGet, "/setup/clients/"+tc.segment+"/paste", "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d %s", tc.segment, rec.Code, rec.Body)
			}
			var p management.ClientPaste
			if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
			if p.Tool != tc.wantTool || p.Model != tc.wantModel {
				t.Errorf("paste %s: tool=%q model=%q, want tool=%q model=%q", tc.segment, p.Tool, p.Model, tc.wantTool, tc.wantModel)
			}
			if len(p.Files) == 0 || !strings.Contains(p.Files[0].Content, tc.wantModel) {
				t.Errorf("paste %s: file lacks %q:\n%+v", tc.segment, tc.wantModel, p.Files)
			}
		})
	}
	if rec := manageCall(t, h, http.MethodGet, "/setup/clients/pluxy/claude-code/paste", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unescaped slash status = %d, want 404", rec.Code)
	}
}

func TestCheckClientModel(t *testing.T) {
	for in, ok := range map[string]bool{"fake-gpt-1": true, " spaced ": true, "gpt-6.1-sol[1m]": true, "a\nb": false, "a\x00b": false,
		strings.Repeat("m", maxClientModel): true, strings.Repeat("m", maxClientModel+1): false} {
		if _, err := checkClientModel(in); (err == nil) != ok {
			t.Errorf("checkClientModel(%q): err = %v, want ok = %v", in, err, ok)
		}
	}
}

func TestScanSignInsAndImports(t *testing.T) {
	home := setTestHome(t)
	os.MkdirAll(filepath.Join(home, ".codex"), 0o700)
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte(""), 0o600)
	os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("not-even-read"), 0o600)

	signIns := scanSignIns(home)
	if len(signIns) != 1 || signIns[0].Provider != "pluxy/claude" {
		t.Errorf("signIns = %+v, want only pluxy/claude", signIns)
	}

	cpaDir := filepath.Join(home, ".cli-proxy-api")
	customAuth := filepath.Join(home, "custom-cpa-auth")
	os.MkdirAll(cpaDir, 0o700)
	os.MkdirAll(customAuth, 0o700)
	os.WriteFile(filepath.Join(cpaDir, "config.yaml"), []byte(`config-version: 8
access:
  api-keys: [fake-cpa-client-key]
oauth:
  auth-dir: "~/custom-cpa-auth"
api-keys:
  openai-compatibility:
    - name: "openrouter"
      base-url: "https://openrouter.example.com/api/v1"
      keys:
        - api-key: "fake-or-key-1"
        - api-key: "fake-or-key-2"
      models:
        - name: "moonshotai/kimi-k2"
          alias: "kimi-k2"
`), 0o600)
	writeTestFile(t, filepath.Join(customAuth, "claude-user@example.com.json"), claudeAuthFile("fake-access-a", "fake-refresh-a"))
	writeTestFile(t, filepath.Join(customAuth, "team", "claude-team@example.com.json"), claudeAuthFile("fake-access-b", "fake-refresh-b"))
	writeTestFile(t, filepath.Join(home, "synced", "claude-linked"), claudeAuthFile("fake-access-c", "fake-refresh-c"))
	os.WriteFile(filepath.Join(customAuth, "notype.json"), []byte("{}"), 0o600)
	os.WriteFile(filepath.Join(customAuth, "ignore.txt"), []byte("x"), 0o600)

	imports := scanImports(home)
	if len(imports) != 1 || imports[0].AuthDir != "~/custom-cpa-auth" || imports[0].Accounts != 4 {
		t.Errorf("imports = %+v, want 4 accounts: 2 openai-compatibility keys and 2 auth files", imports)
	}
	t.Run("symlink", func(t *testing.T) {
		testenv.Symlink(t, filepath.Join(home, "synced", "claude-linked"), filepath.Join(customAuth, "claude-linked.json"))
		imports := scanImports(home)
		if len(imports) != 1 || imports[0].AuthDir != "~/custom-cpa-auth" || imports[0].Accounts != 5 {
			t.Errorf("imports = %+v, want 5 accounts: 2 openai-compatibility keys and 3 auth files", imports)
		}
	})
}

func TestSetupSuggestionAndSignInWordsSayComputer(t *testing.T) {
	for _, s := range setupSuggestions {
		if !strings.HasSuffix(s.because, " on this computer") || strings.Contains(s.because, "machine") {
			t.Errorf("because for %s = %q, want it to end \"on this computer\" and not say machine", s.pick, s.because)
		}
	}
	home := setTestHome(t)
	os.MkdirAll(filepath.Join(home, ".codex"), 0o700)
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), []byte("{}"), 0o600)
	os.WriteFile(filepath.Join(home, ".claude", ".credentials.json"), []byte("{}"), 0o600)
	signIns := scanSignIns(home)
	if len(signIns) != 2 {
		t.Fatalf("signIns = %+v, want both", signIns)
	}
	for _, si := range signIns {
		if !strings.HasSuffix(si.Label, " is signed in on this computer") || strings.Contains(si.Label, "machine") {
			t.Errorf("sign-in label for %s = %q", si.Provider, si.Label)
		}
	}
	if !strings.HasPrefix(claudeCodeKeychain, "Claude Code is signed in on this computer, ") || strings.Contains(claudeCodeKeychain, "machine") {
		t.Errorf("the macOS label = %q", claudeCodeKeychain)
	}
}

func TestSetupCoreReachableFromNetwork(t *testing.T) {
	for _, tc := range []struct {
		listen string
		want   bool
	}{
		{"127.0.0.1:8317", false},
		{"[::1]:8317", false},
		{"localhost:8317", false},
		{":8317", true},
		{"0.0.0.0:8317", true},
		{"[::]:8317", true},
		{"192.168.1.5:8317", true},
	} {
		if got := isReachableFromNetwork(tc.listen); got != tc.want {
			t.Errorf("isReachableFromNetwork(%q) = %v, want %v", tc.listen, got, tc.want)
		}
	}
}

func TestBuildSetupPicksOrderAndNothingFound(t *testing.T) {
	regs := []management.Registry{{
		Packages: []management.RegistryPackage{
			{ID: "pluxy/cache-keeper", Kind: "hook", Tier: "verified", Suggest: []string{"setup"}, Title: "Keep the prompt cache warm", Summary: "Keeps chats warm"},
			{ID: "pluxy/devin", Kind: "provider", Tier: "verified", Title: "Devin", Summary: "Devin"},
			{ID: "pluxy/kimi", Kind: "provider", Tier: "verified", Suggest: []string{"setup"}, Title: "Kimi", Summary: "Kimi"},
			{ID: "pluxy/omp-setup", Kind: "client", Tier: "verified", Suggest: []string{"setup"}, Title: "OMP", Summary: "OMP"},
			{ID: "pluxy/claude", Kind: "provider", Tier: "verified", Suggest: []string{"setup"}, Title: "Claude", Summary: "Claude"},
			{ID: "pluxy/codex", Kind: "provider", Tier: "verified", Suggest: []string{"setup"}, Title: "Codex", Summary: "Codex"},
			{ID: "pluxy/claude-code", Kind: "client", Tier: "verified", Suggest: []string{"setup"}, Title: "Claude Code", Summary: "Claude Code"},
		},
	}}
	installed := packages.State{"pluxy/claude": {ID: "pluxy/claude", Version: "0.1.0"}}

	picks := buildSetupPicks(regs, installed, management.SetupFound{}, nil)
	wantIDs := []string{"pluxy/codex", "pluxy/claude", "pluxy/kimi", "pluxy/claude-code", "pluxy/omp-setup", "pluxy/cache-keeper"}
	if len(picks) != len(wantIDs) {
		t.Fatalf("got %d picks, want %d: %+v", len(picks), len(wantIDs), picks)
	}
	for i, id := range wantIDs {
		if picks[i].ID != id {
			t.Errorf("picks[%d].ID = %q, want %q", i, picks[i].ID, id)
		}
		if picks[i].Suggested || picks[i].Because != "" {
			t.Errorf("picks[%d] unexpectedly suggested: %+v", i, picks[i])
		}
		if got, want := picks[i].Installed, id == "pluxy/claude"; got != want {
			t.Errorf("picks[%d].Installed = %v, want %v", i, got, want)
		}
	}

	picks = buildSetupPicks(regs, installed, management.SetupFound{
		Clients: []management.SetupClient{{ID: "claude-code", Installed: true}},
	}, nil)
	if !picks[1].Suggested || !picks[3].Suggested || picks[0].Suggested {
		t.Errorf("picks suggestions = %+v", picks)
	}

	picks = buildSetupPicks(regs, installed, management.SetupFound{
		Clients: []management.SetupClient{{ID: "claude-code", Installed: true, State: management.ClientStateRefused}},
	}, nil)
	if !picks[1].Suggested || picks[3].Suggested || picks[3].Because != "" {
		t.Errorf("refused settings: picks suggestions = %+v", picks)
	}
}

func serveToolFake() {
	if os.Getenv("CORETEST_TOOL_WRITES") != "" {
		cwd, _ := os.Getwd()
		for _, d := range []string{os.Getenv("HOME"), os.Getenv("USERPROFILE"), os.Getenv("APPDATA"), os.Getenv("LOCALAPPDATA"),
			os.Getenv("XDG_CONFIG_HOME"), os.Getenv("XDG_DATA_HOME"), os.Getenv("XDG_STATE_HOME"), os.Getenv("XDG_CACHE_HOME"),
			os.Getenv("CODEX_HOME"), os.Getenv("TMPDIR"), os.Getenv("TMP"), os.Getenv("TEMP"), cwd} {
			if d != "" && os.MkdirAll(filepath.Join(d, "tool"), 0o700) == nil {
				_ = os.WriteFile(filepath.Join(d, "tool", "file"), []byte("written\n"), 0o600)
			}
		}
	}
	fmt.Println(os.Getenv("CORETEST_TOOL_SAYS"))
	code, _ := strconv.Atoi(os.Getenv("CORETEST_TOOL_EXIT"))
	os.Exit(code)
}

func TestProbeVersionKnownPathsAndFailures(t *testing.T) {
	home := useTestHome(t, testenv.Dir(t))
	t.Setenv("PATH", t.TempDir())
	scratch := t.TempDir()

	localBin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(localBin, 0o700); err != nil {
		t.Fatal(err)
	}
	claudePath := filepath.Join(localBin, testenv.Program(t, localBin, "claude", "CORETEST_TOOL_SAYS=v2.5.0"))
	if got := findProgram("claude", clientSpecs[0].paths(home)); got != claudePath {
		t.Fatalf("findProgram = %q, want %q", got, claudePath)
	}
	if ver := probeVersion(context.Background(), claudePath, scratch, 2*time.Second); ver != "2.5.0" {
		t.Errorf("probeVersion = %q, want 2.5.0", ver)
	}

	badDir := testenv.Dir(t)
	badPath := filepath.Join(badDir, testenv.Program(t, badDir, "bad", "CORETEST_TOOL_SAYS=1.2.3", "CORETEST_TOOL_EXIT=1"))
	if ver := probeVersion(context.Background(), badPath, scratch, 2*time.Second); ver != "" {
		t.Errorf("non-zero exit probeVersion = %q, want empty", ver)
	}
}

func TestScanFindsToolsInSystemFoldersWhateverPathCoreGot(t *testing.T) {
	home := setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	brew := testenv.Dir(t)
	testenv.Program(t, brew, "codex", "CORETEST_TOOL_SAYS=0.9.1")
	for _, d := range homeEnv(home) {
		os.MkdirAll(d, 0o700)
	}
	scan := func() management.SetupClient {
		found := scanMachine(context.Background(), filepath.Join(t.TempDir(), "state"), "127.0.0.1:8317", false, setupProbeTimeout, inspectNoAddons)
		i := slices.IndexFunc(found.Clients, func(c management.SetupClient) bool { return c.ID == "codex" })
		return found.Clients[i]
	}

	if c := scan(); c.Installed {
		t.Fatalf("codex found with nothing on PATH and no system folder: %+v", c)
	}
	old := systemToolFolders
	systemToolFolders = func() []string { return []string{filepath.Join(brew, "missing"), brew} }
	defer func() { systemToolFolders = old }()
	if c := scan(); !c.Installed || c.Version != "0.9.1" {
		t.Errorf("codex in a system folder: installed %v, version %q, want installed 0.9.1", c.Installed, c.Version)
	}
}

func TestProbeEnvCarriesSystemFoldersOnPath(t *testing.T) {
	brew := t.TempDir()
	old := systemToolFolders
	systemToolFolders = func() []string { return []string{filepath.Join(brew, "missing"), brew} }
	defer func() { systemToolFolders = old }()
	sep := string(os.PathListSeparator)

	got := withSystemToolFolders([]string{"A=1", "PATH=/usr/bin" + sep + "/bin", "B=2"})
	if want := []string{"A=1", "PATH=/usr/bin" + sep + "/bin" + sep + brew, "B=2"}; !slices.Equal(got, want) {
		t.Errorf("PATH with a folder missing = %q, want %q", got, want)
	}
	got = withSystemToolFolders([]string{"PATH=" + brew})
	if want := []string{"PATH=" + brew}; !slices.Equal(got, want) {
		t.Errorf("PATH that has it = %q, want %q", got, want)
	}
	got = withSystemToolFolders([]string{"A=1"})
	if want := []string{"A=1", "PATH=" + brew}; !slices.Equal(got, want) {
		t.Errorf("no PATH = %q, want %q", got, want)
	}
}

func TestScanWritesNothingOutsideItsOwnFolder(t *testing.T) {
	home := setTestHome(t)
	t.Setenv("TMPDIR", filepath.Join(home, "tmp"))
	bin := testenv.Dir(t)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+"/usr/bin:/bin")
	for _, name := range []string{"claude", "codex"} {
		testenv.Program(t, bin, name, "CORETEST_TOOL_SAYS=2.4.1", "CORETEST_TOOL_WRITES=1")
	}
	for _, d := range homeEnv(home) {
		os.MkdirAll(d, 0o700)
	}
	os.MkdirAll(filepath.Join(home, "tmp"), 0o700)
	before := treeOf(t, home)
	state := filepath.Join(t.TempDir(), "state")

	found := scanMachine(context.Background(), state, "127.0.0.1:8317", false, setupProbeTimeout, inspectNoAddons)
	for _, c := range found.Clients {
		if (c.ID == "claude-code" || c.ID == "codex") && (!c.Installed || c.Version != "2.4.1") {
			t.Errorf("%s: installed %v, version %q: the probe did not run", c.ID, c.Installed, c.Version)
		}
	}
	after := treeOf(t, home)
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("the scan made %s", p)
		}
	}
	if left, _ := os.ReadDir(state); len(left) != 0 {
		t.Errorf("the scan left %v in the state folder", left)
	}
}

func TestSetupPersistenceAndApplyValidation(t *testing.T) {
	setTestHome(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	cfg := `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	if !c.Status().FirstRun {
		t.Fatalf("initial FirstRun = false")
	}
	if _, err := c.DoneSetup(); err != nil {
		t.Fatal(err)
	}
	if c.Status().FirstRun {
		t.Fatalf("FirstRun after DoneSetup = true")
	}

	m2 := newSetupManager(filepath.Join(StateDir(cfgPath), setupFileName), c.setupCoreTarget, false)
	if m2.isFirstRun() {
		t.Errorf("reloaded firstRun = true, want false")
	}

	mgmt := c.Management()
	for _, body := range []string{`{"picks":[]}`, `{"picks":["pluxy/claude"],"extra":1}`, `{bad`} {
		req := httptest.NewRequest(http.MethodPost, "/v0/management/setup/apply", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer fake-mgmt-key")
		req.RemoteAddr = "127.0.0.1:12345"
		rec := httptest.NewRecorder()
		mgmt.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("POST /setup/apply %s: status = %d, want 400 (%s)", body, rec.Code, rec.Body.String())
		}
	}
}

func TestSetupWriteFailureKeepsDecisions(t *testing.T) {
	home := setTestHome(t)
	path := filepath.Join(t.TempDir(), setupFileName)
	config := filepath.Join(home, "config.yaml")
	open := func() *setupManager {
		m := newSetupManager(path, nil, false)
		t.Cleanup(m.stop)
		return m
	}
	m := open()
	m.found.Imports = []management.SetupImport{{Config: config}}
	if err := m.recordImport(config, management.SetupLastImport{Brought: 1}); err != nil {
		t.Fatal(err)
	}
	if err := m.recordDeclined([]string{"pluxy/claude"}, nil); err != nil {
		t.Fatal(err)
	}
	check := func(m *setupManager, done bool, declined string, brought int) {
		t.Helper()
		first, _, _, found := m.snapshot()
		if first == done || m.updateCheckAnswered() != done {
			t.Errorf("first run = %v, update check answered = %v, want %v and %v", first, m.updateCheckAnswered(), !done, done)
		}
		if got := m.declinedSet(); !maps.Equal(got, map[string]bool{declined: true}) {
			t.Errorf("declined = %v, want just %s", got, declined)
		}
		if len(found.Imports) != 1 || found.Imports[0].LastImport == nil {
			t.Fatalf("missing last import in %+v", found.Imports)
		}
		if got := found.Imports[0].LastImport.Brought; got != brought {
			t.Errorf("last import brought %d, want %d", got, brought)
		}
	}
	save := func(wantError bool) {
		t.Helper()
		for name, err := range map[string]error{
			"done":         m.markDone(),
			"update check": m.answerUpdateCheck(),
			"declined":     m.recordDeclined([]string{"pluxy/gemini"}, []string{"pluxy/claude"}),
			"import":       m.recordImport(config, management.SetupLastImport{Brought: 2}),
		} {
			if (err != nil) != wantError {
				t.Errorf("%s = %v, want error = %v", name, err, wantError)
			}
		}
	}
	if err := os.Rename(path, path+".saved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	save(true)
	check(m, false, "pluxy/claude", 1)
	save(true)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path+".saved", path); err != nil {
		t.Fatal(err)
	}
	if err := m.skipStep("tools"); err != nil {
		t.Fatal(err)
	}
	check(open(), false, "pluxy/claude", 1)
	save(false)
	check(open(), true, "pluxy/gemini", 2)
}

func TestSetupSkip(t *testing.T) {
	setTestHome(t)
	h, cfgPath := startManagementCore(t, managementTestConfig)
	statePath := filepath.Join(StateDir(cfgPath), setupFileName)

	skipped := func(rec *httptest.ResponseRecorder) string {
		t.Helper()
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatalf("reply %s: %v", rec.Body, err)
		}
		field, ok := raw["skipped"]
		if !ok {
			t.Fatalf("reply has no skipped field: %s", rec.Body)
		}
		return string(field)
	}
	skip := func(body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := manageCall(t, h, http.MethodPost, "/setup/skip", body)
		if rec.Code != want {
			t.Fatalf("POST /setup/skip %s = %d (%s), want %d", body, rec.Code, rec.Body, want)
		}
		return rec
	}

	if got := skipped(manageCall(t, h, http.MethodGet, "/setup", "")); got != "[]" {
		t.Errorf("GET /setup before any skip: skipped = %s, want []", got)
	}

	if got := skipped(skip(`{"step":"accounts"}`, http.StatusOK)); got != `["accounts"]` {
		t.Errorf("after skipping accounts: skipped = %s", got)
	}
	skip(`{"step":"switch"}`, http.StatusOK)
	skip(`{"step":"tools"}`, http.StatusOK)
	rec := skip(`{"step":"accounts"}`, http.StatusOK)
	const want = `["switch","accounts","tools"]`
	if got := skipped(rec); got != want {
		t.Errorf("reply after four skips: skipped = %s, want %s", got, want)
	}
	var reply management.Setup
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil {
		t.Fatal(err)
	}
	if reply.Found.Clients == nil || reply.Picks == nil || reply.Pools == nil {
		t.Errorf("the reply is not the whole setup: %s", rec.Body)
	}
	if got := skipped(manageCall(t, h, http.MethodGet, "/setup", "")); got != want {
		t.Errorf("GET /setup: skipped = %s, want %s", got, want)
	}

	restarted := newSetupManager(statePath, func() (string, bool) { return "127.0.0.1:0", false }, false)
	defer restarted.stop()
	if got := restarted.skippedSteps(); !slices.Equal(got, []string{"switch", "accounts", "tools"}) {
		t.Errorf("after a restart: skipped = %v", got)
	}

	for _, body := range []string{
		`{"step":"done"}`, `{"step":"found"}`, `{"step":"Install"}`, `{"step":""}`, `{}`, `{"step":null}`,
		``, `{bad`, `{"step":"install","extra":1}`, `{"step":"install"}{"step":"tools"}`, `["install"]`,
	} {
		rec := skip(body, http.StatusBadRequest)
		if code := errorCodeOf(t, rec); code != "invalid_request" {
			t.Errorf("POST /setup/skip %s: error code = %q, want invalid_request", body, code)
		}
	}
	var bad management.ErrorBody
	if err := json.Unmarshal(skip(`{"step":"nope"}`, http.StatusBadRequest).Body.Bytes(), &bad); err != nil {
		t.Fatal(err)
	}
	for _, step := range management.SetupSteps {
		if !strings.Contains(bad.Error.Message, step) {
			t.Errorf("the 400 for an unknown step does not name %q: %s", step, bad.Error.Message)
		}
	}
	if got := skipped(manageCall(t, h, http.MethodGet, "/setup", "")); got != want {
		t.Errorf("after refused requests: skipped = %s, want %s", got, want)
	}
}

func TestSetupSkipWriteFailureIs500AndKeepsState(t *testing.T) {
	setTestHome(t)
	h, cfgPath := startManagementCore(t, managementTestConfig)
	state := StateDir(cfgPath)
	if rec := manageCall(t, h, http.MethodPost, "/setup/skip", `{"step":"switch"}`); rec.Code != http.StatusOK {
		t.Fatalf("POST /setup/skip = %d (%s)", rec.Code, rec.Body)
	}
	if os.Geteuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("directory permissions do not stop this user")
	}
	if err := os.Chmod(state, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(state, 0o700) })
	rec := manageCall(t, h, http.MethodPost, "/setup/skip", `{"step":"tools"}`)
	if rec.Code != http.StatusInternalServerError || errorCodeOf(t, rec) != "internal" {
		t.Fatalf("POST /setup/skip with an unwritable state folder = %d (%s), want 500 internal", rec.Code, rec.Body)
	}
	var s management.Setup
	if err := json.Unmarshal(manageCall(t, h, http.MethodGet, "/setup", "").Body.Bytes(), &s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.Skipped, []string{"switch"}) {
		t.Errorf("after a failed write: skipped = %v, want [switch]", s.Skipped)
	}
}

func TestSetupScansOnlyAtFirstStart(t *testing.T) {
	home := connectHome(t)
	writeTestFile(t, filepath.Join(home, ".config", "opencode", "opencode.json"),
		`{"provider": {"pluxy": {"npm": "@ai-sdk/openai-compatible", "options": {"baseURL": "http://127.0.0.1:1234/v1", "apiKey": "k"}, "models": {"m": {"name": "m"}}}}, "model": "pluxy/m"}`)
	path := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, path, `{"listen": "127.0.0.1:0", "client_keys": ["fake-client-key-1"], "management_key": "mgmt-key"}`)
	openCodeState := func(f management.SetupFound) string {
		for _, c := range f.Clients {
			if c.ID == "opencode" {
				return c.State
			}
		}
		return ""
	}

	c, err := Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	installClientTools(t, c.Management(), "opencode")
	t.Setenv("PATH", t.TempDir())
	time.Sleep(200 * time.Millisecond)
	if _, scanning, at, _ := c.setup.snapshot(); scanning || at != nil {
		t.Fatalf("core scanned before it listened: scanning %v, scanned at %v", scanning, at)
	}
	c.SetListenAddr("127.0.0.1:1234")
	var kept time.Time
	for deadline := time.Now().Add(twoAddonsReadTwice); ; time.Sleep(20 * time.Millisecond) {
		_, scanning, at, found := c.setup.snapshot()
		if !scanning && at != nil {
			kept = *at
			if s := openCodeState(found); s != management.ClientStateConfigured {
				t.Errorf("opencode state %q, want configured", s)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first start's scan did not finish")
		}
	}
	c.Stop()

	c, err = Start(Options{ConfigPath: path, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	c.SetListenAddr("127.0.0.1:5678")
	time.Sleep(200 * time.Millisecond)
	firstRun, scanning, at, found := c.setup.snapshot()
	if !firstRun || scanning || at == nil || !at.Equal(kept) {
		t.Errorf("second start: first run %v, scanning %v, scanned at %v; want the kept scan of %v", firstRun, scanning, at, kept)
	}
	if found.Core.Listen != "127.0.0.1:5678" || openCodeState(found) != management.ClientStateNeedsUpdate {
		t.Errorf("second start: listen %q, opencode %q; want 127.0.0.1:5678 and needs-update", found.Core.Listen, openCodeState(found))
	}
}

func TestSetupRefreshesClientStatesForTLS(t *testing.T) {
	home := connectHome(t)
	c, h := startConnectCore(t, servingCore)
	installClientTools(t, h, "opencode")
	writeTestFile(t, filepath.Join(home, ".config", "opencode", "opencode.json"),
		`{"provider": {"pluxy": {"npm": "@ai-sdk/openai-compatible", "options": {"baseURL": "http://127.0.0.1:1234/v1", "apiKey": "k"}, "models": {"m": {"name": "m"}}}}, "model": "pluxy/m"}`)
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, setupFileName), `{"format": 0, "first_run": false, "scanned_at": "2026-11-20T00:00:00Z", "found": {"clients": [{"id": "opencode", "name": "OpenCode", "installed": true, "config": "~/.config/opencode/opencode.jsonc", "state": "`+management.ClientStateConfigured+`"}], "sign_ins": [], "imports": [], "core": {"listen": "127.0.0.1:1234", "reachable_from_network": false}}}`)
	target := func() (string, bool) { return "127.0.0.1:1234", true }
	m := newSetupManager(filepath.Join(dir, setupFileName), target, false)
	defer m.stop()
	m.inspectAddon = c.inspectAddon
	m.listening("127.0.0.1:1234", true)
	_, _, _, found := m.snapshot()
	state := ""
	for _, c := range found.Clients {
		if c.ID == "opencode" {
			state = c.State
		}
	}
	if state != management.ClientStateNeedsUpdate {
		t.Errorf("opencode state %q after a tls-only change, want needs-update", state)
	}
}

func TestFirstRunOfAnUpgrade(t *testing.T) {
	setTestHome(t)
	firstRun := func(dir string) bool {
		t.Helper()
		c, err := Start(Options{ConfigPath: filepath.Join(dir, "config.json"), SafeMode: true})
		if err != nil {
			t.Fatal(err)
		}
		defer c.Stop()
		return c.Status().FirstRun
	}
	fresh := t.TempDir()
	writeTestFile(t, filepath.Join(fresh, "config.json"), safeConfig)
	if !firstRun(fresh) {
		t.Error("a new install is not on its first run")
	}

	upgrade := t.TempDir()
	writeTestFile(t, filepath.Join(upgrade, "config.json"), safeConfig)
	if err := packages.SaveState(filepath.Join(upgrade, "packages"), packages.State{
		"pluxy/claude": {ID: "pluxy/claude", Version: "0.1.0", Registry: "bundled", Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	if firstRun(upgrade) {
		t.Error("an install with packages and no setup.json is on its first run")
	}

	writeTestFile(t, filepath.Join(upgrade, "state", setupFileName), `{"format": 0, "first_run": true, "found": {}}`)
	if !firstRun(upgrade) {
		t.Error("setup.json's first_run was not kept")
	}

	brokenOnly := t.TempDir()
	writeTestFile(t, filepath.Join(brokenOnly, "config.json"), safeConfig)
	writeTestFile(t, filepath.Join(brokenOnly, "credentials", "broken.json"), `{"id":`)
	if firstRun(brokenOnly) {
		t.Error("an install whose only credential file is broken is on its first run")
	}

	m := newSetupManager(filepath.Join(t.TempDir(), setupFileName), nil, true)
	if m.isFirstRun() {
		t.Error("accounts or packages in use, no setup.json: first run")
	}
}

func TestSetupScanAfterStop(t *testing.T) {
	setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	target := func() (string, bool) { return "127.0.0.1:1", false }
	dir := t.TempDir()
	m := newSetupManager(filepath.Join(dir, setupFileName), target, false)
	m.stop()
	m.triggerScan()
	if _, scanning, _, _ := m.snapshot(); scanning {
		t.Error("a scan started after stop")
	}
	for range 20 {
		m := newSetupManager(filepath.Join(dir, setupFileName), target, false)
		var wg sync.WaitGroup
		wg.Go(m.triggerScan)
		wg.Go(m.stop)
		wg.Wait()
		m.triggerScan()
		m.wg.Wait()
	}
}

func TestSetupReportsRegistryCount(t *testing.T) {
	setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	const cfg = `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key"}`

	getSetup := func(t *testing.T, opts Options) map[string]any {
		t.Helper()
		c, err := Start(opts)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Stop()
		req := httptest.NewRequest(http.MethodGet, "/v0/management/setup", nil)
		req.Header.Set("Authorization", "Bearer fake-mgmt-key")
		req.RemoteAddr = "127.0.0.1:12345"
		rec := httptest.NewRecorder()
		c.Management().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /setup: status = %d (%s)", rec.Code, rec.Body.String())
		}
		var body map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	dir0 := t.TempDir()
	cfg0 := filepath.Join(dir0, "config.json")
	writeTestFile(t, cfg0, cfg)
	body0 := getSetup(t, Options{ConfigPath: cfg0, SafeMode: true})
	raw0, ok := body0["registries"]
	if !ok {
		t.Fatalf("GET /setup omitted registries field: %v", body0)
	}
	if raw0 != float64(0) {
		t.Errorf("registries with none = %v, want 0", raw0)
	}

	dir1 := t.TempDir()
	cfg1 := filepath.Join(dir1, "config.json")
	writeTestFile(t, cfg1, cfg)
	bundled := filepath.Join(dir1, "bundled", "index.json")
	writeTestFile(t, bundled, `{"format":0,"packages":{}}`)
	body1 := getSetup(t, Options{ConfigPath: cfg1, SafeMode: true, Bundled: bundled})
	if body1["registries"] != float64(1) {
		t.Errorf("registries with bundled = %v, want 1", body1["registries"])
	}
}

func TestSetupStalledRegistry(t *testing.T) {
	setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	old := packages.IndexTimeout
	packages.IndexTimeout = 300 * time.Millisecond
	t.Cleanup(func() { packages.IndexTimeout = old })

	release := make(chan struct{})
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fast/index.json" {
			_, _ = w.Write([]byte(`{"format":0,"packages":{}}`))
			return
		}
		if r.URL.Path == "/fast/index.json.sig" {
			http.NotFound(w, r)
			return
		}
		<-release
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, cfgPath, `{"listen":"127.0.0.1:0","client_keys":["fake-client-key-1"],"management_key":"fake-mgmt-key","packages":{"registries":[`+
		`{"name":"stalled-a","url":"`+srv.URL+`/a/index.json"},{"name":"fast","url":"`+srv.URL+`/fast/index.json"},{"name":"stalled-b","url":"`+srv.URL+`/b/index.json"}]}}`)
	c, err := Start(Options{ConfigPath: cfgPath, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	c.registryClient = srv.Client()

	start := time.Now()
	req := httptest.NewRequest(http.MethodGet, "/v0/management/setup", nil)
	req.Header.Set("Authorization", "Bearer fake-mgmt-key")
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	c.Management().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /setup: status = %d (%s)", rec.Code, rec.Body.String())
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("GET /setup took %v", d)
	}

	regs := c.Registries(context.Background())
	if len(regs) != 3 {
		t.Fatalf("registries = %+v", regs)
	}
	for _, r := range regs {
		stalled := strings.HasPrefix(r.Name, "stalled")
		if stalled && !strings.Contains(r.Error, "did not finish within") {
			t.Errorf("%s: error = %q, want a timeout", r.Name, r.Error)
		}
		if !stalled && r.Error != "" {
			t.Errorf("%s: error = %q, want none", r.Name, r.Error)
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("two stalled registries took %v", d)
	}
}

func homeRelative(p string) (string, bool) {
	if rest, ok := strings.CutPrefix(p, `%USERPROFILE%\`); ok {
		return filepath.FromSlash(strings.ReplaceAll(rest, `\`, "/")), true
	}
	rest, ok := strings.CutPrefix(p, "~/")
	return filepath.FromSlash(rest), ok
}

func TestDisplayPathOnWindowsNamesTheProfileFolder(t *testing.T) {
	for _, tc := range []struct{ goos, in, want string }{
		{"windows", "~/.claude/settings.json", `%USERPROFILE%\.claude\settings.json`},
		{"windows", "~", `%USERPROFILE%`},
		{"windows", `%LOCALAPPDATA%\hermes\config.yaml`, `%LOCALAPPDATA%\hermes\config.yaml`},
		{"windows", `C:\Users\a\x.json`, `C:\Users\a\x.json`},
		{"linux", "~/.claude/settings.json", "~/.claude/settings.json"},
		{"darwin", "~/.codex/config.toml", "~/.codex/config.toml"},
	} {
		if got := displayPathOn(tc.goos, tc.in); got != tc.want {
			t.Errorf("displayPathOn(%s, %q) = %q, want %q", tc.goos, tc.in, got, tc.want)
		}
	}
}

func TestSetupCoreNamesTheSystemItRunsOn(t *testing.T) {
	if got := setupCoreInfo("127.0.0.1:8317").OS; got != runtime.GOOS {
		t.Errorf("core.os = %q, want %q", got, runtime.GOOS)
	}
}

func TestDesktopToolLocations(t *testing.T) {
	const home = "/home/p"
	local := t.TempDir()
	j := filepath.Join
	eq := func(name string, got, want []string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	eq("claude desktop on linux", claudeDesktopApps("linux", home, local), nil)
	eq("claude desktop on windows", claudeDesktopApps("windows", home, local),
		[]string{j(local, "Claude-3p"), j(local, "Packages", "Claude_pzs8sxrjxfjjc"), j(local, "AnthropicClaude")})
	eq("claude desktop on windows, no LOCALAPPDATA", claudeDesktopApps("windows", home, " "),
		[]string{j(home, "AppData", "Local", "Claude-3p"), j(home, "AppData", "Local", "Packages", "Claude_pzs8sxrjxfjjc"), j(home, "AppData", "Local", "AnthropicClaude")})
	eq("claude desktop on macOS", claudeDesktopApps("darwin", home, local),
		[]string{j("/Applications", "Claude.app"), j(home, "Applications", "Claude.app")})
	eq("grok on linux", grokPaths("linux", home), []string{j(home, ".grok", "bin", "grok")})
	eq("grok on macOS", grokPaths("darwin", home), []string{j(home, ".grok", "bin", "grok")})
	eq("grok on windows", grokPaths("windows", home), []string{j(home, ".grok", "bin", "grok.exe")})
	eq("hermes on linux", hermesPaths("linux", home, local), []string{j(home, ".local", "bin", "hermes")})
	eq("hermes on macOS", hermesPaths("darwin", home, ""), []string{j(home, ".local", "bin", "hermes")})
	eq("hermes on windows", hermesPaths("windows", home, local), []string{j(local, "hermes", "bin", "hermes.exe")})
	eq("gemini on linux", homeBinPaths("linux", home, "gemini"), []string{j(home, ".local", "bin", "gemini")})
	eq("aider on windows", homeBinPaths("windows", home, "aider"), []string{j(home, ".local", "bin", "aider.exe")})
	eq("no home", homeBinPaths("linux", "", "kilo"), nil)
	eq("hermes on windows, blanks around it", hermesPaths("windows", home, " "+local+" "), []string{j(local, "hermes", "bin", "hermes.exe")})
	for _, bad := range []string{"", "  ", "AppData/Local"} {
		eq("hermes on windows, LOCALAPPDATA "+bad, hermesPaths("windows", home, bad),
			[]string{j(home, "AppData", "Local", "hermes", "bin", "hermes.exe")})
	}
	for _, goos := range []string{"linux", "darwin", "windows"} {
		if got := slices.Concat(claudeDesktopApps(goos, "", ""), grokPaths(goos, ""), hermesPaths(goos, "", "")); len(got) != 0 {
			t.Errorf("%s with no home folder looks in %q", goos, got)
		}
	}
}

func TestScanFindsClaudeDesktopBundle(t *testing.T) {
	home := setTestHome(t)
	t.Setenv("PATH", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	var spec clientProbeSpec
	for _, s := range clientSpecs {
		if s.id == "claude-desktop" {
			spec = s
		}
	}
	if spec.id == "" || !spec.noVersion {
		t.Fatalf("no claude-desktop spec, or it can run the program: %+v", spec)
	}
	app := filepath.Join(home, "Applications", "Claude.app")
	if err := os.MkdirAll(app, 0o755); err != nil {
		t.Fatal(err)
	}
	if found := slices.ContainsFunc(spec.apps(home), isDir); found != (runtime.GOOS == "darwin") {
		t.Errorf("with %s there, found = %v on %s", app, found, runtime.GOOS)
	}
}

func TestScanFindsClaudeDesktopOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Claude Desktop's Windows folders are looked for only on Windows")
	}
	home := setTestHome(t)
	local := t.TempDir()
	t.Setenv("LOCALAPPDATA", local)
	t.Setenv("PATH", t.TempDir())
	spec, ok := clientSpecByID("claude-desktop")
	if !ok {
		t.Fatal("no claude-desktop spec")
	}
	if slices.ContainsFunc(spec.apps(home), isDir) {
		t.Fatal("found Claude Desktop in an empty LOCALAPPDATA")
	}
	for _, folder := range []string{"Claude-3p", filepath.Join("Packages", "Claude_pzs8sxrjxfjjc"), "AnthropicClaude"} {
		dir := filepath.Join(local, folder)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(spec.apps(home), isDir) {
			t.Errorf("with %s there, Claude Desktop was not found", dir)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
	}
}

func TestToolsWithoutTheirAddOnAreNotConfiguredAndConnectable(t *testing.T) {
	home := setTestHome(t)
	writeTestFile(t, filepath.Join(home, ".grok", "config.toml"), "[models]\ndefault = \"x\"\n")
	writeTestFile(t, filepath.Join(home, ".hermes", "config.yaml"), "model:\n  provider: pluxy\n")
	kept := management.SetupFound{}
	for _, id := range []string{"claude-desktop", "grok-build", "hermes", "gemini-cli", "aider", "crush", "kilo"} {
		kept.Clients = append(kept.Clients, management.SetupClient{ID: id, Installed: true, State: management.ClientStateUnchecked})
	}
	m := &setupManager{}
	for _, c := range refreshCoreState(context.Background(), kept, "127.0.0.1:8317", false, inspectNoAddons).Clients {
		if c.Config == "" || c.State != management.ClientStateNotConfigured {
			t.Errorf("%s: config %q, state %q, want a file and %q", c.ID, c.Config, c.State, management.ClientStateNotConfigured)
		}
		list := []management.SetupClient{c}
		m.markConnect(list)
		if !list[0].CanConnect {
			t.Errorf("%s: pluxy cannot connect it", c.ID)
		}
	}
}

func providerIndex(t *testing.T) string {
	t.Helper()
	entry := func(kind string) map[string]any {
		return map[string]any{"title": kind, "summary": kind, "kind": kind, "kinds": []string{kind}, "suggest": []string{"setup"},
			"releases": []any{map[string]any{"version": "1.0.0", "artifacts": map[string]any{"any": map[string]any{
				"url": "missing.tar.gz", "sha256": strings.Repeat("0", 64), "size": 1}}}}}
	}
	body, err := json.Marshal(map[string]any{"registry_version": 1, "packages": map[string]any{
		"pluxy/codex":    entry("provider"),
		"pluxy/claude":   entry("provider"),
		"pluxy/gemini":   entry("provider"),
		"pluxy/opencode": entry("client"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "index.json")
	writeTestFile(t, path, string(body))
	return path
}

type declinedHarness struct {
	trustHarness
	t *testing.T
}

func startDeclinedHarness(t *testing.T) declinedHarness {
	t.Helper()
	h := startTrustCore(t, Options{Bundled: providerIndex(t)})
	h.c.setup.mu.Lock()
	h.c.setup.found.Clients = []management.SetupClient{{ID: "opencode", Installed: true}}
	h.c.setup.found.SignIns = []management.SetupSignIn{
		{Provider: "pluxy/codex", From: "codex", Label: "Codex is signed in on this computer"},
		{Provider: "pluxy/claude", From: "claude-code", Label: "Claude Code is signed in on this computer"},
	}
	h.c.setup.mu.Unlock()
	return declinedHarness{h, t}
}

func (h declinedHarness) setup() management.Setup {
	h.t.Helper()
	var s management.Setup
	decodeReply(h.t, h.call(h.t, http.MethodGet, "/setup", nil), &s)
	return s
}

func (h declinedHarness) apply(body map[string]any) {
	h.t.Helper()
	if rec := h.call(h.t, http.MethodPost, "/setup/apply", body); rec.Code != http.StatusOK {
		h.t.Fatalf("POST /setup/apply %v: %d %s", body, rec.Code, rec.Body)
	}
}

func pickStates(s management.Setup) map[string]string {
	out := map[string]string{}
	for _, p := range s.Picks {
		state := "plain"
		switch {
		case p.Declined && p.Suggested:
			state = "declined and suggested"
		case p.Declined:
			state = "declined"
		case p.Suggested:
			state = "suggested"
		}
		out[p.ID] = state
	}
	return out
}

func TestSetupStopsSuggestingProvidersThePersonPassedOver(t *testing.T) {
	t.Run("a provider pick declines the suggested providers it left out", func(t *testing.T) {
		h := startDeclinedHarness(t)
		before := h.setup()
		want := map[string]string{"pluxy/codex": "suggested", "pluxy/claude": "suggested", "pluxy/gemini": "plain", "pluxy/opencode": "suggested"}
		if got := pickStates(before); !maps.Equal(got, want) {
			t.Fatalf("before: %v, want %v", got, want)
		}

		h.apply(map[string]any{"picks": []string{"pluxy/gemini"}})
		after := h.setup()
		want = map[string]string{"pluxy/codex": "declined", "pluxy/claude": "declined", "pluxy/gemini": "plain", "pluxy/opencode": "suggested"}
		if got := pickStates(after); !maps.Equal(got, want) {
			t.Fatalf("after: %v, want %v", got, want)
		}
		for i, p := range after.Picks {
			if p.ID != before.Picks[i].ID {
				t.Errorf("picks[%d] moved from %s to %s", i, before.Picks[i].ID, p.ID)
			}
			if p.Declined && p.Because != "" {
				t.Errorf("%s is declined and still says %q", p.ID, p.Because)
			}
		}
	})

	t.Run("a later request for a declined pick takes it off the list", func(t *testing.T) {
		h := startDeclinedHarness(t)
		h.apply(map[string]any{"picks": []string{"pluxy/gemini"}})
		h.apply(map[string]any{"picks": []string{"pluxy/codex"}})
		want := map[string]string{"pluxy/codex": "suggested", "pluxy/claude": "declined", "pluxy/gemini": "plain", "pluxy/opencode": "suggested"}
		if got := pickStates(h.setup()); !maps.Equal(got, want) {
			t.Fatalf("after asking for codex: %v, want %v", got, want)
		}
	})

	t.Run("a tool pick declines nothing", func(t *testing.T) {
		h := startDeclinedHarness(t)
		h.apply(map[string]any{"picks": []string{"pluxy/opencode"}})
		for id, state := range pickStates(h.setup()) {
			if state == "declined" {
				t.Errorf("%s is declined after a tool pick", id)
			}
		}
	})

	t.Run("a request whose every pick carries a consent declines nothing", func(t *testing.T) {
		h := startDeclinedHarness(t)
		h.apply(map[string]any{
			"picks":    []string{"pluxy/gemini"},
			"consents": []map[string]string{{"id": "pluxy/gemini", "expect_sha256": strings.Repeat("a", 64)}},
		})
		for id, state := range pickStates(h.setup()) {
			if state == "declined" {
				t.Errorf("%s is declined after a consent for another pick", id)
			}
		}
	})

	t.Run("the update check alone declines nothing", func(t *testing.T) {
		h := startDeclinedHarness(t)
		h.apply(map[string]any{"picks": []string{}, "update_check": true})
		for id, state := range pickStates(h.setup()) {
			if state == "declined" {
				t.Errorf("%s is declined after the update check", id)
			}
		}
	})

	t.Run("the list is kept across a restart in setup.json", func(t *testing.T) {
		h := startDeclinedHarness(t)
		h.apply(map[string]any{"picks": []string{"pluxy/gemini"}})
		raw, err := os.ReadFile(filepath.Join(StateDir(h.cfgPath), setupFileName))
		if err != nil {
			t.Fatal(err)
		}
		var f setupStateFile
		if err := json.Unmarshal(raw, &f); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(f.Declined, []string{"pluxy/claude", "pluxy/codex"}) || f.Format != setupFileFormat {
			t.Errorf("setup.json declined %v format %d", f.Declined, f.Format)
		}
		m := newSetupManager(filepath.Join(StateDir(h.cfgPath), setupFileName), h.c.setupCoreTarget, false)
		if got := m.declinedSet(); !maps.Equal(got, map[string]bool{"pluxy/claude": true, "pluxy/codex": true}) {
			t.Errorf("reloaded declined = %v", got)
		}
	})

	t.Run("a declined pick that got installed another way is not declined", func(t *testing.T) {
		picks := buildSetupPicks([]management.Registry{{Packages: []management.RegistryPackage{
			{ID: "pluxy/codex", Kind: "provider", Suggest: []string{"setup"}},
		}}}, packages.State{"pluxy/codex": {ID: "pluxy/codex"}}, management.SetupFound{}, map[string]bool{"pluxy/codex": true})
		if len(picks) != 1 || picks[0].Declined || !picks[0].Installed {
			t.Errorf("picks = %+v", picks)
		}
	})
}

func TestSetupPools(t *testing.T) {
	oauth := &protocol.Credential{Kind: "oauth"}
	key := &protocol.Credential{Kind: protocol.CredentialAPIKey}
	accounts := []route.Account{
		{ID: "claude-key", Extension: "pluxy/claude", Credential: key},
		{ID: "codex-b", Extension: "pluxy/codex", Kind: "oauth", Priority: math.MinInt},
		{ID: "claude-a", Extension: "pluxy/claude", Kind: "oauth", Priority: 1},
		{ID: "codex-a", Extension: "pluxy/codex", Kind: "oauth", Priority: 5},
		{ID: "claude-b", Extension: "pluxy/claude", Credential: oauth},
	}
	want := []management.SetupPool{
		{Provider: "pluxy/claude", Kind: "api_key", Accounts: []string{"claude-key"}},
		{Provider: "pluxy/claude", Kind: "oauth", Accounts: []string{"claude-a", "claude-b"}},
		{Provider: "pluxy/codex", Kind: "oauth", Accounts: []string{"codex-a", "codex-b"}},
	}
	if got := setupPools(accounts); !reflect.DeepEqual(got, want) {
		t.Errorf("pools = %+v, want %+v", got, want)
	}
	if got := setupPools(nil); got == nil || len(got) != 0 {
		t.Errorf("no accounts: pools = %#v, want an empty list", got)
	}
}

func TestSetupOffersTheAddOnOfEveryToolItFinds(t *testing.T) {
	for _, id := range connectableTools() {
		pkg := clientPackages[id]
		if !slices.Contains(packages.SetupPickOrder, pkg) {
			t.Errorf("%s, the add-on that connects %s, is not a setup pick", pkg, id)
		}
		regs := []management.Registry{{Packages: []management.RegistryPackage{{ID: pkg, Kind: "client", Tier: "pick", Suggest: []string{packages.SuggestSetup}, Title: pkg, Summary: pkg}}}}
		picks := buildSetupPicks(regs, packages.State{}, management.SetupFound{
			Clients: []management.SetupClient{{ID: id, Installed: true, State: management.ClientStateNotConfigured}},
		}, nil)
		if len(picks) != 1 || !picks[0].Suggested || !strings.HasSuffix(picks[0].Because, " is installed on this computer") {
			t.Errorf("setup with %s found = %+v, want %s suggested", id, picks, pkg)
		}
	}
}
