package lint

import (
	"go/ast"
	"slices"
	"strings"
	"testing"
)

func init() {
	rules = append(rules, rule{
		name: "extclient",
		fix:  "an extension builds its upstream clients with sdk.NewClient and relays an SSE body with sdk.RelayStream",
		allowed: map[string]int{
			"extensions/gemini/interactions.go": 1,
		},
		minFiles: 300,
		find:     ownClientsAndRelays,
	})
}

var defaultClientUses = []string{"DefaultClient", "Get", "Head", "Post", "PostForm"}

func ownClientsAndRelays(f *source) []ast.Node {
	if !strings.HasPrefix(f.path, "extensions/") {
		return nil
	}
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.KeyValueExpr:
			if id, ok := n.Key.(*ast.Ident); ok && id.Name == "CheckRedirect" {
				out = append(out, n)
			}
		case *ast.SelectorExpr:
			if n.Sel.Name == "CheckRedirect" {
				out = append(out, n)
			}
			if id, ok := n.X.(*ast.Ident); ok && id.Name == "http" && f.imports["http"] == "net/http" && slices.Contains(defaultClientUses, n.Sel.Name) {
				out = append(out, n)
			}
		case *ast.CompositeLit:
			if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Client" && f.imports["http"] == "net/http" {
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "http" {
					out = append(out, n)
				}
			}
		case *ast.CallExpr:
			if pkg, fn, _ := f.call(n); pkg == "github.com/stdotwork/pluxy/next/format/sse" && fn == "NewReader" {
				out = append(out, n)
			}
		}
		return true
	})
	return out
}

func TestExtclientRuleFindsOwnClientsAndRelays(t *testing.T) {
	r := rule{name: "extclient", find: ownClientsAndRelays}
	code := `package x
import (
	"net/http"
	"github.com/stdotwork/pluxy/next/format/sse"
	"github.com/stdotwork/pluxy/next/sdk"
)
var a = &http.Client{CheckRedirect: sameOrigin}
var b = sdk.NewClient()
func f(c *http.Client) {
	c.CheckRedirect = nil
	sse.NewReader(body)
	http.Get(u)
	_ = http.DefaultClient
}
`
	src, err := parseSource("extensions/x/x.go", "x.go", code)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, s := range r.sites([]*source{src}) {
		got = append(got, s.text)
	}
	want := []string{`http.Client{CheckRedirect: sameOrigin}`, `CheckRedirect: sameOrigin`, `c.CheckRedirect`, `sse.NewReader(body)`, `http.Get`, `http.DefaultClient`}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
	other, err := parseSource("internal/x/x.go", "x.go", code)
	if err != nil {
		t.Fatal(err)
	}
	if sites := r.sites([]*source{other}); len(sites) != 0 {
		t.Errorf("a file outside extensions/ has %d sites", len(sites))
	}
}
