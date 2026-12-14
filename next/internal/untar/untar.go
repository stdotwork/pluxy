package untar

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/stdotwork/pluxy/next/internal/private"
)

const entryOverhead = 4 << 10

type Options struct {
	Prefix     string
	ExactName  string
	MaxBytes   int64
	MaxEntries int
}

type Refusal struct{ Why string }

func (r *Refusal) Error() string { return r.Why }

func refuse(format string, args ...any) error {
	return &Refusal{Why: fmt.Sprintf(format, args...)}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func entryName(raw string) string {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(raw, "./"), "/")
	if trimmed == "" {
		trimmed = "."
	}
	if strings.Contains(trimmed, `\`) || !filepath.IsLocal(filepath.FromSlash(trimmed)) {
		return ""
	}
	return path.Clean(trimmed)
}

func Unpack(ctx context.Context, archive, into string, o Options) error {
	if err := unpack(ctx, archive, into, o); err != nil {
		return cmp.Or(ctx.Err(), err)
	}
	return nil
}

func unpack(ctx context.Context, archive, into string, o Options) error {
	f, err := private.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	root, err := os.OpenRoot(into)
	if err != nil {
		return err
	}
	defer root.Close()
	gz, err := gzip.NewReader(ctxReader{ctx, f})
	if err != nil {
		return refuse("the archive is not gzip-compressed: %v", err)
	}
	stream := &io.LimitedReader{R: gz, N: o.MaxBytes + int64(o.MaxEntries)*entryOverhead}
	tooBig := refuse("the archive unpacks to more than %d bytes", o.MaxBytes)
	tr := tar.NewReader(stream)
	var total int64
	for entries := 0; ; entries++ {
		h, err := tr.Next()
		if stream.N <= 0 {
			return tooBig
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return refuse("the archive is not a valid tar file: %v", err)
		}
		if h.Typeflag != tar.TypeReg && h.Size != 0 {
			return refuse("the archive entry %q is not a file but carries %d bytes", h.Name, h.Size)
		}
		if entries >= o.MaxEntries {
			return refuse("the archive has more than %d entries", o.MaxEntries)
		}
		name := entryName(h.Name)
		if name == "" {
			return refuse("the archive entry %q leaves the package folder", h.Name)
		}
		if o.Prefix != "" {
			if name == o.Prefix {
				name = "."
			} else if rel, ok := strings.CutPrefix(name, o.Prefix+"/"); ok {
				name = rel
			} else {
				return refuse("the archive entry %q is outside the folder %s", h.Name, o.Prefix)
			}
		}
		if name == "." && h.Typeflag == tar.TypeDir {
			continue
		}
		if o.ExactName != "" && name != o.ExactName && strings.EqualFold(name, o.ExactName) {
			return refuse("the archive entry %q differs from %s only in case; name it %s", h.Name, o.ExactName, o.ExactName)
		}
		local := filepath.FromSlash(name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(local, 0o755); err != nil {
				return refuse("the archive entry %q: %v", h.Name, err)
			}
		case tar.TypeReg:
			total += h.Size
			if h.Size < 0 || total > o.MaxBytes {
				return tooBig
			}
			if err := root.MkdirAll(filepath.Dir(local), 0o755); err != nil {
				return refuse("the archive entry %q: %v", h.Name, err)
			}
			mode := fs.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			out, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return refuse("the archive entry %q: %v", h.Name, err)
			}
			n, err := io.Copy(out, io.LimitReader(tr, h.Size))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if stream.N <= 0 {
				return tooBig
			}
			if err != nil || n != h.Size {
				return refuse("the archive entry %q is cut short: %v", h.Name, err)
			}
		default:
			return refuse("the archive entry %q is not a regular file or folder; archives hold only files and folders", h.Name)
		}
	}
}
