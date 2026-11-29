package lint

import (
	"go/ast"
	"slices"
	"testing"
)

func init() {
	rules = append(rules, rule{
		name: "atomicwrite",
		fix:  "a file written in place or by a hand-made temporary file and rename can be lost or cut short: use private.Write or private.WritePath (next/internal/private)",
		exempt: []string{
			"internal/private", "cmd/pluxy-bench", "cmd/pluxy-pack", "cmd/pluxy-commentcheck", "e2e", "corpus", "conformance",
		},
		allowed:  atomicwriteAllowed,
		minFiles: 300,
		find:     handWrittenWrites,
	})
}

func handWrittenWrites(f *source) []ast.Node {
	var out []ast.Node
	ast.Inspect(f.file, func(n ast.Node) bool {
		pkg, fn, _ := f.call(n)
		switch {
		case pkg == "os" && (fn == "CreateTemp" || fn == "Rename" || fn == "WriteFile"),
			pkg == "github.com/stdotwork/pluxy/next/internal/private" && fn == "CreateTemp":
			out = append(out, n)
		}
		return true
	})
	return out
}

var atomicwriteAllowed = map[string]int{
	"internal/catalogue/catalogue.go": 2,
	"internal/configdoc/redact.go":    1,
	"internal/core/manageconfig.go":   1,
	"internal/core/routingstate.go":   3,
	"internal/core/setup_connect.go":  1,
	"internal/cred/file.go":           1,
	"internal/packages/state.go":      2,
	"internal/server/requestlog.go":   1,
	"internal/usage/disk.go":          1,
}

func TestAtomicwriteRuleFindsTheHandWrittenForms(t *testing.T) {
	r := rule{name: "atomicwrite", find: handWrittenWrites}
	code := `package x
import (
	"os"
	"github.com/stdotwork/pluxy/next/internal/private"
)
func f(root *os.Root) {
	tmp, _ := os.CreateTemp(dir, ".state-*.tmp")
	os.Rename(tmp.Name(), path)
	os.WriteFile(path, b, 0o600)
	t2, name, _ := private.CreateTemp(root, dir, ".x-")
	private.WritePath(path, b, private.WriteOptions{})
	os.ReadFile(path)
}
`
	want := []string{
		`os.CreateTemp(dir, ".state-*.tmp")`,
		`os.Rename(tmp.Name(), path)`,
		`os.WriteFile(path, b, 0o600)`,
		`private.CreateTemp(root, dir, ".x-")`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}
