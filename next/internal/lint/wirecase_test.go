package lint

import (
	"go/ast"
	"go/token"
	"regexp"
	"slices"
	"testing"
)

var (
	wirePrefix    = regexp.MustCompile(`(?i)^((bearer|basic)[ \t]|(data|https?|wss?):|(text|application|image|audio|video|multipart|font|model|message)/)`)
	wireWhole     = regexp.MustCompile(`(?i)^(bearer|basic|(text|application|image|audio|video|multipart|font|model|message)/[a-z0-9.+-]+)$`)
	stringsPrefix = []string{"HasPrefix", "HasSuffix", "CutPrefix", "CutSuffix", "TrimPrefix", "TrimSuffix", "Contains", "Index", "LastIndex"}
)

func init() {
	rules = append(rules, rule{
		name:     "wirecase",
		fix:      "media types, auth schemes and URL schemes are case-insensitive: use a function from next/wirecase",
		exempt:   []string{"wirecase"},
		minFiles: 300,
		find:     rawWireComparisons,
	})
}

func lowered(f *source, e ast.Expr) bool {
	pkg, fn, _ := f.call(e)
	return pkg == "strings" && fn == "ToLower" || pkg == "github.com/stdotwork/pluxy/next/internal/casefold" ||
		pkg == "github.com/stdotwork/pluxy/next/wirecase" && fn == "MediaType"
}

func rawWireComparisons(f *source) []ast.Node {
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			pkg, fn, call := f.call(n)
			if pkg != "strings" || !slices.Contains(stringsPrefix, fn) || len(call.Args) != 2 || lowered(f, call.Args[0]) {
				return true
			}
			if v, ok := stringLit(call.Args[1]); ok && wirePrefix.MatchString(v) {
				out = append(out, n)
			}
		case *ast.BinaryExpr:
			if n.Op != token.EQL && n.Op != token.NEQ {
				return true
			}
			for _, pair := range [][2]ast.Expr{{n.X, n.Y}, {n.Y, n.X}} {
				if v, ok := stringLit(pair[1]); ok && wireWhole.MatchString(v) && !lowered(f, pair[0]) {
					out = append(out, n)
					break
				}
			}
		case *ast.SwitchStmt:
			if n.Tag == nil || lowered(f, n.Tag) {
				return true
			}
			for _, c := range n.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					if v, ok := stringLit(e); ok && wireWhole.MatchString(v) {
						out = append(out, e)
					}
				}
			}
		}
		return true
	})
	return out
}

func TestWirecaseRuleFindsRawForms(t *testing.T) {
	r := rule{name: "wirecase", find: rawWireComparisons}
	code := `package x
import (
	"strings"
	s2 "strings"
)
func f(h, ct, u string) {
	_, _ = strings.CutPrefix(h, "Bearer ")
	_ = strings.HasPrefix(ct, "text/event-stream")
	_ = s2.HasPrefix(u, "https://")
	_ = ct == "application/json"
	_ = "Bearer" != h
	switch ct {
	case "image/png", "other":
	}
	_ = strings.HasPrefix(strings.ToLower(ct), "text/event-stream")
	_ = strings.EqualFold(h, "bearer")
	_ = strings.HasPrefix(u, "http")
	_ = ct == "text"
	switch strings.ToLower(ct) {
	case "image/png":
	}
}
`
	want := []string{
		`strings.CutPrefix(h, "Bearer ")`,
		`strings.HasPrefix(ct, "text/event-stream")`,
		`s2.HasPrefix(u, "https://")`,
		`ct == "application/json"`,
		`"Bearer" != h`,
		`"image/png"`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}
