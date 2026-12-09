package lint

import (
	"go/ast"
	"slices"
	"testing"
)

func init() {
	rules = append(rules, rule{
		name:     "boundedread",
		fix:      "io.ReadAll of an io.LimitReader cuts a larger body short without a word: use bounded.ReadAll (next/bounded), which reports it",
		exempt:   []string{"bounded"},
		allowed:  boundedreadAllowed,
		minFiles: 300,
		find:     limitedReadAlls,
	})
}

func limitedReadAlls(f *source) []ast.Node {
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		pkg, fn, call := f.call(n)
		if pkg != "io" || fn != "ReadAll" || len(call.Args) != 1 {
			return true
		}
		arg := call.Args[0]
		if u, ok := arg.(*ast.UnaryExpr); ok {
			arg = u.X
		}
		if inner, innerFn, _ := f.call(arg); inner == "io" && innerFn == "LimitReader" {
			out = append(out, n)
		}
		if lit, ok := arg.(*ast.CompositeLit); ok {
			if sel, ok := lit.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "LimitedReader" {
				if id, ok := sel.X.(*ast.Ident); ok && f.imports[id.Name] == "io" {
					out = append(out, n)
				}
			}
		}
		return true
	})
	return out
}

var boundedreadAllowed = map[string]int{
	"cmd/pluxy/account.go":            2,
	"e2e/panelcore/demo.go":           1,
	"e2e/panelcore/main.go":           2,
	"examples/oauth/main.go":          1,
	"internal/catalogue/catalogue.go": 1,
	"internal/configdoc/redact.go":    1,
	"internal/core/managelogs.go":     1,
	"internal/core/managethemes.go":   1,
	"internal/core/setup_clients.go":  1,
	"internal/core/setup_connect.go":  1,
	"internal/core/setupimport.go":    1,
	"internal/host/contributes.go":    1,
	"internal/legacy/auth.go":         1,
	"internal/pages/pages.go":         1,
	"management/client.go":            1,
}

func TestBoundedreadRuleFindsTheHandWrittenForm(t *testing.T) {
	r := rule{name: "boundedread", find: limitedReadAlls}
	code := `package x
import (
	"io"
	stdio "io"
)
func f(r io.Reader) {
	io.ReadAll(io.LimitReader(r, 64<<20))
	stdio.ReadAll(stdio.LimitReader(r, 10+1))
	io.ReadAll(&io.LimitedReader{R: r, N: 5})
	io.ReadAll(r)
	io.ReadAll(other.LimitReader(r, 1))
}
`
	want := []string{
		`io.ReadAll(io.LimitReader(r, 64<<20))`,
		`stdio.ReadAll(stdio.LimitReader(r, 10+1))`,
		`io.ReadAll(&io.LimitedReader{R: r, N: 5})`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}
