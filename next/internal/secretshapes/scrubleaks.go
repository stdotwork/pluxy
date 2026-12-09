package secretshapes

import (
	"regexp"
	"slices"
	"strings"
)

type LeakClass struct {
	Name     string
	Near     func(text string, at [2]int) bool
	Examples []LeakExample
}

type LeakExample struct{ In, Secret string }

const labelWords = `(?:key|token|secret|password|passwd|pwd|passphrase|credentials?|auth|signature|sig)`

var (
	labelBefore  = regexp.MustCompile(`(?i)(^|[\s\S])(["']?[A-Za-z0-9_.-]*` + labelWords + `["']?\s*[:=]\s*["']?)$`)
	schemeBefore = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_])((?:bearer|basic|token|apikey)\s+)$`)
)

type scrubPass struct {
	re    *regexp.Regexp
	value int
}

var scrubPasses = []scrubPass{
	{regexp.MustCompile(`(//)([^\s/?#@:"'<>]*:[^\s/?#@"'<>]+)@`), 2},
	{regexp.MustCompile(`(?i)([?&#;](?:[A-Za-z0-9_.-]*(?:key|token|secret|password|passwd|pwd|auth|sig|signature|credential|code|session[_.-]?id))=)([^&\s#"'<>]+)`), 2},
	{regexp.MustCompile(`(?i)((?:^|[\s{,(;&?#\[])["']?(?:[A-Za-z0-9]+[_.-])*(?:password|passwd|pwd|passphrase|secret)["']?\s*[:=]\s*)([^"'\s][^\r\n,;"'}]*)`), 2},
	{regexp.MustCompile(`(?i)((?:^|[\s{,(;&?#\[])["']?((?:[A-Za-z0-9]+[_.-]|api|access|refresh|client|private|secret|session|auth|id)*(?:key|token|secret|password|passwd|pwd|credentials?|auth|signature|sig|session(?:[_.-]?id)?|device_code|authorization_code|code_verifier))["']?(\s+provided)?\s*([:=])\s*)` +
		`("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\[[^\]\r\n]*\][^\s"',;)}&#]*|(?:(?:bearer|basic|token|apikey)\s+)?[^\s"',;)\]}=][^\s"',;)\]}]*)`), 5},
	{regexp.MustCompile(`(?i)(\b(?:bearer|basic|token|apikey)\s+)(\[[^\]\s]*\][^\s"',;)}&#]*|[^\s"',;)\]}]+)`), 2},
}

const labelledPass, schemePass = 3, 4

type passMatch struct{ whole, value [2]int }

func passMatches(text string) [][]passMatch {
	masked := []byte(text)
	out := make([][]passMatch, len(scrubPasses))
	for pass, p := range scrubPasses {
		for _, m := range p.re.FindAllSubmatchIndex(masked, -1) {
			v := [2]int{m[2*p.value], m[2*p.value+1]}
			out[pass] = append(out[pass], passMatch{[2]int{m[0], m[1]}, v})
			if pass < labelledPass && v[1]-v[0] >= 2 {
				masked[v[0]], masked[v[1]-1] = '[', ']'
				for i := v[0] + 1; i < v[1]-1; i++ {
					masked[i] = 'x'
				}
			}
		}
	}
	return out
}

func redactedBefore(matches [][]passMatch, from, to, pass int) bool {
	for _, ms := range matches[:pass] {
		if slices.ContainsFunc(ms, func(m passMatch) bool { return m.value[0] >= from && m.value[0] < to }) {
			return true
		}
	}
	return false
}

func labelAt(text string, at [2]int) (pass, start int) {
	head := text[:at[0]]
	if m := labelBefore.FindStringSubmatchIndex(head); m != nil {
		return labelledPass, m[4]
	}
	if m := schemeBefore.FindStringSubmatchIndex(head); m != nil {
		return schemePass, m[2]
	}
	start = at[0]
	for start > 0 && !strings.ContainsRune(" \t\r\n\"'([{<>,;", rune(head[start-1])) {
		start--
	}
	return -1, start
}

func valueEnd(s string) int {
	if close := strings.IndexAny(s, "]\r\n"); strings.HasPrefix(s, "[") && close > 0 && s[close] == ']' {
		if i := strings.IndexAny(s[close+1:], " \t\r\n\"',;)}&#"); i >= 0 {
			return close + 1 + i
		}
		return len(s)
	}
	if i := strings.IndexAny(s, " \t\r\n\"',;)]}"); i >= 0 {
		return i
	}
	return len(s)
}

var ScrubLeaks = []LeakClass{
	{
		Name: "a label right after a character that does not start a word for scrub (a quote, >, =, :)",
		Near: func(text string, at [2]int) bool {
			m := labelBefore.FindStringSubmatchIndex(text[:at[0]])
			return m != nil && m[2] < m[3] && !strings.ContainsRune(" \t\n\r\f{,(;&?#[", rune(text[m[2]]))
		},
		Examples: []LeakExample{
			{`{"error":"token: Ab3Cd5Ef7Gh9Ij1K"}`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`{"detail":"api_key=Ab3Cd5Ef7Gh9Ij1K is invalid"}`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`<p>token: Ab3Cd5Ef7Gh9Ij1K</p>`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`level=error msg=api_key=Ab3Cd5Ef7Gh9Ij1K`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`:password="Ab3Cd5Ef7Gh9Ij1K"`, "Ab3Cd5Ef7Gh9Ij1K"},
		},
	},
	{
		Name: "a value that runs on, with nothing to end it, into text an earlier pass redacts (a URL's user info, a ?key= query value, a password line), so scrub keeps the whole value",
		Near: func(text string, at [2]int) bool {
			pass, _ := labelAt(text, at)
			return pass >= 0 && redactedBefore(passMatches(text), at[1], at[1]+valueEnd(text[at[1]:]), pass)
		},
		Examples: []LeakExample{
			{"api_key=Ab3Cd5Ef7Gh9Ij1K&password=Zx8Cd5Ef7Gh9Ij1K", "Ab3Cd5Ef7Gh9Ij1K"},
			{"api_key=Ab3Cd5Ef7Gh9Ij1K(password=Zx8Cd5Ef7Gh9Ij1K", "Ab3Cd5Ef7Gh9Ij1K"},
			{"Bearer Ab3Cd5Ef7Gh9Ij1K[https://gw-user:Zx8Cd5Ef7Gh9Ij1K@gw.example/v1", "Ab3Cd5Ef7Gh9Ij1K"},
			{"&token: Ab3Cd5Ef7Gh9Ij1K</p>!https://gw.example/v1?key=Zx8Cd5Ef7Gh9Ij1K&alt=sse", "Ab3Cd5Ef7Gh9Ij1K"},
		},
	},
	{
		Name: "an earlier value that runs over this secret's label and its boundary, and either ends before the secret or holds text an earlier pass redacts, so scrub keeps it",
		Near: func(text string, at [2]int) bool {
			_, start := labelAt(text, at)
			matches := passMatches(text)
			for pass := 1; pass < len(scrubPasses); pass++ {
				for _, m := range matches[pass] {
					if m.whole[0] < start-1 && m.whole[1] >= start && (m.whole[1] < at[1] || redactedBefore(matches, m.value[0], m.value[1], pass)) {
						return true
					}
				}
			}
			return false
		},
		Examples: []LeakExample{
			{`{"credential":{"client_secret":"Ab3Cd5Ef7Gh9Ij1K"}}`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`token: {"client_secret":"Ab3Cd5Ef7Gh9Ij1K"}`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`password=Zx8Cd5Ef7Gh9Ij1K {"client_secret":"Ab3Cd5Ef7Gh9Ij1K"}`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`password=Zx8Cd5Ef7Gh9Ij1K "api_key": "Ab3Cd5Ef7Gh9Ij1K"`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`pwd: Zx8Cd5Ef7Gh9Ij1K. "access_token":"Ab3Cd5Ef7Gh9Ij1K"`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`password=Zx8Cd5Ef7Gh9Ij1K 'token': 'Ab3Cd5Ef7Gh9Ij1K'`, "Ab3Cd5Ef7Gh9Ij1K"},
			{"Bearer Zx8Cd5Ef7Gh9Ij1K.=<p>Bearer Ab3Cd5Ef7Gh9Ij1K</p>", "Ab3Cd5Ef7Gh9Ij1K"},
			{"error: credential : \n\"access_token\":\"Ab3Cd5Ef7Gh9Ij1K\"", "Ab3Cd5Ef7Gh9Ij1K"},
			{`"credential: "<p>{"client_secret":"Ab3Cd5Ef7Gh9Ij1K"}</p>`, "Ab3Cd5Ef7Gh9Ij1K"},
			{"?api_key=Zx8Cd5Ef7Gh9Ij1K}%(pwd: Ab3Cd5Ef7Gh9Ij1K)", "Ab3Cd5Ef7Gh9Ij1K"},
			{`&api_key=Zx8Cd5Ef7Gh9Ij1K!<p>{"client_secret":"Ab3Cd5Ef7Gh9Ij1K"}</p>`, "Ab3Cd5Ef7Gh9Ij1K"},
			{";pwd: Zx8Cd5Ef7Gh9Ij1K. {'token': 'Ab3Cd5Ef7Gh9Ij1K'}", "Ab3Cd5Ef7Gh9Ij1K"},
			{"credential: ['x: \t{\"detail\":\"y\"}](token: Ab3Cd5Ef7Gh9Ij1K)", "Ab3Cd5Ef7Gh9Ij1K"},
			{`credential=['+{"detail":"y"}](^("access_token":"Ab3Cd5Ef7Gh9Ij1K")`, "Ab3Cd5Ef7Gh9Ij1K"},
			{`;api_key=Zx8Cd5Ef7Gh9Ij1K}x/</p><p>{"client_secret":"Ab3Cd5Ef7Gh9Ij1K"}</p>`, "Ab3Cd5Ef7Gh9Ij1K"},
		},
	},
}

func KnownScrubLeak(text string, at [2]int) bool {
	return slices.ContainsFunc(ScrubLeaks, func(c LeakClass) bool { return c.Near(text, at) })
}
