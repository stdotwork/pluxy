package core

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	kiloSchema             = "https://app.kilo.ai/config.json"
	crushSchema            = "https://charm.land/crush.json"
	geminiAuthType         = "gemini-api-key"
	claudeDesktopProfileID = "00000000-0000-4000-8000-000000831700"
)

var claudeDesktopFamilies = []string{"sonnet", "opus", "haiku", "fable", "mythos"}

func claudeDesktopDisplay(goos, rel string) string {
	switch goos {
	case "darwin":
		return "~/Library/Application Support/Claude-3p/" + rel
	case "windows":
		return `%LOCALAPPDATA%\Claude-3p\` + strings.ReplaceAll(rel, "/", `\`)
	}
	return displayPath("~/.config/Claude-3p/" + rel)
}

func claudeDesktopTier(model string) string {
	n := strings.ToLower(model)
	for _, f := range claudeDesktopFamilies {
		if n == "claude-"+f || strings.HasPrefix(n, "claude-"+f+"-") || strings.Contains(n, "-"+f+"-") {
			return f
		}
	}
	return ""
}

func claudeDesktopSnippet(goos, base, key, model string) ([]ClientSnippetFile, string) {
	entry := map[string]any{"name": model}
	if tier := claudeDesktopTier(model); tier != "" {
		entry["anthropicFamilyTier"] = tier
		entry["isFamilyDefault"] = true
	}
	files := []ClientSnippetFile{
		{claudeDesktopDisplay(goos, "configLibrary/"+claudeDesktopProfileID+".json"), prettyJSON(map[string]any{
			"inferenceProvider":            "gateway",
			"inferenceGatewayBaseUrl":      piBaseURL(base),
			"inferenceGatewayApiKey":       key,
			"inferenceGatewayAuthScheme":   "bearer",
			"inferenceCredentialKind":      "static",
			"modelDiscoveryEnabled":        false,
			"bootstrapEnabled":             false,
			"disableDeploymentModeChooser": true,
			"inferenceModels":              []any{entry},
		})},
		{claudeDesktopDisplay(goos, "claude_desktop_config.json"), prettyJSON(map[string]string{"deploymentMode": "3p"})},
		{claudeDesktopDisplay(goos, "configLibrary/_meta.json"), prettyJSON(map[string]any{
			"appliedId": claudeDesktopProfileID,
			"entries":   []any{map[string]string{"id": claudeDesktopProfileID, "name": "pluxy"}},
		})},
	}
	note := "Claude Desktop takes only Claude model names. These are the files of a new setup: create the configLibrary folder if it is missing, " +
		"and when _meta.json already lists configurations, add the pluxy entry to its entries and set appliedId to that entry's id instead of replacing the file. " +
		`On Windows 10, the MSIX install of Claude Desktop keeps the folder at %LOCALAPPDATA%\Packages\Claude_pzs8sxrjxfjjc\LocalCache\Local\Claude-3p.`
	return files, note
}

func grokSnippet(base, key, model string) ([]ClientSnippetFile, string) {
	id := "pluxy/" + model
	text := fmt.Sprintf("[models]\ndefault = %s\nsession_summary = %s\n\n[model.%s]\nmodel = %s\nbase_url = %s\nname = %s\napi_key = %s\napi_backend = \"responses\"\ncontext_window = %d",
		strconv.Quote(id), strconv.Quote(id), strconv.Quote(id), strconv.Quote(model), strconv.Quote(codexBaseURL(base)), strconv.Quote(model), strconv.Quote(key), defaultWindow)
	return []ClientSnippetFile{{displayPath("~/.grok/config.toml"), text}},
		`Add a [model."pluxy/<model-id>"] table like this one for each other model you want to switch to.`
}

func hermesSnippet(goos, base, key, model string) []ClientSnippetFile {
	text := fmt.Sprintf("providers:\n  pluxy:\n    api: %q\n    api_key: %q\n    transport: chat_completions\n    default_model: %q\nmodel:\n  provider: custom:pluxy\n  default: %q\n  api_mode: chat_completions",
		codexBaseURL(base), key, model, model)
	return []ClientSnippetFile{{hermesConfigDisplay(goos), text}}
}

func geminiSnippet(base, key, model string, pool []string) []ClientSnippetFile {
	settings := map[string]any{
		"security": map[string]any{"auth": map[string]string{"selectedType": geminiAuthType}},
	}
	if overrides := geminiOverrides(geminiHelpers(model, pool, pool)); len(overrides) > 0 {
		settings["modelConfigs"] = map[string]any{"customOverrides": overrides}
	}
	return []ClientSnippetFile{
		{displayPath("~/.gemini/.env"), fmt.Sprintf("GEMINI_API_KEY=%s\nGOOGLE_GEMINI_BASE_URL=%s\nGEMINI_MODEL=%s", key, piBaseURL(base), model)},
		{displayPath("~/.gemini/settings.json"), prettyJSON(settings)},
	}
}

func geminiOverrides(helpers []map[string]string) []map[string]any {
	var out []map[string]any
	for _, h := range helpers {
		out = append(out, map[string]any{"match": map[string]string{"model": h["model"]}, "modelConfig": map[string]string{"model": h["use"]}})
	}
	return out
}

func aiderSnippet(base, key, model string) []ClientSnippetFile {
	return []ClientSnippetFile{{displayPath("~/.aider.conf.yml"),
		fmt.Sprintf("openai-api-base: %q\nopenai-api-key: %q\nmodel: %q", codexBaseURL(base), key, "openai/"+model)}}
}

func crushSnippet(base, key, model string) []ClientSnippetFile {
	role := map[string]string{"model": model, "provider": "pluxy"}
	return []ClientSnippetFile{{displayPath("~/.config/crush/crush.json"), prettyJSON(map[string]any{
		"$schema": crushSchema,
		"providers": map[string]any{"pluxy": map[string]any{
			"name":            "pluxy",
			"type":            "openai-compat",
			"base_url":        codexBaseURL(base),
			"api_key":         key,
			"discover_models": true,
		}},
		"models": map[string]any{"large": role, "small": role},
	})}}
}

func openCodeLikeSnippet(schema, base, key, model string, pool []string) string {
	return prettyJSON(map[string]any{
		"$schema": schema,
		"provider": map[string]any{
			"pluxy": map[string]any{
				"npm":     "@ai-sdk/openai-compatible",
				"name":    "pluxy",
				"options": map[string]string{"baseURL": base + "/v1", "apiKey": key},
				"models":  openCodeSnippetModels(model, pool),
			},
		},
		"model": "pluxy/" + model,
	})
}
