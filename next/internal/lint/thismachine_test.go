package lint

import (
	"go/ast"
	"go/token"
	"strings"
)

func init() {
	rules = append(rules, rule{
		name:     "thismachine",
		fix:      "whether a host is this computer is one check: use next/internal/thismachine",
		exempt:   []string{"internal/thismachine"},
		allowed:  thismachineAllowed,
		minFiles: 300,
		find:     handLoopbackChecks,
	})
}

func isLocalhost(e ast.Expr) bool {
	v, ok := stringLit(e)
	return ok && strings.EqualFold(strings.TrimSuffix(v, "."), "localhost")
}

func handLoopbackChecks(f *source) []ast.Node {
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "IsLoopback" && len(n.Args) == 0 {
				out = append(out, n)
				return true
			}
			if pkg, fn, call := f.call(n); pkg == "strings" && fn == "EqualFold" && len(call.Args) == 2 && (isLocalhost(call.Args[0]) || isLocalhost(call.Args[1])) {
				out = append(out, n)
			}
		case *ast.BinaryExpr:
			if (n.Op == token.EQL || n.Op == token.NEQ) && (isLocalhost(n.X) || isLocalhost(n.Y)) {
				out = append(out, n)
			}
		case *ast.CaseClause:
			for _, e := range n.List {
				if isLocalhost(e) {
					out = append(out, e)
				}
			}
		}
		return true
	})
	return out
}

var thismachineAllowed = map[string]int{
	"internal/link/node.go":       1,
	"internal/pages/pages.go":     1,
	"internal/server/clientip.go": 1,
}
