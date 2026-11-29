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
	"cmd/pluxy/account.go":                              2,
	"e2e/panelcore/demo.go":                             1,
	"e2e/panelcore/main.go":                             2,
	"examples/oauth/main.go":                            1,
	"extensions/claude/compact.go":                      1,
	"extensions/claude/main.go":                         4,
	"extensions/claude/models.go":                       1,
	"extensions/claude/quota.go":                        1,
	"extensions/codex/endpoint.go":                      1,
	"extensions/codex/login.go":                         2,
	"extensions/codex/models.go":                        1,
	"extensions/codex/quota.go":                         2,
	"extensions/codex/upstream.go":                      2,
	"extensions/devin/login.go":                         1,
	"extensions/devin/main.go":                          1,
	"extensions/devin/quota.go":                         1,
	"extensions/devin/wire.go":                          1,
	"extensions/gemini/audio.go":                        1,
	"extensions/gemini/compact.go":                      1,
	"extensions/gemini/count.go":                        1,
	"extensions/gemini/embeddings.go":                   1,
	"extensions/gemini/gemini_embeddings.go":            1,
	"extensions/gemini/images.go":                       1,
	"extensions/gemini/interactions.go":                 1,
	"extensions/gemini/main.go":                         3,
	"extensions/gemini/models.go":                       1,
	"extensions/gemini/vertex.go":                       1,
	"extensions/kimi/count.go":                          1,
	"extensions/kimi/main.go":                           2,
	"extensions/kimi/quota.go":                          1,
	"extensions/meta/login.go":                          1,
	"extensions/meta/main.go":                           2,
	"extensions/meta/quota.go":                          1,
	"extensions/openai-compatible/compact.go":           2,
	"extensions/openai-compatible/gemini_embeddings.go": 1,
	"extensions/openai-compatible/inputtokens.go":       1,
	"extensions/openai-compatible/main.go":              5,
	"extensions/openai-compatible/quota.go":             1,
	"extensions/xai/endpoint.go":                        1,
	"extensions/xai/login.go":                           1,
	"extensions/xai/main.go":                            3,
	"extensions/xai/quota.go":                           1,
	"internal/catalogue/catalogue.go":                   1,
	"internal/configdoc/redact.go":                      1,
	"internal/core/managelogs.go":                       1,
	"internal/core/managethemes.go":                     1,
	"internal/core/setup_clients.go":                    1,
	"internal/core/setup_connect.go":                    1,
	"internal/core/setupimport.go":                      1,
	"internal/host/contributes.go":                      1,
	"internal/legacy/auth.go":                           1,
	"internal/packages/registry.go":                     1,
	"internal/pages/pages.go":                           1,
	"management/client.go":                              1,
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
