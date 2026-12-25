package core

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/stdotwork/pluxy/internal/toolenv"
)

const openCodeSchema = "https://opencode.ai/config.json"

const (
	piAdapterFolder = "pluxy-provider"
	piConfigFile    = "pluxy.json"
	piProvider      = "pluxy"
)

func codexBaseURL(address string) string {
	a := strings.TrimRight(address, "/")
	if strings.HasSuffix(a, "/v1") {
		return a
	}
	return a + "/v1"
}

func piBaseURL(address string) string {
	a := strings.TrimRight(address, "/")
	return strings.TrimSuffix(a, "/v1")
}

func ompBaseURL(address string) string { return codexBaseURL(address) }

type ClientSnippet struct {
	Tool  string              `json:"tool"`
	Name  string              `json:"name"`
	Files []ClientSnippetFile `json:"files"`
	Note  string              `json:"note,omitempty"`
}

type ClientSnippetFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

var ClientSnippetTools = []string{"claude-code", "codex", "opencode", "pi", "omp", "claude-desktop", "grok-build", "hermes", "gemini-cli", "aider", "crush", "kilo"}

var clientSnippetNames = map[string]string{
	"claude-code": "claude-code", "claude": "claude-code", "pluxy/claude-code": "claude-code",
	"codex": "codex", "codex-cli": "codex", "pluxy/codex-setup": "codex",
	"opencode": "opencode", "pluxy/opencode": "opencode",
	"pi": "pi", "pluxy/pi-setup": "pi",
	"omp": "omp", "oh-my-pi": "omp", "pluxy/omp-setup": "omp",
	"claude-desktop": "claude-desktop", "pluxy/claude-desktop": "claude-desktop",
	"grok-build": "grok-build", "grok": "grok-build", "pluxy/grok-setup": "grok-build",
	"hermes": "hermes", "hermes-agent": "hermes", "pluxy/hermes-setup": "hermes",
	"gemini-cli": "gemini-cli", "gemini": "gemini-cli", "pluxy/gemini-setup": "gemini-cli",
	"aider": "aider", "pluxy/aider-setup": "aider",
	"crush": "crush", "pluxy/crush-setup": "crush",
	"kilo": "kilo", "kilo-cli": "kilo", "kilocode": "kilo", "pluxy/kilo-setup": "kilo",
}

func prettyJSON(v any) string {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
	return strings.TrimSuffix(b.String(), "\n")
}

const ModelPlaceholder = "<model-id>"

func ClientSnippetFor(tool, baseURL, key, model string) (ClientSnippet, bool) {
	return ClientSnippetForPool(tool, baseURL, key, model, nil)
}

func ClientSnippetForPool(tool, baseURL, key, model string, pool []string) (ClientSnippet, bool) {
	if model == "" {
		model = ModelPlaceholder
	}
	return clientSnippet(tool, baseURL, key, model, pool, nil)
}

func clientSnippetID(tool string) (string, bool) {
	id, ok := clientSnippetNames[strings.ToLower(strings.TrimSpace(tool))]
	return id, ok
}

func clientSnippet(tool, baseURL, key, model string, pool []string, tiers map[string]string) (ClientSnippet, bool) {
	id, ok := clientSnippetID(tool)
	if !ok {
		return ClientSnippet{}, false
	}
	base := strings.TrimRight(baseURL, "/")
	spec, _ := clientSpecByID(id)
	s := ClientSnippet{Tool: id, Name: spec.name}
	switch id {
	case "claude-code":
		env := map[string]string{
			"ANTHROPIC_BASE_URL":                         base,
			"ANTHROPIC_AUTH_TOKEN":                       key,
			"CLAUDE_CODE_ENABLE_GATEWAY_MODEL_DISCOVERY": "1",
			"CLAUDE_CODE_AUTO_MODE_SERVER":               "0",
		}
		doc := map[string]any{"env": env}
		if model != "" {
			doc["model"] = model
			for _, r := range claudeRoles {
				env["ANTHROPIC_DEFAULT_"+strings.ToUpper(r)+"_MODEL"] = cmp.Or(tiers[r], model)
			}
		}
		s.Files = []ClientSnippetFile{{displayPath("~/.claude/settings.json"), prettyJSON(doc)}}
	case "codex":
		head := ""
		if model != "" {
			head = fmt.Sprintf("model = %q\n", model)
		}
		s.Files = []ClientSnippetFile{
			{displayPath("~/.codex/config.toml"), fmt.Sprintf("%sopenai_base_url = %q", head, codexBaseURL(base))},
			{displayPath("~/.codex/auth.json"), prettyJSON(map[string]string{"auth_mode": "apikey", "OPENAI_API_KEY": key})},
		}
		s.Note = codexTOMLNote
	case "opencode":
		m := cmp.Or(model, ModelPlaceholder)
		s.Files = []ClientSnippetFile{{displayPath("~/.config/opencode/opencode.jsonc"), openCodeLikeSnippet(openCodeSchema, base, key, m, pool)}}
	case "kilo":
		m := cmp.Or(model, ModelPlaceholder)
		s.Files = []ClientSnippetFile{{displayPath("~/.config/kilo/kilo.jsonc"), openCodeLikeSnippet(kiloSchema, base, key, m, pool)}}
	case "pi":
		m := cmp.Or(model, ModelPlaceholder)
		s.Files = []ClientSnippetFile{
			{displayPath("~/.pi/agent/" + piConfigFile), prettyJSON(map[string]string{"baseUrl": piBaseURL(base), "apiKey": key})},
			{displayPath("~/.pi/agent/settings.json"), prettyJSON(map[string]any{
				"packages":        []string{"./" + piAdapterFolder},
				"defaultProvider": piProvider,
				"defaultModel":    m,
			})},
		}
		s.Note = "Pi also needs pluxy's adapter in " + displayPath("~/.pi/agent/"+piAdapterFolder) + ", which the desktop app installs."
	case "omp":
		m := cmp.Or(model, ModelPlaceholder)
		s.Files = []ClientSnippetFile{
			{displayPath("~/.omp/agent/models.yml"), fmt.Sprintf(`providers:
  pluxy:
    baseUrl: %q
    apiKey: %q
    api: openai-responses
    discovery:
      type: openai-models-list`, ompBaseURL(base), key)},
			{displayPath("~/.omp/agent/config.yml"), fmt.Sprintf(`modelRoles:
  default: %q`, "pluxy/"+m)},
		}
	case "claude-desktop":
		s.Files, s.Note = claudeDesktopSnippet(runtime.GOOS, base, key, cmp.Or(model, ModelPlaceholder))
	case "grok-build":
		s.Files, s.Note = grokSnippet(base, key, cmp.Or(model, ModelPlaceholder))
	case "hermes":
		s.Files = hermesSnippet(runtime.GOOS, base, key, cmp.Or(model, ModelPlaceholder))
	case "gemini-cli":
		s.Files = geminiSnippet(base, key, cmp.Or(model, ModelPlaceholder), pool)
	case "aider":
		s.Files = aiderSnippet(base, key, cmp.Or(model, ModelPlaceholder))
	case "crush":
		s.Files = crushSnippet(base, key, cmp.Or(model, ModelPlaceholder))
	}
	return s, true
}

func openCodeSnippetModels(chosen string, pool []string) map[string]any {
	models := map[string]any{chosen: openCodeSnippetModel(chosen)}
	for _, id := range pool {
		if len(models) >= maxToolModels {
			break
		}
		if _, ok := models[id]; !ok && usableModel("opencode", id) {
			models[id] = openCodeSnippetModel(id)
		}
	}
	return models
}

func openCodeSnippetModel(id string) map[string]any {
	entry := map[string]any{"name": id}
	if sdk := openCodeNativeSDK(id); sdk != "" {
		entry["provider"] = map[string]string{"npm": sdk}
	}
	return entry
}

func openCodeNativeSDK(id string) string {
	name := path.Base(strings.ToLower(id))
	switch {
	case strings.Contains(name, "claude-"):
		return "@ai-sdk/anthropic"
	case strings.HasPrefix(name, "gpt-") && !strings.HasPrefix(name, "gpt-oss"):
		return "@ai-sdk/openai"
	}
	return ""
}

func clientSnippetIn(snip ClientSnippet, env toolenv.Env, home, goos string) ClientSnippet {
	if home == "" {
		return snip
	}
	dir, err := toolenv.Folder(snip.Tool, env, home, goos)
	if err != nil || dir == "" {
		return snip
	}
	files := make([]ClientSnippetFile, len(snip.Files))
	for i, f := range snip.Files {
		name := filepath.Base(f.Path)
		switch {
		case snip.Tool == "omp" && name == "models.yml":
			name, _ = ompFile(dir, "models.json", "models.yml", "models.yaml")
		case snip.Tool == "omp" && name == "config.yml":
			name, _ = ompFile(dir, "settings.json", "config.yml", "config.yaml")
		}
		files[i] = ClientSnippetFile{Path: homePath(home, clientConfigPath(dir, name)), Content: f.Content}
	}
	snip.Files = files
	if snip.Tool == "pi" {
		snip.Note = "Pi also needs pluxy's adapter in " + homePath(home, filepath.Join(dir, piAdapterFolder)) + ", which the desktop app installs."
	}
	return snip
}
