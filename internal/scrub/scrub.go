package scrub

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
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
	queryValue = regexp.MustCompile(`(?i)([?&#;](?:[A-Za-z0-9_.-]*(?:key|token|secret|password|passwd|pwd|auth|sig|signature|credential|code|session[_.-]?id))=)([^&\s#"'<>]+)`)
	cookieLine = regexp.MustCompile(`(?i)(\b(?:set-)?cookie\s*:\s*)[^\r\n]+`)
	scheme     = regexp.MustCompile(`(?i)(\b(?:bearer|basic|token|apikey)\s+)(\[[^\]\s]*\][^\s"',;)}&#]*|[^\s"',;)\]}]+)`)
	authLine   = regexp.MustCompile(`(?i)(\b(?:proxy-)?authorization["']?\s*[:=]\s*["']?)(?:(bearer|basic|token|apikey)\s+([^\s"']+)|([^\r\n]+))`)
	passLine   = regexp.MustCompile(`(?i)((?:^|[\s{,(;&?#\[])["']?(?:[A-Za-z0-9]+[_.-])*(?:password|passwd|pwd|passphrase|secret)["']?\s*[:=]\s*)([^"'\s][^\r\n,;"'}]*)`)
	labelled   = regexp.MustCompile(`(?i)((?:^|[\s{,(;&?#\[])["']?((?:[A-Za-z0-9]+[_.-]|api|access|refresh|client|private|secret|session|auth|id)*(?:key|token|secret|password|passwd|pwd|credentials?|auth|signature|sig|session(?:[_.-]?id)?|device_code|authorization_code|code_verifier))["']?(\s+provided)?\s*([:=])\s*)` +
		`("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|\[[^\]\r\n]*\][^\s"',;)}&#]*|(?:(?:bearer|basic|token|apikey)\s+)?[^\s"',;)\]}=][^\s"',;)\]}]*)`)
)

var alwaysSecret = []string{"password", "passwd", "pwd", "secret", "authorization", "cookie", "device_code", "authorization_code", "code_verifier"}

const maxText = 64 << 10

var escape = regexp.MustCompile(`%[0-9A-Fa-f]{2}|\\u[0-9A-Fa-f]{4}`)

var escapedWord = regexp.MustCompile(`\S*(?:%[0-9A-Fa-f]{2}|\\u[0-9A-Fa-f]{4})\S*`)

var nextParam = regexp.MustCompile(`;(?:[A-Za-z0-9_.-]+=|$)`)

var secretStems = []string{"pass", "pwd", "secret", "auth", "token", "key", "sig", "credential", "session"}

func Text(s string) string {
	if s == "" {
		return s
	}
	s = once(s)
	if !strings.ContainsAny(s, `%\`) {
		return s
	}
	return escapedWord.ReplaceAllStringFunc(s, escapedValue)
}

func escapedValue(w string) string {
	decoded := unescaped(w)
	t := once(decoded)
	if t == decoded {
		if joined := strings.NewReplacer(`"`, "", "'", "", "(", "", ")", "", ",", "").Replace(decoded); once(joined) != joined {
			return Redacted
		}
		return w
	}
	if !utf8.ValidString(t) || strings.ContainsFunc(t, unicode.IsControl) || escape.MatchString(t) {
		return Redacted
	}
	return t
}

func unescaped(s string) string {
	for range 3 {
		next := escape.ReplaceAllStringFunc(s, unescape)
		if next == s {
			break
		}
		s = next
	}
	return s
}

func unescape(e string) string {
	if e[0] == '%' {
		b, _ := strconv.ParseUint(e[1:], 16, 8)
		return string([]byte{byte(b)})
	}
	r, _ := strconv.ParseUint(e[2:], 16, 32)
	return string(rune(r))
}

func once(s string) string {
	s = userinfo.ReplaceAllString(s, "${1}"+Redacted+"@")
	s = queryValue.ReplaceAllStringFunc(s, queryParam)
	s = cookieLine.ReplaceAllString(s, "${1}"+Redacted)
	s = authLine.ReplaceAllStringFunc(s, authValue)
	s = passLine.ReplaceAllStringFunc(s, passValue)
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
	c.Message, c.ProviderCode = Text(capped(c.Message)), Text(capped(c.ProviderCode))
	if len(c.Raw) > maxText {
		c.Raw = nil
	}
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

func capped(s string) string {
	if len(s) <= maxText {
		return s
	}
	end := maxText
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	if i := strings.LastIndexFunc(s[:end], unicode.IsSpace); i >= 0 {
		return s[:i]
	}
	i := strings.LastIndexFunc(s[:end], func(r rune) bool { return !tokenRune(r) })
	if i < 0 {
		return Redacted
	}
	_, n := utf8.DecodeRuneInString(s[i:])
	return s[:i+n]
}

func tokenRune(r rune) bool {
	return r < utf8.RuneSelf && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune(`_-.+/=~*%\`, r))
}

func marker(v string) bool {
	return v == Redacted || v == Redacted[:len(Redacted)-1]
}

func queryParam(m string) string {
	sub := queryValue.FindStringSubmatch(m)
	head, value, rest := sub[1], sub[2], ""
	if loc := nextParam.FindStringIndex(value); loc != nil {
		value, rest = value[:loc[0]], queryValue.ReplaceAllStringFunc(value[loc[0]:], queryParam)
	}
	if value == "" || marker(value) || plainCode(head) && !looksSecret(value) {
		return head + value + rest
	}
	return head + Redacted + rest
}

func plainCode(head string) bool {
	stem, ok := strings.CutSuffix(strings.ToLower(head[1:len(head)-1]), "code")
	if !ok {
		return false
	}
	for _, w := range secretStems {
		if strings.Contains(stem, w) {
			return false
		}
	}
	return true
}

func secretField(name, value string) bool {
	if value == "" || value == Redacted || !protocol.SecretFieldName(name) {
		return false
	}
	return always(strings.ToLower(name)) || looksSecret(value)
}

var anthropicID = regexp.MustCompile(`^(?:msgbatch|msg|req|file|toolu|srvtoolu|container)_[A-Za-z0-9]+$`)

func opaqueValue(run string) string {
	if anthropicID.MatchString(run) {
		return run
	}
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
		if value == "" || marker(value) {
			return m
		}
		return head + Redacted + quote
	}
	value, tail := trimTail(value)
	if value == "" || marker(value) || rewritten(value) || strings.HasPrefix(value, Redacted) && !looksSecret(value) {
		return m
	}
	if !always(name) && !looksSecret(value) && !(op == "=" && provided == "" && len(value) >= 8) {
		return m
	}
	return head + quote + Redacted + tail + quote
}

func passValue(m string) string {
	sub := passLine.FindStringSubmatch(m)
	if rest, ok := strings.CutPrefix(sub[2], Redacted); ok {
		if word, _, _ := strings.Cut(rest, " "); !looksSecret(word) {
			return m
		}
	}
	return sub[1] + Redacted
}

func authValue(m string) string {
	sub := authLine.FindStringSubmatch(m)
	head, scheme, token, rest := sub[1], sub[2], sub[3], sub[4]
	if scheme != "" {
		if marker(token) {
			return m
		}
		return head + scheme + " " + Redacted
	}
	if marker(rest) {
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
	if value == Redacted || rewritten(value) || !looksSecret(value) {
		return m
	}
	return sub[1] + Redacted + tail
}

func rewritten(v string) bool {
	return strings.Index(v, Redacted[:len(Redacted)-1]) > 0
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
	v = unescaped(v)
	for len(v) >= 2 && v[0] == '[' && v[len(v)-1] == ']' && !marker(v) {
		v = v[1 : len(v)-1]
	}
	if v == "" || marker(v) {
		return false
	}
	if rest, ok := strings.CutPrefix(v, Redacted); ok {
		return looksSecret(rest)
	}
	if strings.Count(v, "*") >= 2 && len(v) >= 4 {
		return true
	}
	if len(v) < 8 {
		return false
	}
	letters, other, breaks, digits := false, false, false, 0
	for _, r := range v {
		if r >= '0' && r <= '9' {
			digits++
		}
		switch {
		case unicode.IsLetter(r):
			letters = true
		case r == '-' || r == '_' || unicode.IsSpace(r):
			breaks = true
		default:
			other = true
		}
	}
	return !letters && digits >= 8 || letters && other || len(v) >= 24 && !breaks
}
