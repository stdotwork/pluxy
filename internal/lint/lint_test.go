package lint

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

type rule struct {
	name     string
	fix      string
	exempt   []string
	allowed  map[string]int
	minFiles int
	find     func(f *source) []ast.Node
}

type source struct {
	path    string
	fset    *token.FileSet
	file    *ast.File
	imports map[string]string
}

type site struct {
	path string
	line int
	text string
}

var skippedDirs = []string{"archive", "ui", "desktop", "coding-tools", "dist", "testdata", "node_modules", "internal/lint"}

func moduleRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func parseTree(t *testing.T, root string) []*source {
	t.Helper()
	var out []*source
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := filepath.ToSlash(strings.TrimPrefix(strings.TrimPrefix(p, root), string(filepath.Separator)))
		if d.IsDir() {
			skip := slices.Contains(skippedDirs, rel) || slices.Contains(skippedDirs, d.Name()) ||
				strings.HasPrefix(d.Name(), ".") || strings.HasPrefix(rel, "dist-core-")
			if rel != "" && skip {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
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
		if !strings.HasSuffix(src.file.Name.Name, "test") {
			out = append(out, src)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func parseSource(rel, filename string, text any) (*source, error) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, text, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	s := &source{path: rel, fset: fset, file: f, imports: map[string]string{}}
	for _, spec := range f.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		s.imports[name] = p
	}
	return s, nil
}

func (s *source) call(n ast.Node) (pkg, fn string, call *ast.CallExpr) {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return "", "", nil
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", "", nil
	}
	id, ok := sel.X.(*ast.Ident)
	if !ok {
		return "", "", nil
	}
	p, ok := s.imports[id.Name]
	if !ok {
		return "", "", nil
	}
	return p, sel.Sel.Name, call
}

func stringLit(e ast.Expr) (string, bool) {
	lit, ok := e.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	v, err := strconv.Unquote(lit.Value)
	return v, err == nil
}

func (r rule) applies(rel string) bool {
	return !slices.ContainsFunc(r.exempt, func(dir string) bool { return rel == dir || strings.HasPrefix(rel, dir+"/") })
}

func (r rule) sites(files []*source) []site {
	var out []site
	for _, f := range files {
		if !r.applies(f.path) {
			continue
		}
		for _, n := range r.find(f) {
			pos := f.fset.Position(n.Pos())
			var b strings.Builder
			if err := printer.Fprint(&b, f.fset, n); err != nil {
				b.WriteString(err.Error())
			}
			out = append(out, site{path: f.path, line: pos.Line, text: b.String()})
		}
	}
	return out
}

func (r rule) check(files []*source) []string {
	byFile := map[string][]site{}
	for _, s := range r.sites(files) {
		byFile[s.path] = append(byFile[s.path], s)
	}
	var problems []string
	for _, p := range slices.Sorted(maps.Keys(byFile)) {
		got, allowed := len(byFile[p]), r.allowed[p]
		if got > allowed {
			for _, s := range byFile[p] {
				problems = append(problems, fmt.Sprintf("%s:%d: %s: %s", s.path, s.line, s.text, r.fix))
			}
			problems = append(problems, fmt.Sprintf("%s has %d of these and the %s allowlist lets it have %d", p, got, r.name, allowed))
		}
		if got < allowed {
			problems = append(problems, fmt.Sprintf("%s has %d of these now: lower its entry in the %s allowlist from %d to %d (the list may only shrink)", p, got, r.name, allowed, got))
		}
	}
	for p := range r.allowed {
		if len(byFile[p]) == 0 {
			problems = append(problems, fmt.Sprintf("%s has none of these now: take it out of the %s allowlist", p, r.name))
		}
	}
	slices.Sort(problems)
	return problems
}

var rules []rule

func TestRules(t *testing.T) {
	files := parseTree(t, moduleRoot(t))
	if len(files) < 300 {
		t.Fatalf("parsed %d Go files: the walk does not read the module whole", len(files))
	}
	if len(rules) == 0 {
		t.Fatal("no rules registered")
	}
	for _, r := range rules {
		t.Run(r.name, func(t *testing.T) {
			checked := 0
			for _, f := range files {
				if r.applies(f.path) {
					checked++
				}
			}
			if checked < r.minFiles {
				t.Fatalf("checked %d files, want at least %d", checked, r.minFiles)
			}
			for _, p := range r.check(files) {
				t.Error(p)
			}
		})
	}
}

func findIn(t *testing.T, r rule, code string) []string {
	t.Helper()
	src, err := parseSource("x/x.go", "x.go", code)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, s := range r.sites([]*source{src}) {
		out = append(out, s.text)
	}
	return out
}

func TestCheckReportsGrowthAndShrinkage(t *testing.T) {
	r := rule{
		name: "demo",
		fix:  "use the helper",
		find: func(f *source) []ast.Node {
			var out []ast.Node
			ast.Inspect(f.file, func(n ast.Node) bool {
				if pkg, fn, call := f.call(n); pkg == "os" && fn == "Exit" {
					out = append(out, call)
				}
				return true
			})
			return out
		},
	}
	two, err := parseSource("a/a.go", "a.go", "package a\nimport \"os\"\nfunc f() { os.Exit(1); os.Exit(2) }\n")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		allowed map[string]int
		want    []string
	}{
		{map[string]int{"a/a.go": 2}, nil},
		{map[string]int{"a/a.go": 1}, []string{"a/a.go has 2 of these and the demo allowlist lets it have 1", "a/a.go:3: os.Exit(1): use the helper", "a/a.go:3: os.Exit(2): use the helper"}},
		{map[string]int{"a/a.go": 3}, []string{"a/a.go has 2 of these now: lower its entry in the demo allowlist from 3 to 2 (the list may only shrink)"}},
		{map[string]int{"a/a.go": 2, "b/b.go": 1}, []string{"b/b.go has none of these now: take it out of the demo allowlist"}},
	} {
		r.allowed = c.allowed
		if got := r.check([]*source{two}); !slices.Equal(got, c.want) {
			t.Errorf("allowed %v: got %q, want %q", c.allowed, got, c.want)
		}
	}
	r.exempt = []string{"a"}
	r.allowed = nil
	if got := r.check([]*source{two}); got != nil {
		t.Errorf("exempt folder still checked: %q", got)
	}
}
