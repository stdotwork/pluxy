package host

import (
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	extDirPrefix = "pluxy-ext-"
	extSocket    = "ext.sock"
	staleDirAge  = time.Hour
)

var swept sync.Map

func sweepOnce(tmp string) {
	if _, done := swept.LoadOrStore(tmp, true); !done {
		sweepStale(tmp, time.Now())
	}
}

func sweepStale(tmp string, now time.Time) {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return
	}
	for _, de := range entries {
		dir := filepath.Join(tmp, de.Name())
		if madeByMkdirTemp(de.Name()) && staleDir(dir, now) {
			_ = os.RemoveAll(dir)
		}
	}
}

func madeByMkdirTemp(name string) bool {
	rest, ok := strings.CutPrefix(name, extDirPrefix)
	return ok && rest != "" && strings.Trim(rest, "0123456789") == ""
}

func staleDir(dir string, now time.Time) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || !ownedByMe(dir, fi) || now.Sub(fi.ModTime()) < staleDirAge {
		return false
	}
	sock := filepath.Join(dir, extSocket)
	if _, err := os.Lstat(sock); err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	conn, err := net.DialTimeout("unix", sock, time.Second)
	if err == nil {
		conn.Close()
		return false
	}
	return refused(err)
}
