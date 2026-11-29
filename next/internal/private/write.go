package private

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

type WriteOptions struct {
	Mode       fs.FileMode
	AccessFrom string
	NoReplace  bool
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
	if err := tmp.Sync(); err != nil {
		return err
	}
	placed = true
	if err := tmp.Close(); err != nil {
		return err
	}
	if o.NoReplace {
		if err = root.Link(tmpName, name); err != nil {
			return err
		}
		_ = root.Remove(tmpName)
	} else if err = root.Rename(tmpName, name); err != nil {
		return err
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
