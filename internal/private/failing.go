package private

import (
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

type FailingFolder struct {
	Path string
	Err  error
}

var failing struct {
	sync.Mutex
	folders map[string]error
}

const probeSize = 8 << 10

func noteWrite(dir string, err error) {
	if errors.Is(err, fs.ErrExist) {
		return
	}
	dir = filepath.Clean(dir)
	failing.Lock()
	defer failing.Unlock()
	if err == nil {
		delete(failing.folders, dir)
		return
	}
	if failing.folders == nil {
		failing.folders = map[string]error{}
	}
	failing.folders[dir] = err
}

func Failing(under ...string) []FailingFolder {
	failing.Lock()
	folders := []string{}
	for dir := range failing.folders {
		if slices.ContainsFunc(under, func(u string) bool { return within(filepath.Clean(u), dir) }) {
			folders = append(folders, dir)
		}
	}
	failing.Unlock()
	slices.Sort(folders)
	out := []FailingFolder{}
	for _, dir := range folders {
		if err := probe(dir); err != nil {
			out = append(out, FailingFolder{Path: dir, Err: err})
		}
	}
	return out
}

func within(parent, dir string) bool {
	return dir == parent || strings.HasPrefix(dir, strings.TrimSuffix(parent, string(filepath.Separator))+string(filepath.Separator))
}

func probe(dir string) error {
	root, err := Dir{Path: dir}.OpenRoot(false)
	if errors.Is(err, fs.ErrNotExist) {
		noteWrite(dir, nil)
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	tmp, name, err := CreateTemp(root, dir, ".probe-")
	if err == nil {
		_, err = tmp.Write(make([]byte, probeSize))
		if err == nil {
			err = tmp.Sync()
		}
		err = errors.Join(err, tmp.Close())
		removeTemp(root, dir, name, "")
	}
	noteWrite(dir, err)
	return err
}
