package anthropicmessages

import (
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/sdk/llm"
)

const billingLinePrefix = "x-anthropic-billing-header:"

// IsBillingLine reports whether a system text is the billing line Claude Code puts first in its
// system prompt, which only Anthropic reads.
func IsBillingLine(text string) bool {
	return strings.HasPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), billingLinePrefix)
}

// WithoutBillingLine returns items without the text parts of system messages that IsBillingLine
// matches, for an upstream other than Anthropic. It leaves items as it is.
func WithoutBillingLine(items []llm.Item) []llm.Item {
	var out []llm.Item
	for i, it := range items {
		if it.Type != llm.ItemTypeMessage || it.Role != llm.RoleSystem {
			if out != nil {
				out = append(out, it)
			}
			continue
		}
		kept := make([]llm.Part, 0, len(it.Content))
		for _, p := range it.Content {
			if p.Type != llm.PartText || !IsBillingLine(p.Text) {
				kept = append(kept, p)
			}
		}
		if len(kept) == len(it.Content) {
			if out != nil {
				out = append(out, it)
			}
			continue
		}
		if out == nil {
			out = append(make([]llm.Item, 0, len(items)), items[:i]...)
		}
		if len(kept) > 0 {
			it.Content = kept
			out = append(out, it)
		}
	}
	if out == nil {
		return items
	}
	return out
}
