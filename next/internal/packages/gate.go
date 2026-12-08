package packages

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/internal/host"
)

const maxGateManifest = 1 << 20

const UnverifiedNotice = "No key pluxy trusts has marked this package as verified. If it runs a program, that program runs on this computer as you: " +
	"it can read your files, including every account's sign-in and pluxy's local key, which lets it manage pluxy as you do, and it sees the requests pluxy sends it. " +
	"Install it only if you trust where it comes from."

var ErrUnverified = errors.New("unverified")

type Gate struct {
	ID          string   `json:"id,omitempty"`
	Version     string   `json:"version,omitempty"`
	Source      Source   `json:"source"`
	Title       string   `json:"title,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Kinds       []string `json:"kinds,omitempty"`
	Permissions []string `json:"permissions"`
	SHA256      string   `json:"sha256,omitempty"`
	Size        int64    `json:"size,omitempty"`
	Tier        string   `json:"tier"`
	KeyID       string   `json:"key_id,omitempty"`
	SignedBy    string   `json:"signed_by,omitempty"`
	Notice      string   `json:"notice"`
}

type UnverifiedError struct {
	Gate Gate
}

func (e *UnverifiedError) Error() string {
	what := cmp.Or(e.Gate.ID, "the package")
	if e.Gate.Version != "" {
		what += " " + e.Gate.Version
	}
	why := "no key core trusts signed it"
	switch {
	case e.Gate.SignedBy != "":
		why = "the key " + e.Gate.SignedBy + " signed its registry, but the registry does not mark this package as verified"
	case e.Gate.KeyID != "":
		why = "it is signed by the key " + e.Gate.KeyID + ", which core does not trust"
	}
	return fmt.Sprintf("%s from %s is unverified (%s): install it only with allow_unverified. %s", what, e.Gate.Source.String(), why, e.Gate.Notice)
}

func (e *UnverifiedError) Is(target error) bool { return target == ErrUnverified }

func unverified(src Source, id, version string) *UnverifiedError {
	return &UnverifiedError{Gate: Gate{ID: id, Version: version, Source: src.Redacted(), Permissions: []string{}, Tier: TierUnverified, Notice: UnverifiedNotice}}
}

func (s Source) FromIndex() bool {
	return s.Kind == SourceRegistry || s.Kind == SourceURL || s.Kind == SourceGitHub
}

func sameWords(a, b []string) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

func missingPermissions(asked, listed []string) []string {
	var out []string
	for _, p := range asked {
		if !slices.Contains(listed, p) && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func (g *Gate) describe(manifest []byte) {
	m, err := host.ParseManifest(manifest, "")
	if err != nil {
		return
	}
	g.ID, g.Version, g.Title, g.Summary, g.Kinds = m.ID, m.Version, m.Title, m.Summary, m.Kinds()
	g.Permissions = append([]string{}, m.AllPermissions()...)
}

func (g *Gate) describeDir(dir, shown string) error {
	sum, err := hashPackage(dir, shown)
	if err != nil {
		return err
	}
	g.SHA256 = sum
	if raw := readFolderManifest(dir); raw != nil {
		g.describe(raw)
	}
	return nil
}

func readFolderManifest(dir string) []byte {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close()
	if fi, err := root.Lstat(host.ManifestFile); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := root.Open(host.ManifestFile)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, err := bounded.ReadAll(f, maxGateManifest)
	if err != nil {
		return nil
	}
	return b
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

func readArchiveManifest(ctx context.Context, path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, ctx.Err()
	}
	defer f.Close()
	gz, err := gzip.NewReader(ctxReader{ctx, f})
	if err != nil {
		return nil, ctx.Err()
	}
	tr := tar.NewReader(&io.LimitedReader{R: gz, N: maxUnpacked + maxEntries*tarEntryOverhead})
	for entries := 0; entries < maxEntries; entries++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		h, err := tr.Next()
		if err != nil {
			return nil, ctx.Err()
		}
		if name, _ := archiveEntryName(h.Name); h.Typeflag != tar.TypeReg || name != host.ManifestFile {
			continue
		}
		if h.Size > maxGateManifest {
			return nil, nil
		}
		b, err := bounded.ReadAll(tr, h.Size)
		if err != nil || int64(len(b)) != h.Size {
			return nil, ctx.Err()
		}
		return b, nil
	}
	return nil, nil
}
