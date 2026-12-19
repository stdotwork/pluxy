package lint

import (
	"go/ast"
	"slices"
	"testing"
)

func init() {
	rules = append(rules, rule{
		name: "sharedread",
		fix:  "on Windows a file opened with os.Open or os.ReadFile stops core replacing it, and opening it while core replaces it fails: use private.Open or private.ReadFile (internal/private)",
		exempt: []string{
			"internal/private", "cmd/pluxy-bench", "cmd/pluxy-pack", "cmd/pluxy-commentcheck", "tests/e2e", "tests/corpus", "sdk/conformance",
		},
		minFiles: 300,
		find:     unsharedReads,
	})
}

func unsharedReads(f *source) []ast.Node {
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		if pkg, fn, _ := f.call(n); pkg == "os" && (fn == "Open" || fn == "ReadFile") {
			out = append(out, n)
		}
		return true
	})
	return out
}

func TestSharedreadRuleFindsTheOSReads(t *testing.T) {
	r := rule{name: "sharedread", find: unsharedReads}
	code := `package x
import (
	"os"
	"github.com/stdotwork/pluxy/internal/private"
)
func f(root *os.Root) {
	os.ReadFile(path)
	f, _ := os.Open(path)
	os.OpenFile(path, os.O_RDONLY, 0)
	private.ReadFile(path)
	private.Open(path)
	root.Open(name)
	os.ReadDir(dir)
}
`
	want := []string{
		`os.ReadFile(path)`,
		`os.Open(path)`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}
