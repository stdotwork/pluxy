package anthropicmessages

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const billingLinePrefix = "x-anthropic-billing-header:"

var billingLine = regexp.MustCompile(`^` + billingLinePrefix + `[ \t]*[\w.-]+=[!-:<-~]*(?:[ \t]*;[ \t]*[\w.-]+=[!-:<-~]*)*[ \t]*;?[ \t\r]*$`)

// CutBillingLine removes the billing line Claude Code puts first in its system prompt, which only
// Anthropic reads, from the start of a system text. It returns the text after that line, and
// whether the line was there. The line is removed only when all of it reads as key=value pairs
// separated by semicolons; otherwise the text is returned whole. Instructions on that line that
// read as such pairs cannot be told apart from it and are removed with it.
func CutBillingLine(text string) (rest string, found bool) {
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	if !strings.HasPrefix(trimmed, billingLinePrefix) {
		return text, false
	}
	line, rest, _ := strings.Cut(trimmed, "\n")
	if !billingLine.MatchString(line) {
		return text, false
	}
	if strings.TrimSpace(rest) == "" {
		return "", true
	}
	return strings.TrimLeft(rest, "\r\n"), true
}

// WithoutBillingLine returns items with CutBillingLine applied to the text parts of system
// messages, for an upstream other than Anthropic. A part or message left empty is removed. The
// items passed in are not modified.
func WithoutBillingLine(items []llm.Item) []llm.Item {
	var out []llm.Item
	for i, it := range items {
		content, cut := cutBillingParts(it)
		if cut && out == nil {
			out = append(make([]llm.Item, 0, len(items)), items[:i]...)
		}
		if out == nil || cut && len(content) == 0 {
			continue
		}
		it.Content = content
		out = append(out, it)
	}
	if out == nil {
		return items
	}
	return out
}

func cutBillingParts(it llm.Item) ([]llm.Part, bool) {
	if it.Type != llm.ItemTypeMessage || it.Role != llm.RoleSystem {
		return it.Content, false
	}
	kept, cut := make([]llm.Part, 0, len(it.Content)), false
	for _, p := range it.Content {
		if p.Type == llm.PartText {
			rest, found := CutBillingLine(p.Text)
			cut = cut || found
			if found && rest == "" {
				continue
			}
			p.Text = rest
		}
		kept = append(kept, p)
	}
	if !cut {
		return it.Content, false
	}
	return kept, true
}
