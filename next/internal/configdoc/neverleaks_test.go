package configdoc

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
)

type cfgPair struct {
	key  string
	val  any
	note bool
}

type cfgMap []cfgPair

type cfgScalar struct {
	text   string
	number bool
}

type cfgGen struct {
	r       *rand.Rand
	secrets []string
	hidden  []string
	visible []string
	n       int
}

func (g *cfgGen) secret() (string, bool) {
	if len(g.secrets) == 0 {
		return "", false
	}
	s := g.secrets[0]
	g.secrets = g.secrets[1:]
	g.hidden = append(g.hidden, s)
	return s, true
}

func (g *cfgGen) shown() cfgScalar {
	g.n++
	if g.r.IntN(5) == 0 {
		return cfgScalar{text: strconv.Itoa(g.n), number: true}
	}
	words := []string{"local", "north", "gpt", "trace", "fast", "eu", "primary", "spare"}
	v := fmt.Sprintf("vis-%s-%d-x", words[g.r.IntN(len(words))], g.n)
	g.visible = append(g.visible, v)
	return cfgScalar{text: v}
}

func (g *cfgGen) mapping(depth int) cfgMap {
	shownKeys := []string{"listen", "name", "id", "weight", "model", "region", "base_url", "max_tokens", "label", "host"}
	secretKeys := []string{"api_key", "client_secret", "password", "management_key", "access_token", "secret-key"}
	var m cfgMap
	used := map[string]bool{}
	key := func(names []string) string {
		k := names[g.r.IntN(len(names))]
		for i := 2; used[k]; i++ {
			k = fmt.Sprintf("%s%d", names[g.r.IntN(len(names))], i)
		}
		used[k] = true
		return k
	}
	for range 2 + g.r.IntN(4) {
		p := cfgPair{note: g.r.IntN(6) == 0}
		switch kind := g.r.IntN(9); {
		case kind == 0:
			s, ok := g.secret()
			if !ok {
				continue
			}
			p.key, p.val = key(secretKeys), cfgScalar{text: s}
		case kind == 1:
			var list []any
			for range 1 + g.r.IntN(3) {
				if s, ok := g.secret(); ok {
					list = append(list, cfgScalar{text: s})
				}
			}
			if len(list) == 0 {
				continue
			}
			p.key, p.val = key([]string{"client_keys", "api_keys"}), list
		case kind == 2:
			s, ok := g.secret()
			if !ok || used["headers"] {
				continue
			}
			p.key, p.val = key([]string{"headers"}), cfgMap{{key: "Authorization", val: cfgScalar{text: "Bearer " + s}}, {key: "X-Trace", val: g.shown()}}
		case kind == 3:
			s, ok := g.secret()
			if !ok || used["credential"] {
				continue
			}
			expires := strconv.FormatInt(1_000_000_000+g.r.Int64N(9_000_000_000), 10)
			g.hidden = append(g.hidden, expires)
			p.key, p.val = key([]string{"credential"}), cfgMap{
				{key: "kind", val: cfgScalar{text: "api_key"}},
				{key: "api_key", val: cfgScalar{text: s}},
				{key: "expires_at", val: cfgScalar{text: expires, number: true}},
			}
		case kind == 4:
			s, ok := g.secret()
			if !ok {
				continue
			}
			user, ok := g.secret()
			if !ok {
				user = "reg-user"
			}
			u := "https://" + user + ":" + s + "@registry.example/index.json"
			if g.r.IntN(2) == 0 {
				u = "https://registry.example/index.json?token=" + s
			}
			p.key, p.val = key([]string{"url", "base_url", "endpoint"}), cfgScalar{text: u}
		case kind <= 6 && depth < 3:
			p.key, p.val = key([]string{"server", "extension", "options", "settings"}), g.mapping(depth+1)
		case kind == 7 && depth < 3:
			var list []any
			for range 1 + g.r.IntN(2) {
				list = append(list, g.mapping(depth+1))
			}
			p.key, p.val = key([]string{"accounts", "registries"}), list
		default:
			p.key, p.val = key(shownKeys), g.shown()
		}
		m = append(m, p)
	}
	if len(m) == 0 {
		m = cfgMap{{key: key(shownKeys), val: g.shown()}}
	}
	return m
}

func renderJSON(v any, indent string, b *strings.Builder) {
	switch v := v.(type) {
	case cfgScalar:
		if v.number {
			b.WriteString(v.text)
			return
		}
		q, _ := json.Marshal(v.text)
		b.Write(q)
	case cfgMap:
		b.WriteString("{\n")
		for i, p := range v {
			q, _ := json.Marshal(p.key)
			b.WriteString(indent + "  ")
			b.Write(q)
			b.WriteString(": ")
			renderJSON(p.val, indent+"  ", b)
			if i < len(v)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "}")
	case []any:
		b.WriteString("[\n")
		for i, e := range v {
			b.WriteString(indent + "  ")
			renderJSON(e, indent+"  ", b)
			if i < len(v)-1 {
				b.WriteString(",")
			}
			b.WriteString("\n")
		}
		b.WriteString(indent + "]")
	}
}

func yamlScalar(r *rand.Rand, v cfgScalar) string {
	if v.number {
		return v.text
	}
	switch r.IntN(3) {
	case 0:
		return strconv.Quote(v.text)
	case 1:
		return "'" + v.text + "'"
	}
	return v.text
}

func renderYAML(r *rand.Rand, m cfgMap, indent string, b *strings.Builder) {
	for _, p := range m {
		b.WriteString(indent + p.key + ":")
		switch v := p.val.(type) {
		case cfgScalar:
			b.WriteString(" " + yamlScalar(r, v))
			if p.note {
				b.WriteString(" # note")
			}
			b.WriteString("\n")
		case cfgMap:
			b.WriteString("\n")
			renderYAML(r, v, indent+"  ", b)
		case []any:
			if _, flat := v[0].(cfgScalar); flat && r.IntN(2) == 0 {
				var items []string
				for _, e := range v {
					items = append(items, yamlScalar(r, e.(cfgScalar)))
				}
				b.WriteString(" [" + strings.Join(items, ", ") + "]\n")
				continue
			}
			b.WriteString("\n")
			for _, e := range v {
				switch e := e.(type) {
				case cfgScalar:
					b.WriteString(indent + "  - " + yamlScalar(r, e) + "\n")
				case cfgMap:
					var inner strings.Builder
					renderYAML(r, e, indent+"    ", &inner)
					b.WriteString(indent + "  - " + strings.TrimPrefix(inner.String(), indent+"    "))
				}
			}
		}
	}
}

func TestRedactRoundTripNeverLeaks(t *testing.T) {
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 9, Secrets: 10}, func(c secretshapes.LeakCase) []string {
		g := &cfgGen{r: c.Rand, secrets: c.Secrets}
		doc := g.mapping(0)
		isYAML := c.Rand.IntN(2) == 0
		var b strings.Builder
		if isYAML {
			b.WriteString("# my config\n")
			renderYAML(c.Rand, doc, "", &b)
		} else {
			renderJSON(doc, "", &b)
			b.WriteString("\n")
		}
		src := b.String()
		r := NewRedactor()
		red, err := r.Redact([]byte(src), isYAML)
		if err != nil {
			t.Fatalf("Redact: %v\n%s", err, src)
		}
		for _, s := range g.hidden {
			if strings.Contains(string(red), s) {
				t.Fatalf("the redacted config shows %q:\n%s", s, red)
			}
		}
		in, out := strings.Split(src, "\n"), strings.Split(string(red), "\n")
		if len(in) != len(out) {
			t.Fatalf("redacting changed the line count from %d to %d:\n%s", len(in), len(out), red)
		}
		for i := range in {
			holds := false
			for _, s := range g.hidden {
				holds = holds || strings.Contains(in[i], s)
			}
			if !holds && in[i] != out[i] {
				t.Fatalf("line %d holds no secret but changed:\n- %s\n+ %s", i+1, in[i], out[i])
			}
		}
		back, err := r.Restore(red, []byte(src), isYAML)
		if err != nil || string(back) != src {
			t.Fatalf("Restore(Redact(x), x) = %v:\n%s\nwant\n%s", err, back, src)
		}
		if len(g.visible) > 0 {
			was := g.visible[c.Rand.IntN(len(g.visible))]
			now := "vis-edited-" + secretshapes.RandomRun(c.Rand, 6)
			edited := strings.Replace(string(red), was, now, 1)
			want := strings.Replace(src, was, now, 1)
			if isYAML {
				edited = strings.Replace(edited, "# my config", "# my edited config", 1)
				want = strings.Replace(want, "# my config", "# my edited config", 1)
			}
			got, err := r.Restore([]byte(edited), []byte(src), isYAML)
			if errors.Is(err, ErrMoved) && editedAddress(src, was) {
				return []string{string(red)}
			}
			if err != nil || string(got) != want {
				t.Fatalf("Restore after editing %q to %q = %v:\n%s\nwant\n%s", was, now, err, got, want)
			}
		}
		return []string{string(red)}
	})
}

var addressLine = regexp.MustCompile(`(?i)\b(base|proxy)[_-]?url"?\s*:\s*['"]?$`)

func editedAddress(src, value string) bool {
	i := strings.Index(src, value)
	return i >= 0 && addressLine.MatchString(src[:i])
}
