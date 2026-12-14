package core

import (
	"errors"
	"os"
	"path/filepath"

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

func ompFile(dir string, legacy string, names ...string) (name string, unmigrated bool) {
	for _, n := range names {
		if _, err := os.Stat(filepath.Join(dir, n)); err == nil {
			return n, false
		}
	}
	_, err := os.Stat(filepath.Join(dir, legacy))
	return names[0], err == nil
}
