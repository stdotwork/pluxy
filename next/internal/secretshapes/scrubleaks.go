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
	valueStarts  = regexp.MustCompile(`(?i)[A-Za-z0-9_.-]*(` + labelWords + `)["']?\s*[:=]\s*|\b(?:bearer|basic|token|apikey)\s+`)
	passFamily   = regexp.MustCompile(`(?i)(?:password|passwd|pwd|passphrase|secret)$`)
	runsInto     = regexp.MustCompile(`(?i)` + labelWords + `|bearer|basic|//|@`)
)

type valueKind int

const (
	labelValue valueKind = iota
	passValue
	queryValue
	schemeValue
)

func labelKinds(text string, before int, label string) []valueKind {
	kinds := []valueKind{labelValue}
	if passFamily.MatchString(label) {
		kinds = append(kinds, passValue)
	}
	if before >= 0 && strings.ContainsRune("?&#;", rune(text[before])) {
		kinds = append(kinds, queryValue)
	}
	return kinds
}

func kindsAt(text string, at [2]int) (kinds []valueKind, start int) {
	head := text[:at[0]]
	if m := labelBefore.FindStringSubmatchIndex(head); m != nil {
		before := -1
		if m[2] < m[3] {
			before = m[2]
		}
		return labelKinds(head, before, strings.TrimRight(head[m[4]:], " \"':=\t\r\n")), m[4]
	}
	if m := schemeBefore.FindStringSubmatchIndex(head); m != nil {
		return []valueKind{schemeValue}, m[2]
	}
	start = at[0]
	for start > 0 && !strings.ContainsRune(" \t\r\n\"'([{<>,;", rune(head[start-1])) {
		start--
	}
	return nil, start
}

func valueEnd(kind valueKind, s string) int {
	stop := " \t\r\n\"',;)]}"
	if kind == labelValue || kind == schemeValue {
		if close := strings.IndexAny(s, "]\r\n"); strings.HasPrefix(s, "[") && close > 0 && s[close] == ']' {
			if i := strings.IndexAny(s[close+1:], " \t\r\n\"',;)}&#"); i >= 0 {
				return close + 1 + i
			}
			return len(s)
		}
	}
	switch kind {
	case passValue:
		stop = "\r\n,;\"'}"
	case queryValue:
		stop = "&#\"'<> \t\r\n"
	}
	if i := strings.IndexAny(s, stop); i >= 0 {
		return i
	}
	return len(s)
}

var ScrubLeaks = []LeakClass{
	{
		Name: "a label right after a character that does not start a word for scrub (a quote, >, =, :)",
		Near: func(text string, at [2]int) bool {
			m := labelBefore.FindStringSubmatchIndex(text[:at[0]])
			return m != nil && m[2] < m[3] && !strings.ContainsRune(" \t\n\r\f\v{,(;&?#[", rune(text[m[2]]))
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
		Name: "a value that runs on, with nothing to end it, into a later secret",
		Near: func(text string, at [2]int) bool {
			kinds, _ := kindsAt(text, at)
			tail := text[at[1]:]
			return slices.ContainsFunc(kinds, func(k valueKind) bool { return runsInto.MatchString(tail[:valueEnd(k, tail)]) })
		},
		Examples: []LeakExample{
			{"api_key=Ab3Cd5Ef7Gh9Ij1K&password=Zx8Cd5Ef7Gh9Ij1K", "Ab3Cd5Ef7Gh9Ij1K"},
			{"api_key=Ab3Cd5Ef7Gh9Ij1K(password=Zx8Cd5Ef7Gh9Ij1K", "Ab3Cd5Ef7Gh9Ij1K"},
			{"Bearer Ab3Cd5Ef7Gh9Ij1K[https://gw-user:Zx8Cd5Ef7Gh9Ij1K@gw.example/v1", "Ab3Cd5Ef7Gh9Ij1K"},
			{"&token: Ab3Cd5Ef7Gh9Ij1K</p>!https://gw.example/v1?key=Zx8Cd5Ef7Gh9Ij1K&alt=sse", "Ab3Cd5Ef7Gh9Ij1K"},
		},
	},
	{
		Name: "an earlier value that runs over this secret's label (a JSON object, a password's line, a quoted value, a newline after the label)",
		Near: func(text string, at [2]int) bool {
			_, start := kindsAt(text, at)
			prior := text[:start]
			for _, m := range valueStarts.FindAllStringSubmatchIndex(prior, -1) {
				kinds := []valueKind{schemeValue}
				if m[2] >= 0 {
					kinds = labelKinds(prior, m[0]-1, prior[m[2]:m[3]])
				}
				seg := prior[m[1]:]
				if seg != "" && strings.ContainsRune(`"'`, rune(seg[0])) {
					if !strings.ContainsRune(seg[1:], rune(seg[0])) {
						return true
					}
					continue
				}
				if slices.ContainsFunc(kinds, func(k valueKind) bool { return valueEnd(k, seg) == len(seg) }) {
					return true
				}
				if slices.Contains(kinds, queryValue) && !strings.ContainsAny(seg[valueEnd(queryValue, seg):], " \t\r\n\"',;)}&#") {
					return true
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
