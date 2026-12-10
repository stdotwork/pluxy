package secretshapes

import (
	"bytes"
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

type ScrubPass struct{ Name, Pattern string }

var ScrubPasses = []ScrubPass{
	{"userinfo", `(//)[^\s/?#@:"'<>]*:[^\s/?#@"'<>]+@`},
	{"queryValue", `(?i)([?&#;](?:[A-Za-z0-9_.-]*(?:key|token|secret|password|passwd|pwd|auth|sig|signature|credential|code|session[_.-]?id))=)([^&\s#"'<>]+)`},
	{"cookieLine", `(?i)(\b(?:set-)?cookie\s*:\s*)[^\r\n]+`},
	{"authLine", `(?i)(\b(?:proxy-)?authorization["']?\s*[:=]\s*["']?)(?:(bearer|basic|token|apikey)\s+([^\s"']+)|([^\r\n]+))`},
	{"passLine", `(?i)((?:^|[\s{,(;&?#\[])["']?(?:[A-Za-z0-9]+[_.-])*(?:password|passwd|pwd|passphrase|secret)["']?\s*[:=]\s*)([^"'\s][^\r\n,;"'}]*)`},
	{"labelled", `(?i)((?:^|[\s{,(;&?#\[])["']?((?:[A-Za-z0-9]+[_.-]|api|access|refresh|client|private|secret|session|auth|id)*(?:key|token|secret|password|passwd|pwd|credentials?|auth|signature|sig|session(?:[_.-]?id)?|device_code|authorization_code|code_verifier))["']?(\s+provided)?\s*([:=])\s*)` +
		`("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\[[^\]\r\n]*\][^\s"',;)}&#]*|(?:(?:bearer|basic|token|apikey)\s+)?[^\s"',;)\]}=][^\s"',;)\]}]*)`},
	{"scheme", `(?i)(\b(?:bearer|basic|token|apikey)\s+)(\[[^\]\s]*\][^\s"',;)}&#]*|[^\s"',;)\]}]+)`},
	{"tokenShape", `\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*)?` +
		`|\b(?:sk|xai|rk)-[A-Za-z0-9_*.~+/=-]{6,}` +
		`|\bAIza[0-9A-Za-z_*-]{12,}` +
		`|\bya29\.[A-Za-z0-9_.~+/*-]{8,}` +
		`|\b1//[A-Za-z0-9_*-]{8,}` +
		`|\b(?:ghp|gho|ghu|ghs|ghr|github_pat)_[A-Za-z0-9_*]{8,}`},
	{"opaque", `[A-Za-z0-9+/=_-]{32,}`},
}

const ScrubNextParam = `;(?:[A-Za-z0-9_.-]+=|$)`

const labelWords = `(?:key|token|secret|password|passwd|pwd|passphrase|credentials?|auth|signature|sig)`

var (
	labelBefore  = regexp.MustCompile(`(?i)(^|[\s\S])(["']?[A-Za-z0-9_.-]*` + labelWords + `["']?\s*[:=]\s*["']?)$`)
	schemeBefore = regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9_])((?:bearer|basic|token|apikey)\s+)$`)
	nextParam    = regexp.MustCompile(ScrubNextParam)
	passRes      = compilePasses()
)

const (
	userinfoPass = iota
	queryPass
	cookiePass
	authPass
	passwordPass
	labelledPass
	schemePass
	modelledPasses
)

func compilePasses() []*regexp.Regexp {
	res := make([]*regexp.Regexp, modelledPasses)
	for i := range res {
		res[i] = regexp.MustCompile(ScrubPasses[i].Pattern)
	}
	return res
}

type passMatch struct {
	whole, value [2]int
	removes      bool
	mayRemove    bool
}

type scrubModel struct {
	masked  []byte
	removed [][2]int
	passes  [][]passMatch
}

func (s *scrubModel) isRemoved(v [2]int) bool {
	return slices.Contains(s.removed, v)
}

func (s *scrubModel) startsRemoved(at int) bool {
	return slices.ContainsFunc(s.removed, func(r [2]int) bool { return r[0] <= at && at < r[1] })
}

func (s *scrubModel) overlapsRemoved(v [2]int) bool {
	return slices.ContainsFunc(s.removed, func(r [2]int) bool { return r[0] < v[1] && v[0] < r[1] })
}

func (s *scrubModel) add(pass int, whole, value [2]int, removes bool) {
	s.passes[pass] = append(s.passes[pass], passMatch{whole, value, removes, removes})
	if removes {
		s.removed = append(s.removed, value)
	}
}

func (s *scrubModel) query(from, to int) {
	for _, m := range passRes[queryPass].FindAllSubmatchIndex(s.masked[from:to], -1) {
		whole, value := [2]int{from + m[0], from + m[1]}, [2]int{from + m[4], from + m[5]}
		if loc := nextParam.FindIndex(s.masked[value[0]:value[1]]); loc != nil {
			s.query(value[0]+loc[0], value[1])
			value[1] = value[0] + loc[0]
		}
		label := strings.ToLower(string(s.masked[from+m[2] : from+m[3]-1]))
		kept := value[0] == value[1] || s.isRemoved(value) || strings.HasSuffix(label, "code")
		s.add(queryPass, whole, value, !kept)
	}
}

func modelScrub(text string) *scrubModel {
	s := &scrubModel{masked: []byte(text), passes: make([][]passMatch, modelledPasses)}
	for pass, re := range passRes {
		start := len(s.removed)
		var found [][]int
		if pass == queryPass {
			s.query(0, len(text))
		} else {
			found = re.FindAllSubmatchIndex(s.masked, -1)
		}
		for _, m := range found {
			whole := [2]int{m[0], m[1]}
			switch pass {
			case userinfoPass:
				s.add(pass, whole, [2]int{m[3], m[1] - 1}, true)
			case cookiePass:
				s.add(pass, whole, [2]int{m[3], m[1]}, true)
			case authPass:
				value := [2]int{m[8], m[9]}
				if m[4] >= 0 {
					value = [2]int{m[6], m[7]}
				} else if q := s.masked[m[3]-1]; q == '"' || q == '\'' {
					if i := bytes.IndexByte(s.masked[value[0]:value[1]], q); i >= 0 {
						value[1] = value[0] + i
					}
				}
				s.add(pass, whole, value, !s.isRemoved(value))
			case passwordPass:
				value := [2]int{m[4], m[5]}
				s.add(pass, whole, value, !s.startsRemoved(value[0]))
			case labelledPass:
				value := [2]int{m[10], m[11]}
				s.add(pass, whole, value, false)
				s.passes[pass][len(s.passes[pass])-1].mayRemove = value[0] < value[1] && !s.overlapsRemoved(value)
			case schemePass:
				s.add(pass, whole, [2]int{m[4], m[5]}, false)
			}
		}
		for _, r := range s.removed[start:] {
			if r[1]-r[0] >= 2 {
				s.masked[r[0]], s.masked[r[1]-1] = '[', ']'
				for i := r[0] + 1; i < r[1]-1; i++ {
					s.masked[i] = 'x'
				}
			}
		}
	}
	return s
}

func (s *scrubModel) removedBefore(from, to, pass int) bool {
	for _, ms := range s.passes[:pass] {
		if slices.ContainsFunc(ms, func(m passMatch) bool { return m.mayRemove && m.value[0] >= from && m.value[0] < to }) {
			return true
		}
	}
	return false
}

func (s *scrubModel) covered(at [2]int) bool {
	for _, ms := range s.passes {
		if slices.ContainsFunc(ms, func(m passMatch) bool { return m.removes && m.value[0] <= at[0] && at[1] <= m.value[1] }) {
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
		Name: "a value that runs on, with nothing to end it, into text an earlier pass redacts (a URL's user info, a ?key= query value, a password line, or for a scheme a labelled value), so scrub keeps the whole value",
		Near: func(text string, at [2]int) bool {
			pass, _ := labelAt(text, at)
			return pass >= 0 && modelScrub(text).removedBefore(at[1], at[1]+valueEnd(text[at[1]:]), pass)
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
			s := modelScrub(text)
			for pass := range modelledPasses {
				for _, m := range s.passes[pass] {
					if m.whole[0] < start-1 && m.whole[1] >= start && (m.whole[1] < at[1] || s.removedBefore(m.value[0], m.value[1], pass)) {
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
	if modelScrub(text).covered(at) {
		return false
	}
	return slices.ContainsFunc(ScrubLeaks, func(c LeakClass) bool { return c.Near(text, at) })
}
