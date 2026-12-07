package lint

import (
	"bytes"
	"go/ast"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type goTree struct {
	all   []*source
	tests []*source
}

func parseGoTree(t *testing.T, root string) goTree {
	t.Helper()
	var tree goTree
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(p, root), string(filepath.Separator)))
		if d.IsDir() {
			if rel != "" && (slices.Contains(skippedDirs, rel) || slices.Contains(skippedDirs, d.Name()) || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") {
			return nil
		}
		text, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.HasPrefix(text, []byte("//go:build ignore\n")) {
			return nil
		}
		src, err := parseSource(rel, p, text)
		if err != nil {
			return err
		}
		tree.all = append(tree.all, src)
		if strings.HasSuffix(rel, "_test.go") {
			tree.tests = append(tree.tests, src)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func TestTestFileRules(t *testing.T) {
	tree := parseGoTree(t, moduleRoot(t))
	if len(tree.tests) < 800 {
		t.Fatalf("parsed %d Go test files: the walk does not read the module whole", len(tree.tests))
	}
	testRules := []rule{
		{
			name:     "testsleep",
			fix:      "a sleep in a test waits for time, not for the thing it needs: wait on an event the code under test signals, or poll with a deadline",
			allowed:  testsleepAllowed,
			minFiles: 800,
			find:     testSleeps,
		},
		{
			name:     "parallelglobals",
			fix:      "a test file that runs in parallel must not assign a package variable: make it a field of the object under test, or take t.Parallel out of the file",
			allowed:  parallelglobalsAllowed,
			minFiles: 800,
			find:     parallelGlobalAssignments(packageVariables(tree.all)),
		},
	}
	for _, r := range testRules {
		t.Run(r.name, func(t *testing.T) {
			checked := 0
			for _, f := range tree.tests {
				if r.applies(f.path) {
					checked++
				}
			}
			if checked < r.minFiles {
				t.Fatalf("checked %d files, want at least %d", checked, r.minFiles)
			}
			for _, p := range r.check(tree.tests) {
				t.Error(p)
			}
		})
	}
}

func isTimeCall(f *source, n ast.Node, names ...string) bool {
	pkg, fn, _ := f.call(n)
	return pkg == "time" && slices.Contains(names, fn)
}

func mentionsClock(f *source, n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if isTimeCall(f, n, "Now", "Since", "Until") {
			found = true
		}
		return !found
	})
	return found
}

func endsLoop(n ast.Node) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.ReturnStmt:
			found = true
		case *ast.BranchStmt:
			found = found || n.Tok == token.BREAK || n.Tok == token.GOTO
		case *ast.CallExpr:
			switch fn := n.Fun.(type) {
			case *ast.Ident:
				found = found || fn.Name == "panic"
			case *ast.SelectorExpr:
				found = found || slices.Contains([]string{"Fatal", "Fatalf", "FailNow"}, fn.Sel.Name)
			}
		}
		return !found
	})
	return found
}

func givesUpAtDeadline(f *source, loop *ast.ForStmt) bool {
	if loop.Cond != nil && mentionsClock(f, loop.Cond) {
		return true
	}
	found := false
	ast.Inspect(loop.Body, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.IfStmt:
			if mentionsClock(f, n.Cond) && endsLoop(n.Body) {
				found = true
			}
		}
		return !found
	})
	return found
}

func testSleeps(f *source) []ast.Node {
	var out []ast.Node
	var stack []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		stack = append(stack, n)
		if !isTimeCall(f, n, "Sleep") {
			return true
		}
		for i := len(stack) - 2; i >= 0; i-- {
			switch loop := stack[i].(type) {
			case *ast.FuncLit, *ast.FuncDecl:
				out = append(out, n)
				return true
			case *ast.RangeStmt:
				out = append(out, n)
				return true
			case *ast.ForStmt:
				if !givesUpAtDeadline(f, loop) {
					out = append(out, n)
				}
				return true
			}
		}
		out = append(out, n)
		return true
	})
	return out
}

func packageVariables(files []*source) map[string]map[string]bool {
	out := map[string]map[string]bool{}
	for _, f := range files {
		key := path.Dir(f.path) + " " + f.file.Name.Name
		for _, decl := range f.file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				for _, name := range spec.(*ast.ValueSpec).Names {
					if name.Name == "_" {
						continue
					}
					if out[key] == nil {
						out[key] = map[string]bool{}
					}
					out[key][name.Name] = true
				}
			}
		}
	}
	return out
}

func callsParallel(f *source) bool {
	found := false
	ast.Inspect(f.file, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && len(call.Args) == 0 {
			if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Parallel" {
				found = true
			}
		}
		return !found
	})
	return found
}

func declaredNames(fn *ast.FuncDecl) map[string]bool {
	names := map[string]bool{}
	fields := func(lists ...*ast.FieldList) {
		for _, list := range lists {
			if list == nil {
				continue
			}
			for _, field := range list.List {
				for _, name := range field.Names {
					names[name.Name] = true
				}
			}
		}
	}
	fields(fn.Recv, fn.Type.Params, fn.Type.Results)
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncLit:
			fields(n.Type.Params, n.Type.Results)
		case *ast.AssignStmt:
			if n.Tok == token.DEFINE {
				for _, lhs := range n.Lhs {
					if id, ok := lhs.(*ast.Ident); ok {
						names[id.Name] = true
					}
				}
			}
		case *ast.RangeStmt:
			if n.Tok == token.DEFINE {
				for _, e := range []ast.Expr{n.Key, n.Value} {
					if id, ok := e.(*ast.Ident); ok {
						names[id.Name] = true
					}
				}
			}
		case *ast.ValueSpec:
			for _, name := range n.Names {
				names[name.Name] = true
			}
		}
		return true
	})
	return names
}

func assignedPackageVariable(f *source, vars map[string]bool, local map[string]bool, target ast.Expr) bool {
	for {
		switch e := target.(type) {
		case *ast.Ident:
			return vars[e.Name] && !local[e.Name]
		case *ast.SelectorExpr:
			if id, ok := e.X.(*ast.Ident); ok && f.imports[id.Name] != "" && !local[id.Name] {
				return true
			}
			target = e.X
		case *ast.IndexExpr:
			target = e.X
		case *ast.StarExpr:
			target = e.X
		case *ast.ParenExpr:
			target = e.X
		default:
			return false
		}
	}
}

func parallelGlobalAssignments(vars map[string]map[string]bool) func(f *source) []ast.Node {
	return func(f *source) []ast.Node {
		if !callsParallel(f) {
			return nil
		}
		pkgVars := vars[path.Dir(f.path)+" "+f.file.Name.Name]
		var out []ast.Node
		for _, decl := range f.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			local := declaredNames(fn)
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.AssignStmt:
					if n.Tok != token.DEFINE && slices.ContainsFunc(n.Lhs, func(e ast.Expr) bool { return assignedPackageVariable(f, pkgVars, local, e) }) {
						out = append(out, n)
					}
				case *ast.IncDecStmt:
					if assignedPackageVariable(f, pkgVars, local, n.X) {
						out = append(out, n)
					}
				}
				return true
			})
		}
		return out
	}
}

var testsleepAllowed = map[string]int{
	"cmd/pluxy/account_test.go":                      3,
	"cmd/pluxy/extcommand_unix_test.go":              1,
	"cmd/pluxy/setupwalk_test.go":                    4,
	"conformance/events_test.go":                     1,
	"conformance/hooks_test.go":                      1,
	"conformance/routes_test.go":                     1,
	"e2e/attach_test.go":                             1,
	"e2e/clienterrors_test.go":                       2,
	"e2e/codexmodels_test.go":                        1,
	"e2e/commands_test.go":                           1,
	"e2e/credentials_test.go":                        3,
	"e2e/firstuse_test.go":                           1,
	"e2e/health_test.go":                             1,
	"e2e/hooks_test.go":                              2,
	"e2e/interactions_test.go":                       1,
	"e2e/keepalive_test.go":                          1,
	"e2e/lifecycle_test.go":                          2,
	"e2e/logs_test.go":                               1,
	"e2e/manageaccounts_test.go":                     1,
	"e2e/panelcore_demo_test.go":                     1,
	"e2e/payload_ws_test.go":                         1,
	"e2e/requestlog_test.go":                         1,
	"e2e/requests_test.go":                           1,
	"e2e/responses_ws_test.go":                       1,
	"e2e/setup_test.go":                              1,
	"e2e/timeouts_test.go":                           3,
	"e2e/windowstart_test.go":                        1,
	"extensions/antigravity/antigravity_test.go":     1,
	"extensions/antigravity/grounding_links_test.go": 1,
	"extensions/codex/login_test.go":                 1,
	"extensions/devin/devin_test.go":                 1,
	"extensions/gemini/vertex_test.go":               1,
	"internal/core/catalog_test.go":                  4,
	"internal/core/events_test.go":                   1,
	"internal/core/managementkeyfile_test.go":        2,
	"internal/core/packageevents_test.go":            1,
	"internal/core/pieces_test.go":                   1,
	"internal/core/setup_test.go":                    2,
	"internal/core/setupimport_test.go":              1,
	"internal/core/setupswitch_test.go":              1,
	"internal/core/updates_test.go":                  8,
	"internal/cred/manager_test.go":                  2,
	"internal/daycount/daycount_test.go":             1,
	"internal/hooks/status_test.go":                  1,
	"internal/hooks/tap_test.go":                     1,
	"internal/host/attach_test.go":                   4,
	"internal/host/checked_test.go":                  2,
	"internal/host/command_test.go":                  2,
	"internal/host/hookpool_test.go":                 7,
	"internal/host/host_test.go":                     4,
	"internal/host/hostcalls_test.go":                1,
	"internal/host/limits_test.go":                   1,
	"internal/host/managed_test.go":                  1,
	"internal/host/uidata_test.go":                   1,
	"internal/host/watchdog_test.go":                 3,
	"internal/packages/packages_test.go":             1,
	"internal/route/models_test.go":                  2,
	"internal/routers/routers_test.go":               1,
	"internal/server/endpoint_test.go":               3,
	"internal/server/keepalive_test.go":              8,
	"internal/server/requests_test.go":               1,
	"management/eventsclient_test.go":                1,
	"protocol/redact_body_test.go":                   1,
	"sdk/attach_test.go":                             2,
	"sdk/capture_test.go":                            1,
	"sdk/hook_test.go":                               1,
	"sdk/host_test.go":                               3,
	"sdk/route_test.go":                              1,
	"sdk/sdk_test.go":                                3,
	"sdk/session_review_test.go":                     1,
	"sdk/session_turns_test.go":                      3,
	"sdk/timeouts_test.go":                           4,
}

var parallelglobalsAllowed = map[string]int{
	"corpus/corpus_test.go":         1,
	"e2e/chat_test.go":              1,
	"internal/core/catalog_test.go": 2,
}
