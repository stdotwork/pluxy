package limitkind

import (
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
)

var shortWindowPhrases = []string{"per min", "perminute", "per_minute", "per second", "per_second"}

var longWindowPhrases = []string{
	"per day", "perday", "per_day", "per week", "perweek", "per_week", "per month", "permonth", "per_month",
	"daily limit", "daily quota", "weekly limit", "weekly quota", "monthly limit", "monthly quota",
}

var rateLimitPhrases = []string{
	"rate limit", "rate_limit", "ratelimit", "too many requests", "concurren", "capacity", "overloaded",
	"slow down",
}

var quotaPhrases = []string{
	"insufficient_quota", "insufficient quota", "exceeded your current quota", "quota exhausted",
	"quota_exhausted", "billing", "credit balance", "insufficient balance", "insufficient_balance",
	"insufficient credits", "out of credits", "spending limit", "usage limit",
}

// Of decides from an upstream error's text whether a 429 is a rate limit or a used-up quota. The
// parts are the error's code, type, status, message and raw body, in any order and as the upstream
// wrote them; they are searched lower-cased. A short window ("per minute") decides first, then a
// long one ("per day", "weekly"), then a load limit ("rate limit", "overloaded"), then a spent
// allowance ("insufficient_quota", "billing"). So a Gemini quota reply whose quotaId says
// "PerMinute" is a rate limit although its message also mentions billing, and OpenAI's "Rate limit
// reached ... tokens per day" is a used-up quota.
//
// It returns llm.CodeRateLimit, llm.CodeQuota or "" when the text says neither, and a caller then
// keeps its default. A provider's structured signal (a reason code, a header) decides before this.
func Of(parts ...string) string {
	text := strings.ToLower(strings.Join(parts, "\n"))
	for _, tier := range []struct {
		phrases []string
		code    string
	}{
		{shortWindowPhrases, llm.CodeRateLimit},
		{longWindowPhrases, llm.CodeQuota},
		{rateLimitPhrases, llm.CodeRateLimit},
		{quotaPhrases, llm.CodeQuota},
	} {
		for _, p := range tier.phrases {
			if strings.Contains(text, p) {
				return tier.code
			}
		}
	}
	return ""
}
