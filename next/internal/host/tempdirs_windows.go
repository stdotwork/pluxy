//go:build windows

package host

import (
	"errors"
	"io/fs"
	"os"
	"syscall"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const wsaeConnRefused = syscall.Errno(10061)

func ownedByMe(dir string, _ fs.FileInfo) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	mine, err := private.OwnedByMe(f)
	return err == nil && mine
}

func refused(err error) bool {
	return errors.Is(err, wsaeConnRefused)
}
