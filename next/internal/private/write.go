package private

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

type WriteOptions struct {
	Mode        fs.FileMode
	AccessFrom  string
	NoReplace   bool
	NoSync      bool
	BeforePlace func() error
}

func Write(root *os.Root, dir, prefix, name string, data []byte, o WriteOptions) (err error) {
	if err := checkName(dir, name); err != nil {
		return err
	}
	tmp, tmpName, err := CreateTemp(root, dir, prefix)
	if err != nil {
		return err
	}
	placed := false
	defer func() {
		if !placed {
			tmp.Close()
		}
		if err != nil {
			_ = root.Remove(tmpName)
		}
	}()
	if n, err := tmp.Write(data); err != nil {
		return err
	} else if n != len(data) {
		return io.ErrShortWrite
	}
	if o.Mode != 0 && o.Mode != FileMode {
		if err := tmp.Chmod(o.Mode); err != nil {
			return err
		}
	}
	if o.AccessFrom != "" {
		if err := CopyAccess(o.AccessFrom, filepath.Join(dir, tmpName)); err != nil {
			return err
		}
	}
	if !o.NoSync {
		if err := tmp.Sync(); err != nil {
			return err
		}
	}
	placed = true
	if err := tmp.Close(); err != nil {
		return err
	}
	if o.BeforePlace != nil {
		if err = o.BeforePlace(); err != nil {
			return err
		}
	}
	if o.NoReplace {
		if err = root.Link(tmpName, name); err != nil {
			return err
		}
		_ = root.Remove(tmpName)
	} else if err = Rename(root, tmpName, name); err != nil {
		return err
	}
	if o.NoSync {
		return nil
	}
	return SyncDir(root)
}

func WritePath(path string, data []byte, o WriteOptions) error {
	dir, name := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	dir = filepath.Clean(dir)
	root, err := Dir{Path: dir}.OpenRoot(true)
	if err != nil {
		return err
	}
	defer root.Close()
	return Write(root, dir, "."+name+".tmp-", name, data, o)
}

var heldOpenWait = 2 * time.Second

func Rename(root *os.Root, from, to string) error {
	err := root.Rename(from, to)
	if err == nil || !heldOpen(err) || cannotBeReplaced(root, to) {
		return err
	}
	deadline := time.Now().Add(heldOpenWait)
	for wait := time.Millisecond; err != nil && heldOpen(err) && time.Now().Before(deadline); wait = min(2*wait, 100*time.Millisecond) {
		time.Sleep(wait)
		err = root.Rename(from, to)
	}
	return err
}

func cannotBeReplaced(root *os.Root, name string) bool {
	st, err := root.Lstat(name)
	return err == nil && (st.IsDir() || st.Mode().Perm()&0o200 == 0)
}
