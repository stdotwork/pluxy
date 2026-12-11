package llm

import (
	"fmt"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Bounds on upstream rate-limit headers carried over the extension protocol (minor versions 34, 50 and 60).
const (
	MaxRateLimitHeaders     = 32
	MaxRateLimitHeaderValue = 256
)

var (
	// Anthropic Messages: https://platform.claude.com/docs/en/api/rate-limits
	// and https://platform.claude.com/docs/en/build-with-claude/fast-mode.
	anthropicPerMinuteRateLimitHeaders = []string{
		"anthropic-ratelimit-requests-limit",
		"anthropic-ratelimit-requests-remaining",
		"anthropic-ratelimit-requests-reset",
		"anthropic-ratelimit-tokens-limit",
		"anthropic-ratelimit-tokens-remaining",
		"anthropic-ratelimit-tokens-reset",
		"anthropic-ratelimit-input-tokens-limit",
		"anthropic-ratelimit-input-tokens-remaining",
		"anthropic-ratelimit-input-tokens-reset",
		"anthropic-ratelimit-output-tokens-limit",
		"anthropic-ratelimit-output-tokens-remaining",
		"anthropic-ratelimit-output-tokens-reset",
		"anthropic-priority-input-tokens-limit",
		"anthropic-priority-input-tokens-remaining",
		"anthropic-priority-input-tokens-reset",
		"anthropic-priority-output-tokens-limit",
		"anthropic-priority-output-tokens-remaining",
		"anthropic-priority-output-tokens-reset",
		"anthropic-fast-input-tokens-limit",
		"anthropic-fast-input-tokens-remaining",
		"anthropic-fast-input-tokens-reset",
		"anthropic-fast-output-tokens-limit",
		"anthropic-fast-output-tokens-remaining",
		"anthropic-fast-output-tokens-reset",
	}
	anthropicRateLimitHeaders = slices.Concat(anthropicUnifiedRateLimitHeaders, anthropicPerMinuteRateLimitHeaders)

	// OpenAI Chat Completions and Responses: https://developers.openai.com/api/docs/guides/rate-limits
	// plus OpenRouter 429 rate-limit headers: https://openrouter.ai/docs/api_reference/limits.
	openaiRateLimitHeaders = []string{
		"x-ratelimit-limit-requests",
		"x-ratelimit-limit-tokens",
		"x-ratelimit-remaining-requests",
		"x-ratelimit-remaining-tokens",
		"x-ratelimit-reset-requests",
		"x-ratelimit-reset-tokens",
		"x-ratelimit-limit-project-tokens",
		"x-ratelimit-remaining-project-tokens",
		"x-ratelimit-reset-project-tokens",
		"x-ratelimit-limit",
		"x-ratelimit-remaining",
		"x-ratelimit-reset",
	}

	// Codex usage limits as the official Codex CLI reads them from a Responses reply:
	// https://github.com/openai/codex/blob/main/codex-rs/codex-api/src/rate_limits.rs.
	codexRateLimitHeaders = []string{
		"x-codex-primary-used-percent",
		"x-codex-primary-window-minutes",
		"x-codex-primary-reset-at",
		"x-codex-secondary-used-percent",
		"x-codex-secondary-window-minutes",
		"x-codex-secondary-reset-at",
		"x-codex-credits-has-credits",
		"x-codex-credits-unlimited",
		"x-codex-credits-balance",
		"x-codex-rate-limit-reached-type",
	}

	anthropicRateLimitSet = headerSet(anthropicRateLimitHeaders)
	anthropicUnifiedSet   = headerSet(anthropicUnifiedRateLimitHeaders)
	openaiRateLimitSet    = headerSet(openaiRateLimitHeaders)
	codexRateLimitSet     = headerSet(codexRateLimitHeaders)
	allRateLimitSet       = headerSet(slices.Concat(anthropicRateLimitHeaders, openaiRateLimitHeaders, codexRateLimitHeaders))
)

const (
	anthropicUnifiedPrefix = "anthropic-ratelimit-unified-"
	unifiedReset           = "-reset"
	unifiedUtilization     = "-utilization"
	unifiedThreshold       = "-surpassed-threshold"
)

var (
	anthropicUnifiedRateLimitHeaders = unifiedRateLimitHeaders()
	unifiedFraction                  = regexp.MustCompile(`^[0-9]{1,4}(?:\.[0-9]{1,10})?$`)
	unifiedWord                      = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// https://code.claude.com/docs/en/llm-gateway-protocol.md#response-headers
func unifiedRateLimitHeaders() []string {
	names := []string{"status", "reset", "representative-claim", "fallback"}
	for _, window := range []string{"5h", "7d", "7d_oi"} {
		for _, field := range []string{"status", "reset", "utilization", "surpassed-threshold"} {
			names = append(names, window+"-"+field)
		}
	}
	for _, field := range []string{"status", "reset", "utilization", "surpassed-threshold", "disabled-reason", "in-use"} {
		names = append(names, "overage-"+field)
	}
	for i, n := range names {
		names[i] = anthropicUnifiedPrefix + n
	}
	return names
}

// AnthropicUnifiedRateLimitHeaderName reports whether name (ASCII case-insensitive, surrounding
// spaces ignored) is one of the Anthropic plan-limit headers that protocol minor version 60 adds
// to an anthropic.messages reply.
func AnthropicUnifiedRateLimitHeaderName(name string) bool {
	n, ok := asciiLower(strings.TrimSpace(name))
	return ok && anthropicUnifiedSet[n]
}

// WithoutRateLimitHeaders returns h without the headers whose name drop accepts: h itself when
// none match, nil when none remain.
func WithoutRateLimitHeaders(h map[string]string, drop func(string) bool) map[string]string {
	found := false
	for k := range h {
		if drop(k) {
			found = true
			break
		}
	}
	if !found {
		return h
	}
	var out map[string]string
	for k, v := range h {
		if drop(k) {
			continue
		}
		if out == nil {
			out = make(map[string]string, len(h))
		}
		out[k] = v
	}
	return out
}

func validUnifiedRateLimitValue(name, v string) bool {
	switch {
	case strings.HasSuffix(name, unifiedReset):
		if RateLimitInteger(v) {
			return true
		}
		_, err := time.Parse(time.RFC3339, v)
		return len(v) <= maxRateLimitShapedValue && err == nil
	case strings.HasSuffix(name, unifiedUtilization), strings.HasSuffix(name, unifiedThreshold):
		return unifiedFraction.MatchString(v)
	default:
		return unifiedWord.MatchString(v)
	}
}

const (
	maxCodexHeaderName  = 96
	maxCodexFamilyParts = 8
	codexUsedPercent    = "-used-percent"
	codexWindowMinutes  = "-window-minutes"
	codexResetAt        = "-reset-at"
	codexHasCredits     = "x-codex-credits-has-credits"
	codexUnlimited      = "x-codex-credits-unlimited"
	codexCreditsBalance = "x-codex-credits-balance"
	codexReachedType    = "x-codex-rate-limit-reached-type"
)

var (
	codexWindowHeader = regexp.MustCompile(fmt.Sprintf(`^x-codex((?:-[a-z0-9]+){0,%d})-(?:primary|secondary)(?:%s|%s|%s)$`,
		maxCodexFamilyParts, codexUsedPercent, codexWindowMinutes, codexResetAt))
	codexPercent = regexp.MustCompile(`^[0-9]{1,4}(?:\.[0-9]{1,4})?$`)
	codexBalance = regexp.MustCompile(`^[0-9]{1,10}(?:\.[0-9]{1,4})?$`)

	codexReachedTypes = []string{
		"rate_limit_reached",
		"workspace_owner_credits_depleted",
		"workspace_member_credits_depleted",
		"workspace_owner_usage_limit_reached",
		"workspace_member_usage_limit_reached",
	}
)

func codexRateLimitHeader(name string) bool {
	return codexRateLimitSet[name] || len(name) <= maxCodexHeaderName && codexWindowHeader.MatchString(name)
}

// CodexRateLimitHeaderName reports whether name (ASCII case-insensitive, surrounding spaces
// ignored) is one of the Codex usage-limit headers that protocol minor version 50 adds to an
// openai.responses reply.
func CodexRateLimitHeaderName(name string) bool {
	n, ok := asciiLower(strings.TrimSpace(name))
	return ok && codexRateLimitHeader(n)
}

// CodexRateLimitFamily returns name ASCII-lower-cased with surrounding spaces removed, and the
// bounds of its limit family part, such as "bengalfox" in x-codex-bengalfox-primary-used-percent:
// the one part of a Codex usage-limit header name that is not a fixed word. start equals end for
// the default family, for the fixed names and for any other name.
func CodexRateLimitFamily(name string) (lower string, start, end int) {
	n, ok := asciiLower(strings.TrimSpace(name))
	if !ok || len(n) > maxCodexHeaderName {
		return n, 0, 0
	}
	m := codexWindowHeader.FindStringSubmatchIndex(n)
	if m == nil || m[2] == m[3] {
		return n, 0, 0
	}
	return n, m[2] + 1, m[3]
}

func asciiLower(s string) (string, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return "", false
		}
	}
	return strings.ToLower(s), true
}

func validCodexRateLimitValue(name, v string) bool {
	switch {
	case name == codexHasCredits || name == codexUnlimited:
		b, ok := asciiLower(v)
		return ok && (b == "0" || b == "1" || b == "true" || b == "false")
	case name == codexCreditsBalance:
		return codexBalance.MatchString(v)
	case name == codexReachedType:
		return slices.Contains(codexReachedTypes, v)
	case strings.HasSuffix(name, codexUsedPercent):
		return codexPercent.MatchString(v)
	default:
		_, err := strconv.ParseInt(v, 10, 64)
		return RateLimitInteger(v) && err == nil
	}
}

func validRateLimitHeader(name, v string) bool {
	switch {
	case codexRateLimitHeader(name):
		return validCodexRateLimitValue(name, v)
	case anthropicUnifiedSet[name]:
		return validUnifiedRateLimitValue(name, v)
	}
	return ValidRateLimitHeaderValue(v)
}

func headerSet(names []string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}

// AllowedRateLimitHeader reports whether name (case-insensitive) is a documented rate-limit
// response header for format. Formats whose vendor documents no rate-limit headers (such as
// Gemini GenerateContent) return false for every header. OpenAI Responses also allows the Codex
// usage-limit headers: the fixed x-codex- names and every limit family's window headers, such as
// x-codex-bengalfox-primary-used-percent.
func AllowedRateLimitHeader(format, name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	switch format {
	case FormatAnthropicMessages:
		return anthropicRateLimitSet[n]
	case FormatOpenAIChat:
		return openaiRateLimitSet[n]
	case FormatOpenAIResponses:
		if openaiRateLimitSet[n] {
			return true
		}
		ascii, ok := asciiLower(strings.TrimSpace(name))
		return ok && codexRateLimitHeader(ascii)
	default:
		return false
	}
}

const maxRateLimitShapedValue = 40

var rateLimitDuration = regexp.MustCompile(`^(?:[0-9]+h)?(?:[0-9]+m)?(?:[0-9]+(?:\.[0-9]+)?s)?$|^[0-9]+(?:\.[0-9]+)?(?:ms|us|[\x{b5}\x{3bc}]s|ns)$`)

var rateLimitPlainDuration = regexp.MustCompile(`^(?:[0-9]{1,4}h)?(?:[0-9]{1,4}m)?(?:[0-9]{1,4}(?:\.[0-9]{1,3})?s)?$|^[0-9]{1,4}(?:\.[0-9]{1,3})?(?:ms|us|[\x{b5}\x{3bc}]s|ns)$`)

// ValidRateLimitHeaderValue reports whether v is a value a vendor documents for a rate-limit
// header, and nothing else: a non-negative integer (a limit, a count left, or OpenRouter's reset
// in milliseconds since the Unix epoch), exactly "-1" (which OpenAI and Azure OpenAI send for a
// limit that does not apply), an RFC 3339 time (Anthropic's resets), or a duration such as "1s",
// "6m0s" or "17ms" (OpenAI's resets). Any other text, such as a token or a piece of a key, is not
// one, and a caller drops it. A number cannot be told from a numeric ID, so an all-digit ID is
// one.
//
//   - Anthropic: https://platform.claude.com/docs/en/api/rate-limits ("provided in RFC 3339 format")
//   - OpenAI: https://developers.openai.com/api/docs/guides/rate-limits (limits and counts as
//     integers, resets as "1s", "6m0s")
//   - OpenRouter: https://openrouter.ai/docs/api_reference/limits ("X-RateLimit-Reset ... in
//     milliseconds since the Unix epoch")
func ValidRateLimitHeaderValue(v string) bool {
	if len(v) == 0 || len(v) > MaxRateLimitHeaderValue {
		return false
	}
	if RateLimitInteger(v) || v == "-1" {
		return true
	}
	if len(v) > maxRateLimitShapedValue {
		return false
	}
	if rateLimitDuration.MatchString(v) {
		return true
	}
	_, err := time.Parse(time.RFC3339, v)
	return err == nil
}

// PlainRateLimitValue reports whether v is a value whose characters are too few and too fixed to
// hold a piece of a key: an RFC 3339 time with no fractional seconds ("2026-11-22T08:00:00Z"), or
// a duration whose every number has at most 4 digits, with one fraction of at most 3 digits on the
// seconds or on a sub-second unit ("6m0s", "1h2m3.5s", "17ms"). A longer number or a fraction is
// not plain: a key's digits could be in it.
func PlainRateLimitValue(v string) bool {
	if len(v) == 0 || len(v) > maxRateLimitShapedValue {
		return false
	}
	if rateLimitPlainDuration.MatchString(v) {
		return true
	}
	if strings.Contains(v, ".") {
		return false
	}
	_, err := time.Parse(time.RFC3339, v)
	return err == nil
}

func RateLimitInteger(v string) bool {
	if len(v) == 0 || len(v) > 20 {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	return true
}

// ExtractRateLimitHeaders reads the documented rate-limit headers for format from h, returning
// a lower-case map of valid trimmed values, or nil when none are present. It keeps at most
// MaxRateLimitHeaders: the fixed names first, then other Codex limit families' window headers in
// name order.
func ExtractRateLimitHeaders(format string, h http.Header) map[string]string {
	if len(h) == 0 {
		return nil
	}
	var names []string
	switch format {
	case FormatAnthropicMessages:
		names = anthropicRateLimitHeaders
	case FormatOpenAIChat:
		names = openaiRateLimitHeaders
	case FormatOpenAIResponses:
		names = slices.Concat(openaiRateLimitHeaders, codexRateLimitHeaders, codexFamilyHeaders(h))
	default:
		return nil
	}
	var out map[string]string
	for _, name := range names {
		if len(out) == MaxRateLimitHeaders {
			break
		}
		v := strings.TrimSpace(h.Get(name))
		if !validRateLimitHeader(name, v) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[name] = v
	}
	return out
}

func fixedRateLimitHeader(name string) bool {
	return allRateLimitSet[strings.ToLower(strings.TrimSpace(name))]
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	default:
		return -1
	}
}

func codexFamilyHeaders(h http.Header) []string {
	var names []string
	for k := range h {
		n, ok := asciiLower(k)
		if ok && !codexRateLimitSet[n] && codexRateLimitHeader(n) {
			names = append(names, n)
		}
	}
	slices.Sort(names)
	return names
}

// FilterRateLimitHeaders returns only the entries of headers that are documented rate-limit
// headers for format with valid trimmed values, keyed by lower-case name: at most
// MaxRateLimitHeaders of them: the fixed names first, then other Codex limit families' window
// headers, each in name order. Returns nil when none remain.
func FilterRateLimitHeaders(format string, headers map[string]string) map[string]string {
	if len(headers) == 0 {
		return nil
	}
	var out map[string]string
	keys := slices.Sorted(maps.Keys(headers))
	slices.SortStableFunc(keys, func(a, b string) int {
		if c := compareBool(!AnthropicUnifiedRateLimitHeaderName(a), !AnthropicUnifiedRateLimitHeaderName(b)); c != 0 {
			return c
		}
		return compareBool(!fixedRateLimitHeader(a), !fixedRateLimitHeader(b))
	})
	for _, k := range keys {
		if len(out) == MaxRateLimitHeaders {
			break
		}
		if !AllowedRateLimitHeader(format, k) {
			continue
		}
		n := strings.ToLower(strings.TrimSpace(k))
		v := strings.TrimSpace(headers[k])
		if !validRateLimitHeader(n, v) {
			continue
		}
		if out == nil {
			out = make(map[string]string)
		}
		out[n] = v
	}
	return out
}

// ValidRateLimitHeaders checks that headers satisfies the protocol 0.34, 0.50 and 0.60 invariants: at
// most MaxRateLimitHeaders entries, every key is lower-case and in the explicit documented
// allowlist or a Codex limit family's window header, and every value has the shape documented for
// its name: ValidRateLimitHeaderValue for the OpenAI and Anthropic names, and the Codex CLI's
// number, boolean or enum shapes for the x-codex- names.
func ValidRateLimitHeaders(headers map[string]string) error {
	if len(headers) > MaxRateLimitHeaders {
		return fmt.Errorf("too many rate-limit headers: %d (max %d)", len(headers), MaxRateLimitHeaders)
	}
	for k, v := range headers {
		ascii, ok := asciiLower(k)
		if !ok || k != ascii || !allRateLimitSet[k] && !codexRateLimitHeader(k) {
			return fmt.Errorf("header %q is not an allowed lower-case rate-limit header", k)
		}
		if !validRateLimitHeader(k, v) {
			return fmt.Errorf("header %q has invalid value", k)
		}
	}
	return nil
}
