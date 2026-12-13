package core

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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

var notChat = []string{"embed", "image", "tts", "whisper", "moderation", "dall-e", "audio", "realtime", "transcribe"}

var clientModelPreferences = map[string][]string{
	"claude-code":    {"claude-opus", "claude-sonnet", "claude"},
	"codex":          {"codex", "gpt-"},
	"claude-desktop": {"claude-opus", "claude-sonnet", "claude"},
	"grok-build":     {"grok-code", "grok"},
}

func SuggestClientModel(tool string, names []string) string {
	if id, ok := clientSnippetID(tool); ok {
		tool = id
	}
	var chat []string
	for _, n := range names {
		if !containsAny(strings.ToLower(n), notChat) {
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

func generatesContent(methods []string) bool {
	return len(methods) == 0 || slices.Contains(methods, "generateContent") || slices.Contains(methods, "streamGenerateContent")
}

func (c *Core) clientModel(ctx context.Context, tool, asked string) (string, []string) {
	s, release := c.acquire()
	served := s.Router.ServedModels(ctx)
	release()
	names := make([]string, len(served))
	var generating []string
	for i, m := range served {
		names[i] = m.ID
		if generatesContent(m.GenerationMethods) {
			generating = append(generating, m.ID)
		}
	}
	if asked != "" {
		return asked, names
	}
	return SuggestClientModel(tool, generating), names
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}
