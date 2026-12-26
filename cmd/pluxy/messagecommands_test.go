package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var commandInParentheses = regexp.MustCompile(`\((pluxy [a-z][^()]*)\)`)

func commandsStarting(word string) []string {
	var out []string
	for _, c := range commands {
		if strings.Fields(c.words)[0] == word {
			out = append(out, c.words)
		}
	}
	return out
}

func beforeVerb(words []string) []string {
	cmd, rest := find(words)
	if cmd != nil && len(rest) > 0 && strings.HasSuffix(rest[0], "s") {
		return words[:len(words)-len(rest)]
	}
	return words
}

func TestCommandsInMessagesExist(t *testing.T) {
	root := repoRoot(t)
	checked := 0
	for _, dir := range []string{"cmd/pluxy", "internal", "extensions"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				text, _ := strconv.Unquote(lit.Value)
				for _, m := range commandInParentheses.FindAllStringSubmatch(text, -1) {
					u, ok := parsePluxyUse(m[1])
					if !ok || len(commandsStarting(u.words[0])) == 0 {
						continue
					}
					checked++
					u.words = beforeVerb(u.words)
					if msg := checkPluxyUse(u); msg != "" {
						t.Errorf("%s: %s\n\tin: %s", fset.Position(lit.Pos()), msg, m[1])
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked < 20 {
		t.Errorf("checked %d commands in messages: the sources are not read whole", checked)
	}
}
