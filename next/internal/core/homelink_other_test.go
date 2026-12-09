//go:build !windows

package core

import (
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func homeByAnotherPath(t *testing.T) (home, real string) {
	t.Helper()
	real = t.TempDir()
	home = filepath.Join(t.TempDir(), "home")
	testenv.Symlink(t, real, home)
	return home, real
}
