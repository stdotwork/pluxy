//go:build unix

package host

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

func ownedByMe(_ string, fi fs.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	return ok && int(st.Uid) == os.Getuid()
}

func refused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}
