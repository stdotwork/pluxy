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
	leftoverAge  = time.Minute
)

var swept sync.Map

func sweepOnce(tmp string) {
	if _, done := swept.LoadOrStore(tmp, true); !done {
		sweepStale(tmp, time.Now())
	}
}

func sweepStale(tmp string, now time.Time) {
	removeDead(tmp, now, staleDirAge)
}

func RemoveLeftovers(bases ...string) []string {
	var removed []string
	for _, base := range bases {
		removed = append(removed, removeDead(base, time.Now(), leftoverAge)...)
	}
	return removed
}

func removeDead(tmp string, now time.Time, age time.Duration) []string {
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return nil
	}
	var removed []string
	for _, de := range entries {
		dir := filepath.Join(tmp, de.Name())
		if madeByMkdirTemp(de.Name()) && deadDir(dir, now, age) && os.RemoveAll(dir) == nil {
			removed = append(removed, dir)
		}
	}
	return removed
}

func madeByMkdirTemp(name string) bool {
	rest, ok := strings.CutPrefix(name, extDirPrefix)
	return ok && rest != "" && strings.Trim(rest, "0123456789") == ""
}

func deadDir(dir string, now time.Time, age time.Duration) bool {
	fi, err := os.Lstat(dir)
	if err != nil || !fi.IsDir() || !ownedByMe(dir, fi) || now.Sub(fi.ModTime()) < age {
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
