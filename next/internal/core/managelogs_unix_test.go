//go:build !windows

package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/logfile"
)

func mainLogCannotBeEmptied(t *testing.T, c *Core, logsDir string) {
	t.Helper()
	realDir := logsDir + ".real"
	if err := os.Rename(logsDir, realDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logsDir, []byte("block"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _ = c.logs.Write([]byte(strings.Repeat("x", logfile.MaxFileSize) + "\n"))

	if err := os.Remove(logsDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(realDir, logsDir); err != nil {
		t.Fatal(err)
	}

	mainPath := filepath.Join(logsDir, logfile.Main)
	if err := os.Remove(mainPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(mainPath, 0o700); err != nil {
		t.Fatal(err)
	}
}
