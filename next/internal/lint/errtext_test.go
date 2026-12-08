package lint

import (
	"go/ast"
	"go/token"
	"slices"
	"testing"
)

var textMatchers = []string{"Contains", "HasPrefix", "HasSuffix", "Index", "LastIndex", "EqualFold", "Cut", "CutPrefix", "CutSuffix"}

func init() {
	rules = append(rules, rule{
		name:     "errtext",
		fix:      "an error's class is matched in its message text, which any rewording breaks: give the error a class (next/errclass) or a code, and check that",
		exempt:   []string{"errclass"},
		allowed:  errtextAllowed,
		minFiles: 300,
		find:     errorTextMatches,
	})
}

func errorText(e ast.Expr) bool {
	switch e := e.(type) {
	case *ast.CallExpr:
		sel, ok := e.Fun.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == "Error" && len(e.Args) == 0
	case *ast.SelectorExpr:
		return e.Sel.Name == "Message"
	}
	return false
}

func errorTextMatches(f *source) []ast.Node {
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			pkg, fn, call := f.call(n)
			if pkg != "strings" || !slices.Contains(textMatchers, fn) || len(call.Args) != 2 {
				return true
			}
			if v, lit := stringLit(call.Args[1]); (!lit || v != "") && errorText(call.Args[0]) {
				out = append(out, n)
			}
		case *ast.BinaryExpr:
			if n.Op != token.EQL && n.Op != token.NEQ {
				return true
			}
			for _, pair := range [][2]ast.Expr{{n.X, n.Y}, {n.Y, n.X}} {
				if v, lit := stringLit(pair[1]); lit && v != "" && errorText(pair[0]) {
					out = append(out, n)
					break
				}
			}
		case *ast.SwitchStmt:
			if n.Tag != nil && errorText(n.Tag) {
				out = append(out, n.Tag)
			}
		}
		return true
	})
	return out
}

var errtextAllowed = map[string]int{
	"cmd/pluxy/errors.go":                  5,
	"extensions/claude/main.go":            1,
	"extensions/codex/upstream.go":         1,
	"extensions/gemini/main.go":            2,
	"extensions/kimi/main.go":              1,
	"extensions/meta/main.go":              1,
	"extensions/openai-compatible/main.go": 1,
	"extensions/xai/main.go":               1,
	"internal/configdoc/doc.go":            1,
	"internal/server/config.go":            1,
	"llm/llm.go":                           1,
	"sdk/statuserror.go":                   1,
}

func TestErrtextRuleFindsMessageMatching(t *testing.T) {
	r := rule{name: "errtext", find: errorTextMatches}
	code := `package x
import "strings"
func f(err error, e *llm.Error) {
	_ = strings.Contains(err.Error(), "timeout after")
	_ = strings.HasPrefix(e.Message, "queue")
	_ = err.Error() == "EOF"
	switch err.Error() {
	case "x":
	}
	_ = strings.Contains(err.Error(), word)
	_ = strings.Contains(e.Code, "timeout")
	_ = e.Message == ""
	_ = err.Error() != ""
}
`
	want := []string{
		`strings.Contains(err.Error(), "timeout after")`,
		`strings.HasPrefix(e.Message, "queue")`,
		`err.Error() == "EOF"`,
		`err.Error()`,
		`strings.Contains(err.Error(), word)`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}
