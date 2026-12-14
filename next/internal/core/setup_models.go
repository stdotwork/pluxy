package core

import (
	"cmp"
	"context"
	"fmt"
	"maps"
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
	chat := chatNames(names)
	if best := preferredModel(tool, chat); best != "" {
		return best
	}
	return bestModelName(chat)
}

func preferredModel(tool string, chat []string) string {
	for _, word := range clientModelPreferences[tool] {
		for _, n := range chat {
			if strings.Contains(strings.ToLower(n), word) {
				return n
			}
		}
	}
	return ""
}

func suggestServed(tool string, served []route.ServedModel) string {
	tool = toolID(tool)
	if best := suggestFrom(tool, ownModels(tool, served)); best != "" {
		return best
	}
	chat := chatModels(served)
	if best := preferredModel(tool, modelIDs(chat)); best != "" {
		return best
	}
	return bestModelName(modelIDs(mainProviderModels(chat)))
}

var (
	highTierWords = []string{"fable", "opus", "pro", "max", "ultra", "large"}
	lowTierWords  = []string{"mini", "nano", "lite", "flash", "fast", "haiku", "small", "tiny", "micro", "air"}
	bigFour       = []string{"pluxy/claude", "pluxy/codex", "pluxy/xai", "pluxy/antigravity"}
)

func modelTier(id string) int {
	lower := strings.ToLower(id)
	has := func(words []string) bool {
		return slices.ContainsFunc(words, func(w string) bool { return hasAlphaWord(lower, w) })
	}
	switch {
	case has(lowTierWords):
		return 0
	case has(highTierWords):
		return 2
	}
	return 1
}

func bestModelName(names []string) string {
	best, bestTier := "", -1
	var bestRank tierRank
	for _, n := range names {
		tier, rank := modelTier(n), parseTierRank(n)
		if best == "" || tier > bestTier || tier == bestTier && betterTierRank(rank, bestRank) {
			best, bestTier, bestRank = n, tier, rank
		}
	}
	return best
}

func mainProviderModels(chat []route.ServedModel) []route.ServedModel {
	accounts := map[string]map[string]bool{}
	for _, m := range chat {
		if accounts[m.Extension] == nil {
			accounts[m.Extension] = map[string]bool{}
		}
		for _, a := range m.Accounts {
			accounts[m.Extension][a] = true
		}
	}
	rank := func(ext string) int {
		if i := slices.Index(bigFour, ext); i >= 0 {
			return i
		}
		return len(bigFour)
	}
	main := ""
	for ext, accts := range accounts {
		if main == "" {
			main = ext
			continue
		}
		a, b := len(accts), len(accounts[main])
		if a > b || a == b && (rank(ext) < rank(main) || rank(ext) == rank(main) && ext < main) {
			main = ext
		}
	}
	return slices.DeleteFunc(slices.Clone(chat), func(m route.ServedModel) bool { return m.Extension != main })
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
	return suggestServed(tool, served), names, groups
}

var geminiHelperModels = map[string][]string{
	"flash-lite":             {"gemini-3.1-flash-lite", "gemini-3.5-flash-lite"},
	"gemini-3-flash-preview": {"gemini-3.8-flash", "gemini-3.5-flash"},
	"gemini-3-pro-preview":   {"gemini-3.1-pro-preview", "gemini-3.1-pro-preview-customtools", "gemini-2.5-pro"},
	"gemini-3.1-flash-lite":  nil,
	"gemini-2.5-pro":         nil,
	"gemini-2.5-flash":       nil,
	"gemini-2.5-flash-lite":  nil,
}

func geminiHelperBases() []string {
	bases := slices.Collect(maps.Keys(geminiHelperModels))
	slices.Sort(bases)
	return bases
}

func geminiHelpers(chosen string, candidates, served []string) []map[string]string {
	if chosen == "" || chosen == ModelPlaceholder {
		return []map[string]string{}
	}
	var small []string
	for _, n := range chatNames(candidates) {
		if modelTier(n) == 0 {
			small = append(small, n)
		}
	}
	target := cmp.Or(bestModelName(small), chosen)
	rows := []map[string]string{}
	for _, base := range geminiHelperBases() {
		if slices.Contains(served, base) && !slices.ContainsFunc(geminiHelperModels[base], func(m string) bool { return !slices.Contains(served, m) }) {
			continue
		}
		rows = append(rows, map[string]string{"model": base, "use": target})
	}
	return rows
}
