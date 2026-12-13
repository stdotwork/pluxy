//go:build windows

package host

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"syscall"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const wsaeConnRefused = syscall.Errno(10061)

func ownedByMe(dir string, _ fs.FileInfo) bool {
	f, err := private.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	mine, err := private.OwnedByMe(f)
	return err == nil && mine
}

func makeFallbackDir(base string) (string, error) {
	for range 100 {
		n, err := rand.Int(rand.Reader, big.NewInt(1<<32))
		if err != nil {
			return "", err
		}
		dir := filepath.Join(base, extDirPrefix+n.String())
		if _, err := os.Lstat(dir); err == nil {
			continue
		}
		f, err := private.Dir{Path: dir}.Open(true)
		if err != nil {
			return "", err
		}
		f.Close()
		return dir, nil
	}
	return "", errors.New("could not find an unused folder name")
}

func fallbackBase() string {
	if p := os.Getenv("PUBLIC"); p != "" {
		return p
	}
	if d := os.Getenv("SystemDrive"); d != "" {
		return d + `\Users\Public`
	}
	return ""
}

func refused(err error) bool {
	return errors.Is(err, wsaeConnRefused)
}
