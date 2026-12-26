package main

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/management"
)

var providerTitles = map[string]string{
	"claude":            "Claude",
	"codex":             "ChatGPT (Codex)",
	"gemini":            "Gemini",
	"openai-compatible": "Other service",
	"xai":               "Grok (xAI)",
	"antigravity":       "Antigravity",
	"devin":             "Devin",
	"kimi":              "Kimi Code",
	"meta":              "Meta Muse",
	"vertex":            "Vertex AI",
	"ai-studio":         "AI Studio",
	"aistudio":          "AI Studio",
	"ollama-quota":      "Ollama Cloud",
	"zai-quota":         "Z.ai",
}

var identitySlots = map[string]map[string]int{
	"provider": {"claude": 1, "codex": 2, "meta": 3, "xai": 4, "antigravity": 5, "kimi": 6, "gemini": 7, "devin": 8},
	"tool":     {"claude-code": 1, "codex": 2, "hermes": 3, "opencode": 4, "pi": 5, "crush": 6, "gemini-cli": 7, "kilo": 8},
}

func shortID(extension string) string { return extension[strings.LastIndex(extension, "/")+1:] }

func providerTitle(extension string) string {
	id := shortID(extension)
	if t := providerTitles[id]; t != "" {
		return t
	}
	words := strings.TrimSpace(strings.NewReplacer("-", " ", "_", " ").Replace(id))
	if words == "" {
		return "No provider"
	}
	first := []rune(words)
	return string(unicode.ToUpper(first[0])) + string(first[1:])
}

func slotOf(kind, id string) int {
	id = shortID(id)
	if slot := identitySlots[kind][id]; slot > 0 {
		return slot
	}
	h := uint32(0)
	for _, r := range id {
		h = h*31 + uint32(r)
	}
	return int(h%uint32(len(slotColours))) + 1
}

func slug(name string) string {
	var b strings.Builder
	gap := false
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsNumber(r) || r == '.' || r == '_' || r == '@' {
			if gap && b.Len() > 0 {
				b.WriteByte('-')
			}
			gap = false
			b.WriteRune(r)
			continue
		}
		gap = true
	}
	return b.String()
}

func sameName(name, said string) bool {
	return strings.EqualFold(strings.TrimSpace(name), strings.TrimSpace(said)) || slug(name) != "" && slug(name) == slug(said)
}

type named struct {
	id, name, detail string
	alias            []string
	off              bool
}

func namedAccounts(accounts []management.Account) []named {
	out := make([]named, len(accounts))
	for i, a := range accounts {
		out[i] = named{id: a.ID, name: cmpOr(a.Name, a.Label), detail: providerTitle(a.Extension), alias: []string{a.PublicID}, off: a.Disabled}
	}
	return out
}

func matching(all []named, said string) []named {
	var byName []named
	for _, n := range all {
		if n.id == said {
			return []named{n}
		}
		for _, alias := range n.alias {
			if alias != "" && alias == said {
				return []named{n}
			}
		}
		if n.name != "" && sameName(n.name, said) {
			byName = append(byName, n)
		}
	}
	return byName
}

func handle(all []named, id string) string {
	for _, n := range all {
		if n.id != id {
			continue
		}
		if s := slug(n.name); s != "" {
			if found := matching(all, s); len(found) == 1 && found[0].id == id {
				return s
			}
		}
	}
	return id
}

func ambiguous(said, kinds string, found []named, command func(id string) string) error {
	var each []string
	for _, n := range found {
		shown := n.id
		if n.detail != "" {
			shown = n.detail + ": " + n.id
		}
		each = append(each, shown)
	}
	return usageError{fmt.Sprintf("%d %s are named %q (%s): give the ID of the one you mean, such as %s", len(found), kinds, said, strings.Join(each, ", "), command(found[0].id))}
}
