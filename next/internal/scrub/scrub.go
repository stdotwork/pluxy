package scrub

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const Redacted = protocol.Redacted

var (
	tokenShape = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{4,}\.[A-Za-z0-9_-]{4,}(?:\.[A-Za-z0-9_-]*)?` +
		`|\b(?:sk|xai|rk)-[A-Za-z0-9_*.~+/=-]{6,}` +
		`|\bAIza[0-9A-Za-z_*-]{12,}` +
		`|\bya29\.[A-Za-z0-9_.~+/*-]{8,}` +
		`|\b1//[A-Za-z0-9_*-]{8,}` +
		`|\b(?:ghp|gho|ghu|ghs|ghr|github_pat)_[A-Za-z0-9_*]{8,}`)
	opaque     = regexp.MustCompile(`[A-Za-z0-9+/=_-]{32,}`)
	userinfo   = regexp.MustCompile(`(//)[^\s/?#@:"'<>]*:[^\s/?#@"'<>]+@`)
	queryValue = regexp.MustCompile(`(?i)([?&](?:[A-Za-z0-9_.-]*(?:key|token|secret|password|passwd|pwd|auth|sig|signature|credential|code))=)[^&\s#"'<>]+`)
	cookieLine = regexp.MustCompile(`(?i)(\b(?:set-)?cookie\s*:\s*)[^\r\n]+`)
	scheme     = regexp.MustCompile(`(?i)(\b(?:bearer|basic|token|apikey)\s+)([^\s"',;)\]}]+)`)
	authLine   = regexp.MustCompile(`(?i)(\b(?:proxy-)?authorization["']?\s*[:=]\s*["']?)(?:(bearer|basic|token|apikey)\s+([^\s"']+)|([^\r\n]+))`)
	passLine   = regexp.MustCompile(`(?i)((?:^|[\s{,(;&?\[])["']?(?:[A-Za-z0-9]+[_.-])*(?:password|passwd|pwd|passphrase|secret)["']?\s*[:=]\s*)([^"'\s\[][^\r\n,;"'}]*)`)
	labelled   = regexp.MustCompile(`(?i)((?:^|[\s{,(;&?\[])["']?((?:[A-Za-z0-9]+[_.-]|api|access|refresh|client|private|secret|session|auth|id)*(?:key|token|secret|password|passwd|pwd|credentials?|auth|signature|sig|session(?:id)?))["']?(\s+provided)?\s*([:=])\s*)` +
		`("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|(?:(?:bearer|basic|token|apikey)\s+)?[^\s"',;)\]}=][^\s"',;)\]}]*)`)
)

var alwaysSecret = []string{"password", "passwd", "pwd", "secret", "authorization", "cookie"}

func Text(s string) string {
	if s == "" {
		return s
	}
	s = userinfo.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = queryValue.ReplaceAllString(s, "${1}"+Redacted)
	s = cookieLine.ReplaceAllString(s, "${1}"+Redacted)
	s = authLine.ReplaceAllStringFunc(s, authValue)
	s = passLine.ReplaceAllString(s, "${1}"+Redacted)
	s = labelled.ReplaceAllStringFunc(s, labelledValue)
	s = scheme.ReplaceAllStringFunc(s, schemeValue)
	s = tokenShape.ReplaceAllString(s, Redacted)
	return opaque.ReplaceAllStringFunc(s, opaqueValue)
}

func Error(e *llm.Error) *llm.Error {
	if e == nil {
		return nil
	}
	c := *e
	c.Message, c.ProviderCode = Text(c.Message), Text(c.ProviderCode)
	c.Raw = JSON(c.Raw)
	return &c
}

func JSON(b json.RawMessage) json.RawMessage {
	if len(b) == 0 {
		return b
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	if dec.Decode(&v) != nil || dec.More() {
		return json.RawMessage(Text(string(b)))
	}
	changed := false
	v = walk(v, &changed)
	if !changed {
		return b
	}
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if enc.Encode(v) != nil {
		return json.RawMessage(`"` + Redacted + `"`)
	}
	return bytes.TrimRight(out.Bytes(), "\n")
}

func walk(v any, changed *bool) any {
	switch x := v.(type) {
	case string:
		if t := Text(x); t != x {
			*changed = true
			return t
		}
	case map[string]any:
		for k, e := range x {
			if str, ok := e.(string); ok && secretField(k, str) {
				x[k], *changed = Redacted, true
				continue
			}
			x[k] = walk(e, changed)
		}
	case []any:
		for i, e := range x {
			x[i] = walk(e, changed)
		}
	}
	return v
}

func secretField(name, value string) bool {
	if value == "" || value[0] == '[' || !protocol.SecretFieldName(name) {
		return false
	}
	return always(strings.ToLower(name)) || looksSecret(value)
}

func opaqueValue(run string) string {
	for _, part := range strings.FieldsFunc(run, func(r rune) bool { return strings.ContainsRune("/+=_-", r) }) {
		if len(part) >= 20 && mixed(part) {
			return Redacted
		}
	}
	return run
}

func mixed(s string) bool {
	upper, lower, digit := false, false, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c >= 'A' && c <= 'Z':
			upper = true
		case c >= 'a' && c <= 'z':
			lower = true
		case c >= '0' && c <= '9':
			digit = true
		}
	}
	return upper && lower && digit
}

func labelledValue(m string) string {
	sub := labelled.FindStringSubmatch(m)
	head, name, provided, op, value := sub[1], strings.ToLower(sub[2]), sub[3], sub[4], sub[5]
	quote := ""
	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
		quote, value = value[:1], value[1:len(value)-1]
	}
	if i := strings.IndexAny(value, " \t"); i > 0 && isScheme(value[:i]) {
		head += quote + value[:i+1]
		value = strings.TrimLeft(value[i:], " \t")
		if value == "" || value[0] == '[' {
			return m
		}
		return head + Redacted + quote
	}
	value, tail := trimTail(value)
	if value == "" || value[0] == '[' {
		return m
	}
	assigned := op == "=" || provided != ""
	if !always(name) && !looksSecret(value) && !(assigned && len(value) >= 8) {
		return m
	}
	return head + quote + Redacted + tail + quote
}

func authValue(m string) string {
	sub := authLine.FindStringSubmatch(m)
	head, scheme, token, rest := sub[1], sub[2], sub[3], sub[4]
	if scheme != "" {
		if strings.HasPrefix(token, "[") {
			return m
		}
		return head + scheme + " " + Redacted
	}
	if strings.HasPrefix(rest, "[") {
		return m
	}
	after := ""
	if q := head[len(head)-1]; q == '"' || q == '\'' {
		if i := strings.IndexByte(rest, q); i >= 0 {
			after = rest[i:]
		}
	}
	return head + Redacted + after
}

func schemeValue(m string) string {
	sub := scheme.FindStringSubmatch(m)
	value, tail := trimTail(sub[2])
	if value == Redacted || !looksSecret(value) {
		return m
	}
	return sub[1] + Redacted + tail
}

func isScheme(w string) bool {
	switch strings.ToLower(w) {
	case "bearer", "basic", "token", "apikey":
		return true
	}
	return false
}

func always(name string) bool {
	for _, w := range alwaysSecret {
		if strings.HasSuffix(name, w) {
			return true
		}
	}
	return false
}

func trimTail(v string) (string, string) {
	end := len(v)
	for end > 0 && strings.IndexByte(".:!?", v[end-1]) >= 0 {
		end--
	}
	return v[:end], v[end:]
}

func looksSecret(v string) bool {
	if v == "" || v[0] == '[' {
		return false
	}
	if strings.Count(v, "*") >= 2 && len(v) >= 4 {
		return true
	}
	if len(v) < 8 {
		return false
	}
	letters, other, breaks := false, false, false
	for _, r := range v {
		switch {
		case unicode.IsLetter(r):
			letters = true
		case r == '-' || r == '_':
			breaks = true
		default:
			other = true
		}
	}
	return letters && other || len(v) >= 24 && !breaks
}
