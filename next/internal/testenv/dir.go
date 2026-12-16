package testenv

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

var programRoot = sync.OnceValues(func() (string, error) {
	return os.MkdirTemp("", "pluxy-testenv-")
})

func Dir(t testing.TB) string {
	t.Helper()
	root, err := programRoot()
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(root, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { removeTree(dir) })
	return dir
}

func inDir(dir string) bool {
	root, err := programRoot()
	if err != nil {
		return false
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func Run(m *testing.M) int {
	code := m.Run()
	if root, err := programRoot(); err == nil {
		if left := removeTree(root); len(left) > 0 {
			fmt.Fprintf(os.Stderr, "testenv: %d temporary files stay under %s, held by another process: %s\n", len(left), root, left[0])
		}
	}
	return code
}

func removeTree(root string) []string {
	var paths []string
	_ = filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err == nil {
			paths = append(paths, path)
		}
		return nil
	})
	var left []string
	for _, path := range slices.Backward(paths) {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			left = append(left, path)
		}
	}
	return left
}
