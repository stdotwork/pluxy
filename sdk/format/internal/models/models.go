package models

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Caps struct {
	Claude                   bool
	CodeExecution            bool
	WebSearch                bool
	StructuredOutput         bool
	RefusesPrefill           bool
	MidSystem                bool
	CandidateCount           bool
	SearchWithCode           bool
	CombinesStructuredOutput bool
	CombinesFunctionTools    bool
}

var (
	claudeModel       = regexp.MustCompile(`^claude-[a-z]+-(\d+)(?:-(\d{1,2})(?:$|-)|-\d{8}(?:$|-)|-\D|$)`)
	oldClaudeModel    = regexp.MustCompile(`^claude-(\d+)(?:-(\d))?-[a-z]+(?:$|-)`)
	claudeFamily      = regexp.MustCompile(`^claude-([a-z]+)-\d`)
	claudeUnversioned = regexp.MustCompile(`^claude(?:-[a-z]+)+$`)
	bedrockPrefixes   = []string{"global.anthropic.", "apac.anthropic.", "us.anthropic.", "eu.anthropic.", "anthropic."}
)

func ClaudeName(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, p := range bedrockPrefixes {
		if rest, ok := strings.CutPrefix(m, p); ok {
			m = rest
			break
		}
	}
	m, _, _ = strings.Cut(m, "@")
	m, _, _ = strings.Cut(m, "[")
	return m
}

func ParseClaudeVersion(model string) (major, minor int, ok bool) {
	return parseClaudeVersionName(ClaudeName(model))
}

func parseClaudeVersionName(name string) (major, minor int, ok bool) {
	m := claudeModel.FindStringSubmatch(name)
	if m == nil {
		m = oldClaudeModel.FindStringSubmatch(name)
	}
	if m == nil {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	if m[2] != "" {
		minor, _ = strconv.Atoi(m[2])
	}
	return major, minor, true
}

func ClaudeVersion(model string) (major, minor int, ok bool) {
	major, minor, ok = ParseClaudeVersion(model)
	return major, minor, ok && (major > 3 || (major == 3 && minor >= 7))
}

func ClaudeMythosPreview(model string) bool {
	return mythosPreviewName(ClaudeName(model))
}

func mythosPreviewName(name string) bool {
	return name == "claude-mythos-preview" || strings.HasPrefix(name, "claude-mythos-preview-")
}

func ClaudeUnversioned(model string) bool {
	name := ClaudeName(model)
	return claudeUnversioned.MatchString(name) && !strings.HasPrefix(name, "claude-instant") && !mythosPreviewName(name)
}

func ClaudeFamily(model string) string {
	return claudeFamilyOf(ClaudeName(model))
}

func claudeFamilyOf(name string) string {
	if f := claudeFamily.FindStringSubmatch(name); f != nil {
		return f[1]
	}
	return ""
}

func Claude(model string) Caps {
	name := ClaudeName(model)
	isClaude := strings.HasPrefix(name, "claude-")
	mythosPreview := mythosPreviewName(name)
	major, minor, ok := parseClaudeVersionName(name)
	from := func(ma, mi int) bool { return major > ma || (major == ma && minor >= mi) }

	midSystem := false
	if ok {
		switch claudeFamilyOf(name) {
		case "":
		case "opus":
			midSystem = from(4, 8)
		case "fable", "mythos":
			midSystem = from(5, 0)
		default:
			midSystem = from(5, 5)
		}
	}

	ge45 := ok && from(4, 5)
	return Caps{
		Claude:           isClaude,
		CodeExecution:    mythosPreview || ge45,
		WebSearch:        mythosPreview || ge45,
		StructuredOutput: !ok || from(4, 5),
		RefusesPrefill:   isClaude && (!ok || from(4, 6)),
		MidSystem:        midSystem,
	}
}

type version struct{ major, minor int }

func (v version) from(major, minor int) bool {
	return v.major > major || v.major == major && v.minor >= minor
}

var (
	geminiVersion = regexp.MustCompile(`^gemini-(?:live-)?(\d+)(?:\.(\d+))?(?:-|$)`)
	gptVersion    = regexp.MustCompile(`^gpt-(\d+)(?:\.(\d+))?(?:-|$)`)
)

func versionIn(re *regexp.Regexp, model string) (version, bool) {
	m := re.FindStringSubmatch(model)
	if m == nil {
		return version{}, false
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	return version{major, minor}, true
}

func hasAny(m string, marks ...string) bool {
	return slices.ContainsFunc(marks, func(mark string) bool { return strings.Contains(m, mark) })
}

func GeminiName(model string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(model)), "models/")
}

func GeminiChat(model string) bool {
	m := GeminiName(model)
	return strings.HasPrefix(m, "gemini-") &&
		!hasAny(m, "embedding", "-tts", "-image", "-live", "-native-audio", "-transcribe", "-nano-banana", "-omni")
}

func geminiSince(m string, major, minor int) bool {
	v, versioned := versionIn(geminiVersion, m)
	return !versioned || v.from(major, minor)
}

var geminiCandidateCountModels = []string{
	"gemini-2.5-pro",
	"gemini-2.5-flash",
	"gemini-2.5-flash-lite",
	"gemini-2.0-flash",
	"gemini-2.0-flash-lite",
	"gemini-1.5-pro",
	"gemini-1.5-flash",
}

func matchesFamily(m string, families ...string) bool {
	return slices.ContainsFunc(families, func(family string) bool { return m == family || strings.HasPrefix(m, family+"-") })
}

func geminiWebSearch(m string) bool {
	switch {
	case matchesFamily(m, "gemini-3.1-flash-image", "gemini-3-pro-image", "gemini-nano-banana-2.1", "gemini-3.8-live", "gemini-live-2.5-flash-native-audio"):
		return true
	case matchesFamily(m, "gemini-2.0-flash-lite", "gemini-3.1-flash-lite-image", "gemini-3-pro", "gemini-robotics-er-1.6"):
		return false
	}
	return GeminiChat(m) && geminiSince(m, 2, 0)
}

func geminiCodeExecution(m string) bool {
	if matchesFamily(m, "gemini-2.0-flash-lite", "gemini-3.5-flash", "gemini-3.7-flash", "gemini-robotics-er-2") && !matchesFamily(m, "gemini-3.5-flash-lite") {
		return false
	}
	return GeminiChat(m) && geminiSince(m, 2, 0)
}

func geminiCandidateCount(m string) bool {
	return GeminiChat(m) && !strings.Contains(m, "-computer-use") && matchesFamily(m, geminiCandidateCountModels...)
}

func geminiThreeOrLater(m string) bool {
	return strings.HasPrefix(m, "gemini-") && geminiSince(m, 3, 0) && !matchesFamily(m, "gemini-nano-banana-2.1", "gemini-robotics-er-1.6", "gemini-robotics-er-2")
}

func Gemini(model string) Caps {
	m := GeminiName(model)
	return Caps{
		WebSearch:                geminiWebSearch(m),
		SearchWithCode:           !strings.HasPrefix(m, "gemini-2.0-"),
		CombinesStructuredOutput: geminiThreeOrLater(m),
		CombinesFunctionTools:    geminiThreeOrLater(m),
		CodeExecution:            geminiCodeExecution(m),
		CandidateCount:           geminiCandidateCount(m),
	}
}

var openaiCandidateModels = map[string]struct{}{
	"gpt-3.5-turbo":       {},
	"gpt-3.5-turbo-16k":   {},
	"gpt-4":               {},
	"gpt-4-32k":           {},
	"gpt-4-turbo":         {},
	"gpt-4-turbo-preview": {},
	"gpt-4o":              {},
	"gpt-4o-mini":         {},
	"gpt-4.1":             {},
	"gpt-4.1-mini":        {},
	"gpt-4.1-nano":        {},
	"chatgpt-4o-latest":   {},
}

var openaiCodeInterpreterModels = map[string]struct{}{
	"chat-latest":              {},
	"gpt-4.1":                  {},
	"gpt-4.1-mini":             {},
	"gpt-4.1-nano":             {},
	"gpt-4o":                   {},
	"gpt-4o-mini":              {},
	"gpt-5":                    {},
	"gpt-5-chat-latest":        {},
	"gpt-5-mini":               {},
	"gpt-5-nano":               {},
	"gpt-5.1":                  {},
	"gpt-5.1-chat-latest":      {},
	"gpt-5.2":                  {},
	"gpt-5.2-chat-latest":      {},
	"gpt-5.3-chat-latest":      {},
	"gpt-5.4":                  {},
	"gpt-5.4-mini":             {},
	"gpt-5.4-nano":             {},
	"gpt-5.5":                  {},
	"gpt-5.5-pro":              {},
	"gpt-5.6-cyber":            {},
	"gpt-5.6-luna":             {},
	"gpt-5.6-sol":              {},
	"gpt-5.6-terra":            {},
	"gpt-6-astra":              {},
	"gpt-6-cyber":              {},
	"gpt-6-luna":               {},
	"gpt-6-sol":                {},
	"gpt-6.1-sol":              {},
	"gpt-6.1-terra":            {},
	"gpt-daybreak-blue-latest": {},
	"gpt-daybreak-red-latest":  {},
	"gpt-oss-120b":             {},
	"gpt-oss-20b":              {},
	"o3":                       {},
	"o3-deep-research":         {},
	"o3-mini":                  {},
	"o4-mini":                  {},
	"o4-mini-deep-research":    {},
}

func stripDateSuffix(m string) (string, bool) {
	if len(m) <= 11 || m[len(m)-11] != '-' || m[len(m)-6] != '-' || m[len(m)-3] != '-' {
		return "", false
	}
	for _, i := range []int{10, 9, 8, 7, 5, 4, 2, 1} {
		c := m[len(m)-i]
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return m[:len(m)-11], true
}

func inOpenAISet(m string, set map[string]struct{}) bool {
	if _, ok := set[m]; ok {
		return true
	}
	if base, ok := stripDateSuffix(m); ok {
		_, ok = set[base]
		return ok
	}
	return false
}

func openaiCodeInterpreter(m string) bool {
	if inOpenAISet(m, openaiCodeInterpreterModels) {
		return true
	}
	v, ok := versionIn(gptVersion, m)
	return ok && v.from(6, 2) &&
		!hasAny(m, "-codex", "-image", "-audio", "-realtime", "-live", "-transcribe", "-tts", "-search-api", "-search-preview")
}

func OpenAI(model string) Caps {
	m := strings.ToLower(strings.TrimSpace(model))
	return Caps{
		CodeExecution:  openaiCodeInterpreter(m),
		CandidateCount: inOpenAISet(m, openaiCandidateModels),
		WebSearch:      strings.Contains(m, "-search-api") || strings.Contains(m, "-search-preview"),
	}
}
