package wirecase

import (
	"net/url"
	"strings"
	"testing"
	"unicode"
)

func caseVariants(s string) []string {
	lower := strings.ToLower(s)
	seen := map[string]bool{}
	var out []string
	add := func(v string) {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	add(s)
	add(lower)
	add(strings.ToUpper(s))
	for parity := range 2 {
		b := []byte(lower)
		for i := range b {
			if i%2 == parity {
				b[i] = byte(unicode.ToUpper(rune(b[i])))
			}
		}
		add(string(b))
	}
	for i := range lower {
		if unicode.IsLetter(rune(lower[i])) {
			add(lower[:i] + strings.ToUpper(lower[i:i+1]) + lower[i+1:])
		}
	}
	return out
}

func TestMediaTypePredicatesIgnoreCase(t *testing.T) {
	for _, c := range []struct {
		name  string
		value string
		is    func(string) bool
	}{
		{"IsEventStream", "text/event-stream", IsEventStream},
		{"IsEventStream", "text/event-stream; charset=utf-8", IsEventStream},
		{"IsJSON", "application/json", IsJSON},
		{"IsJSON", "application/problem+json;charset=UTF-8", IsJSON},
		{"HasTopType image", " image/png ", func(v string) bool { return HasTopType(v, "image") }},
		{"IsMediaType", "multipart/form-data; boundary=AbC", func(v string) bool { return IsMediaType(v, "Multipart/Form-Data") }},
	} {
		for _, v := range caseVariants(c.value) {
			if !c.is(v) {
				t.Errorf("%s(%q) = false, want true", c.name, v)
			}
		}
	}
	for _, v := range []string{"", "text/event-streams", "text/plain", "event-stream", "text/event-stream, text/plain", "text /event-stream", "/event-stream"} {
		if IsEventStream(v) {
			t.Errorf("IsEventStream(%q) = true, want false", v)
		}
	}
	for _, v := range []string{"application/jsonl", "text/json5", "application/x-ndjson"} {
		if IsJSON(v) {
			t.Errorf("IsJSON(%q) = true, want false", v)
		}
	}
	if got := MediaType("  Text/HTML ; Charset=UTF-8"); got != "text/html" {
		t.Errorf("MediaType = %q, want text/html", got)
	}
	if HasTopType("imagery/png", "image") || HasTopType("image", "image") {
		t.Error("HasTopType matched a type that is not image/*")
	}
}

func TestBearerIgnoresSchemeCaseAndTakesAnyWhitespace(t *testing.T) {
	for _, scheme := range caseVariants("Bearer") {
		for _, sep := range []string{" ", "  ", "\t", " \t "} {
			v := scheme + sep + "sk-client-1 "
			if tok, ok := Bearer(v); !ok || tok != "sk-client-1" {
				t.Errorf("Bearer(%q) = %q, %v; want sk-client-1, true", v, tok, ok)
			}
		}
	}
	for _, v := range []string{"", "Bearer", "Bearer ", "Bearer\t ", "Bearersk-1", "Basic sk-1", "Bear sk-1", "XBearer sk-1"} {
		if tok, ok := Bearer(v); ok {
			t.Errorf("Bearer(%q) = %q, true; want false", v, tok)
		}
	}
	if cred, ok := Auth("bASIC dXNlcjpwYXNz", "Basic"); !ok || cred != "dXNlcjpwYXNz" {
		t.Errorf("Auth basic = %q, %v", cred, ok)
	}
}

func TestSchemes(t *testing.T) {
	for _, v := range caseVariants("https://Host.example/v1") {
		rest, ok := CutScheme(v, "https")
		if !ok || !strings.EqualFold(rest, "host.example/v1") {
			t.Errorf("CutScheme(%q, https) = %q, %v", v, rest, ok)
		}
		if !HasScheme(v, "http", "https") {
			t.Errorf("HasScheme(%q) = false", v)
		}
	}
	for _, v := range []string{"http://h", "httpsx://h", "ftp://h", "", "https"} {
		if _, ok := CutScheme(v, "https"); ok {
			t.Errorf("CutScheme(%q, https) matched", v)
		}
	}
	if rest, ok := CutScheme("mailto:a@b", "mailto"); !ok || rest != "a@b" {
		t.Errorf("CutScheme mailto = %q, %v", rest, ok)
	}
	for _, v := range caseVariants("data:image/png;base64,AAAA") {
		mt, data, ok := DataURL(v)
		if !ok || !strings.EqualFold(mt, "image/png") || !strings.EqualFold(data, "AAAA") {
			t.Errorf("DataURL(%q) = %q, %q, %v", v, mt, data, ok)
		}
		if !IsDataURL(v) {
			t.Errorf("IsDataURL(%q) = false", v)
		}
	}
	for _, v := range []string{"data:;base64,AAAA", "data:image/png,AAAA", "data:image/png;base64", "dat:image/png;base64,AA"} {
		if _, _, ok := DataURL(v); ok {
			t.Errorf("DataURL(%q) matched", v)
		}
	}
}

func TestHeaderTokensAndNames(t *testing.T) {
	for _, v := range caseVariants("keep-alive, Upgrade") {
		if !HasToken(v, "upgrade") {
			t.Errorf("HasToken(%q, upgrade) = false", v)
		}
	}
	if HasToken("upgrades, keep-alive", "upgrade") {
		t.Error("HasToken matched a longer token")
	}
	if !HasToken("gzip;q=1.0, br", "GZIP") {
		t.Error("HasToken missed a token with parameters")
	}
	m := map[string]string{"x-api-key": "k", "Content-Type": "application/json"}
	for _, name := range caseVariants("X-Api-Key") {
		if v, ok := Header(m, name); !ok || v != "k" {
			t.Errorf("Header(%q) = %q, %v", name, v, ok)
		}
	}
	if _, ok := Header(m, "X-Api-Keys"); ok {
		t.Error("Header matched another name")
	}
}

func TestHostsAndOrigins(t *testing.T) {
	for in, want := range map[string]string{
		"API.Example.COM":      "api.example.com",
		"api.example.com.:443": "api.example.com",
		"[::1]:8080":           "::1",
		"::1":                  "::1",
		"Host:80":              "host",
	} {
		if got := Host(in); got != want {
			t.Errorf("Host(%q) = %q, want %q", in, got, want)
		}
	}
	parse := func(s string) *url.URL {
		u, err := url.Parse(s)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	same := [][2]string{
		{"https://api.example.com/v1", "https://API.Example.com/other"},
		{"https://api.example.com/v1", "https://api.example.com:443/v1"},
		{"http://h/v1", "HTTP://h:80/v1"},
	}
	for _, p := range same {
		if !SameOrigin(parse(p[0]), parse(p[1])) {
			t.Errorf("SameOrigin(%s, %s) = false", p[0], p[1])
		}
	}
	other := [][2]string{
		{"https://api.example.com", "http://api.example.com"},
		{"https://api.example.com", "https://api.example.com:8443"},
		{"https://api.example.com", "https://evil.example.com"},
	}
	for _, p := range other {
		if SameOrigin(parse(p[0]), parse(p[1])) {
			t.Errorf("SameOrigin(%s, %s) = true", p[0], p[1])
		}
	}
	if SameOrigin(nil, parse("https://h")) {
		t.Error("SameOrigin(nil, u) = true")
	}
	for _, h := range []string{"localhost", "LOCALHOST", "localhost.", "127.0.0.1", "127.9.9.9", "::1", "[::1]", "::ffff:127.0.0.1"} {
		if !IsLoopbackHost(h) {
			t.Errorf("IsLoopbackHost(%q) = false", h)
		}
	}
	for _, h := range []string{"", "localhost.example", "evil.localhost", "10.0.0.1", "::", "0.0.0.0", "localhost:80"} {
		if IsLoopbackHost(h) {
			t.Errorf("IsLoopbackHost(%q) = true", h)
		}
	}
}
