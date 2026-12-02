package route

import (
	"strings"

	"github.com/stdotwork/pluxy/next/internal/scrub"
)

const maxSummary = 256

func sanitizeSummary(s string) string {
	s = scrub.Text(strings.TrimSpace(s))
	if runes := []rune(s); len(runes) > maxSummary {
		return string(runes[:maxSummary-3]) + "..."
	}
	return s
}
