package packages

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/stdotwork/pluxy/next/internal/host"
)

func hashPackage(src, shown string) (string, error) {
	return copyPackage(src, shown, "")
}

func copyPackage(src, shown, dst string) (string, error) {
	if fi, err := os.Stat(src); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%w: %s is not a folder", ErrRefused, shown)
	}
	from, err := os.OpenRoot(src)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrRefused, err)
	}
	defer from.Close()
	if fi, err := from.Lstat(host.ManifestFile); err != nil || !fi.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %s is not a package: it has no %s at its top", ErrRefused, shown, host.ManifestFile)
	}
	var to *os.Root
	if dst != "" {
		if err := os.Mkdir(dst, 0o755); err != nil {
			return "", err
		}
		if to, err = os.OpenRoot(dst); err != nil {
			return "", err
		}
		defer to.Close()
	}
	h := sha256.New()
	var total int64
	entries := 0
	err = fs.WalkDir(from.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("%w: %s: %v", ErrRefused, name, err)
		}
		if name == "." {
			return nil
		}
		if d.IsDir() && path.Base(name) == ".git" {
			return fs.SkipDir
		}
		if entries++; entries > maxEntries {
			return fmt.Errorf("%w: the folder has more than %d entries", ErrRefused, maxEntries)
		}
		local := filepath.FromSlash(name)
		if d.IsDir() {
			fmt.Fprintf(h, "d %s\n", name)
			if to == nil {
				return nil
			}
			return to.MkdirAll(local, 0o755)
		}
		fi, err := from.Stat(local)
		switch {
		case err != nil && d.Type()&fs.ModeSymlink != 0:
			return fmt.Errorf("%w: %s is a link that leaves the package folder", ErrRefused, name)
		case err != nil:
			return fmt.Errorf("%w: %s: %v", ErrRefused, name, err)
		case !fi.Mode().IsRegular():
			return fmt.Errorf("%w: %s is not a regular file or folder; packages hold only files and folders", ErrRefused, name)
		}
		total += fi.Size()
		if total > maxUnpacked {
			return fmt.Errorf("%w: the folder holds more than %d bytes", ErrRefused, maxUnpacked)
		}
		mode := fs.FileMode(0o644)
		if fi.Mode()&0o111 != 0 {
			mode = 0o755
		}
		fmt.Fprintf(h, "f %s %o %d\n", name, mode, fi.Size())
		return copyFile(from, to, local, mode, fi.Size(), h)
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyFile(from, to *os.Root, name string, mode fs.FileMode, size int64, h io.Writer) error {
	in, err := from.Open(name)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrRefused, filepath.ToSlash(name), err)
	}
	defer in.Close()
	var w io.Writer = h
	var out *os.File
	if to != nil {
		if out, err = to.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrRefused, filepath.ToSlash(name), err)
		}
		w = io.MultiWriter(out, h)
	}
	n, err := io.Copy(w, io.LimitReader(in, size+1))
	if out != nil {
		if cerr := out.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil && n != size {
		err = errors.New("it changed while it was copied")
	}
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrRefused, filepath.ToSlash(name), err)
	}
	return nil
}
