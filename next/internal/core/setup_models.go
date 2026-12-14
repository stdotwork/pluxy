package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/management"
)

const maxClientModel = 240

const codexTOMLNote = "Leave model_provider out of config.toml: Codex resumes and lists only the conversations of the provider in use, " +
	"and the ones you already have belong to the built-in openai provider. If config.toml already has tables (lines such as [name]), " +
	"put model and openai_base_url above the first table: a key written below a table line belongs to that table, not to the file. " +
	"auth.json is where Codex keeps its sign-in: if it holds a ChatGPT sign-in, add only auth_mode and OPENAI_API_KEY to it, keeping its other keys, " +
	"and put the earlier auth_mode and OPENAI_API_KEY back to disconnect."

func checkClientModel(model string) (string, error) {
	model = strings.TrimSpace(model)
	if utf8.RuneCountInString(model) > maxClientModel || !utf8.ValidString(model) {
		return "", fmt.Errorf("model is at most %d characters of text", maxClientModel)
	}
	if strings.ContainsFunc(model, unicode.IsControl) {
		return "", fmt.Errorf("model has no control characters")
	}
	return model, nil
}

var clientModelPreferences = map[string][]string{
	"claude-code":    {"claude-opus", "claude-sonnet", "claude"},
	"codex":          {"codex", "gpt-"},
	"claude-desktop": {"claude-opus", "claude-sonnet", "claude"},
	"grok-build":     {"grok-code", "grok"},
	"gemini-cli":     {"gemini"},
}

var nativeExtensions = map[string]string{
	"claude-code":    "pluxy/claude",
	"claude-desktop": "pluxy/claude",
	"codex":          codexExtension,
	"grok-build":     "pluxy/xai",
	"gemini-cli":     "pluxy/gemini",
}

func toolID(tool string) string {
	if id, ok := clientSnippetID(tool); ok {
		return id
	}
	return tool
}

func ownModels(tool string, served []route.ServedModel) []string {
	ext := nativeExtensions[toolID(tool)]
	var own []string
	for _, m := range served {
		if ext != "" && m.Extension == ext && m.AnswersChat() {
			own = append(own, m.ID)
		}
	}
	return own
}

func SuggestClientModel(tool string, names, own []string) string {
	tool = toolID(tool)
	if best := suggestFrom(tool, own); best != "" {
		return best
	}
	return suggestFrom(tool, names)
}

func suggestFrom(tool string, names []string) string {
	var chat []string
	for _, n := range names {
		if !route.NonChatName(n) {
			chat = append(chat, n)
		}
	}
	for _, word := range clientModelPreferences[tool] {
		for _, n := range chat {
			if strings.Contains(strings.ToLower(n), word) {
				return n
			}
		}
	}
	if len(chat) > 0 {
		return chat[0]
	}
	return ""
}

func (c *Core) clientModel(ctx context.Context, tool, asked string) (string, []string, []management.ClientModelGroup) {
	s, release := c.acquire()
	served := s.Router.ServedModels(ctx)
	release()
	var names []string
	var groups []management.ClientModelGroup
	served = usableModels(toolID(tool), served)
	for _, m := range served {
		names = append(names, m.ID)
		i := slices.IndexFunc(groups, func(g management.ClientModelGroup) bool { return g.Extension == m.Extension })
		if i < 0 {
			groups = append(groups, management.ClientModelGroup{Extension: m.Extension})
			i = len(groups) - 1
		}
		groups[i].Models = append(groups[i].Models, m.ID)
	}
	slices.SortStableFunc(groups, func(a, b management.ClientModelGroup) int { return strings.Compare(a.Extension, b.Extension) })
	if asked != "" {
		return asked, names, groups
	}
	return SuggestClientModel(tool, names, ownModels(tool, served)), names, groups
}
