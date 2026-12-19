package core

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/stdotwork/pluxy/next/management"
)

const (
	stateNotConfigured = management.ClientStateNotConfigured
	stateConfigured    = management.ClientStateConfigured
	stateNeedsUpdate   = management.ClientStateNeedsUpdate
	stateRefused       = management.ClientStateRefused
	stateUnchecked     = management.ClientStateUnchecked
)

var errNoFile = errors.New("no file")

func clientConfigPath(dir, name string) string {
	path := filepath.Join(dir, name)
	if (name != "opencode.jsonc" && name != "kilo.jsonc") || !filepath.IsAbs(dir) {
		return path
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		plain := strings.TrimSuffix(path, "c")
		if _, err := os.Lstat(plain); err == nil {
			return plain
		}
	}
	return path
}

func ompFile(dir string, legacy string, names ...string) (name string, unmigrated bool) {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return n, false
		}
	}
	_, err := os.Stat(filepath.Join(dir, legacy))
	return names[0], err == nil
}
