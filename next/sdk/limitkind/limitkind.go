package limitkind

import (
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

var rateLimitPhrases = []string{
	"per minute", "perminute", "per_minute", "rate limit", "rate_limit", "ratelimit",
	"too many requests", "concurren", "capacity", "overloaded", "slow down",
}

var quotaPhrases = []string{
	"insufficient_quota", "insufficient quota", "exceeded your current quota", "quota exhausted",
	"quota_exhausted", "billing", "credit balance", "insufficient balance", "insufficient_balance",
	"insufficient credits", "out of credits", "daily limit", "per day", "perday", "per_day",
	"weekly limit", "monthly limit", "spending limit", "usage limit",
}

// Of decides from an upstream error's text whether a 429 is a rate limit or a used-up quota. The
// parts are the error's code, type, status, message and raw body, in any order and as the upstream
// wrote them; they are searched lower-cased. A phrase that names a short window or a load limit
// ("per minute", "rate limit", "overloaded") decides first, then one that names a spent allowance
// ("insufficient_quota", "billing", "per day"), so a Gemini quota reply whose quotaId says
// "PerMinute" is a rate limit although its message also mentions billing.
//
// It returns llm.CodeRateLimit, llm.CodeQuota or "" when the text says neither, and a caller then
// keeps its default. A provider's structured signal (a reason code, a header) decides before this.
func Of(parts ...string) string {
	text := strings.ToLower(strings.Join(parts, "\n"))
	for _, p := range rateLimitPhrases {
		if strings.Contains(text, p) {
			return llm.CodeRateLimit
		}
	}
	for _, p := range quotaPhrases {
		if strings.Contains(text, p) {
			return llm.CodeQuota
		}
	}
	return ""
}
