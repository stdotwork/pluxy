package sdk

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// NamesModel reports whether message names model by its whole name: "gpt-5" is named by
// "models/gpt-5:generate" and "openai/gpt-5", not by "gpt-5-codex", "gpt-5.1" or "file-gpt-5".
func NamesModel(message, model string) bool {
	if model == "" {
		return false
	}
	for end := 0; ; {
		i := strings.Index(message[end:], model)
		if i < 0 {
			return false
		}
		start := end + i
		end = start + len(model)
		before, _ := utf8.DecodeLastRuneInString(strings.TrimRight(message[:start], "-."))
		after, _ := utf8.DecodeRuneInString(strings.TrimLeft(message[end:], "-."))
		if !inName(before) && !inName(after) {
			return true
		}
	}
}

func inName(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
