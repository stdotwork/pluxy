package packages

import (
	"archive/tar"
	"cmp"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/internal/private"
)

const Platform = runtime.GOOS + "/" + runtime.GOARCH

const (
	stagingDir = ".staging"
	trialDir   = ".trial"
)

type Installer struct {
	Dir         string
	Registries  []Registry
	Protocols   []int
	CoreVersion string
	Client      *http.Client
	GitHubURL   string
	GitFile     bool
	Verifier    Verifier
	Seen        func(from Source, ix *Index)
}

func (in *Installer) seen(from Source, ix *Index) {
	if in.Seen != nil && ix != nil {
		in.Seen(from, ix)
	}
}

const GitHubURL = "https://github.com"

type Request struct {
	Source          Source
	Version         string
	Upload          *Upload
	AllowUnverified bool
	ExpectSHA256    string
	Trial           bool
}

type Staged struct {
	Installed
	in     *Installer
	dir    string
	allow  bool
	expect string
	index  *Index
}

func (s *Staged) Index() *Index { return s.index }

type listing struct {
	protocols   []int
	platform    string
	permissions []string
	kinds       []string
	readsPrompt bool
	client      bool
	versioned   bool
}

func (in *Installer) Fetch(ctx context.Context, req Request) (*Staged, error) {
	src := req.Source
	if req.Upload != nil {
		src.Kind = SourceFile
	} else if err := src.Check(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrRefused, err)
	}
	if req.Version != "" && !host.ValidVersion(req.Version) {
		req.Upload.Discard()
		return nil, fmt.Errorf("%w: %q is not a valid version", ErrRefused, req.Version)
	}
	if !src.FromIndex() && !req.AllowUnverified {
		defer req.Upload.Discard()
		u := unverified(src, src.ID, req.Version)
		wrapErr := func(err error) error {
			return fmt.Errorf("%s: %w", (&Staged{Installed: Installed{ID: src.ID, Version: req.Version, Source: src}}).what(), err)
		}
		switch {
		case req.Upload != nil:
			u.Gate.SHA256, u.Gate.Size = req.Upload.sha256, req.Upload.size
			pkg := filepath.Join(req.Upload.dir, "pkg")
			if err := unpackPackage(ctx, req.Upload.path, pkg); err != nil {
				return nil, wrapErr(err)
			}
			if raw := readFolderManifest(pkg); raw != nil {
				u.Gate.describe(raw)
			}
		case src.Kind == SourceFolder:
			if err := u.Gate.describeDir(src.Path, src.Path); err != nil {
				return nil, wrapErr(err)
			}
		case src.Kind == SourceGit:
			dir, err := in.stage()
			if err != nil {
				return nil, wrapErr(err)
			}
			defer os.RemoveAll(dir)
			clone := filepath.Join(dir, "clone")
			commit, err := in.clone(ctx, src, clone)
			if err != nil {
				return nil, wrapErr(err)
			}
			if err := u.Gate.describeDir(clone, src.String()); err != nil {
				return nil, wrapErr(err)
			}
			u.Gate.Source.Commit = commit
		}
		return nil, u
	}
	dir := ""
	if req.Upload != nil {
		dir = req.Upload.dir
	} else {
		var err error
		if dir, err = in.stage(); err != nil {
			return nil, err
		}
	}
	s := &Staged{in: in, dir: dir, allow: req.AllowUnverified, expect: req.ExpectSHA256, Installed: Installed{ID: src.ID, Version: req.Version, Source: src, Tier: TierUnverified, Trial: req.Trial}}
	if err := s.fetch(ctx, req); err != nil {
		s.Discard()
		var changed *changedError
		if errors.As(err, &changed) {
			return nil, err
		}
		return nil, fmt.Errorf("%s: %w", s.what(), err)
	}
	s.Source.ID = s.ID
	if err := s.place(); err != nil {
		s.Discard()
		return nil, fmt.Errorf("%s: %w", s.what(), err)
	}
	return s, nil
}

func (s *Staged) place() error {
	for n := 1; ; n++ {
		s.Folder = folderName(s.Version, n)
		if _, err := os.Lstat(s.Dir(s.in.Dir)); errors.Is(err, fs.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
	}
}

type changedError struct{ msg string }

func (e *changedError) Error() string { return e.msg }

func (e *changedError) Is(target error) bool { return target == ErrConflict || target == ErrChanged }

func (s *Staged) what() string {
	id := s.ID
	if id == "" {
		id = "a package"
	}
	if s.Version != "" {
		id += " " + s.Version
	}
	return id + " from " + s.Source.String()
}

func (in *Installer) stage() (string, error) {
	staging := filepath.Join(in.Dir, stagingDir)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return "", err
	}
	if fi, err := os.Lstat(staging); err != nil || !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", staging)
	}
	return os.MkdirTemp(staging, "install-")
}

func (in *Installer) client() *http.Client {
	if in.Client != nil {
		return in.Client
	}
	return DefaultClient()
}

func (s *Staged) fetch(ctx context.Context, req Request) error {
	pkg := filepath.Join(s.dir, "pkg")
	switch s.Source.Kind {
	case SourceRegistry, SourceURL, SourceGitHub:
		return s.fromIndex(ctx, req.Version, pkg)
	case SourceFile:
		s.SHA256 = req.Upload.sha256
		if s.expect != "" && s.SHA256 != s.expect {
			return &changedError{"the uploaded package file is not the one you were shown: it changed after that. Nothing was installed; look at it again before installing"}
		}
		return s.fromArchive(ctx, req.Upload.path, pkg, nil)
	case SourceFolder:
		return s.fromFolder(s.Source.Path, pkg, s.expect)
	case SourceGit:
		clone := filepath.Join(s.dir, "clone")
		commit, err := s.in.clone(ctx, s.Source, clone)
		if err != nil {
			return err
		}
		s.Source.Commit = commit
		return s.fromFolder(clone, pkg, s.expect)
	}
	return fmt.Errorf("%w: source kind %q", ErrRefused, s.Source.Kind)
}

func (s *Staged) fromIndex(ctx context.Context, version, pkg string) error {
	client := s.in.client()
	reg, ix, err := s.in.index(ctx, client, s.Source)
	if err != nil {
		return err
	}
	if s.ID == "" {
		if len(ix.Packages) != 1 {
			return fmt.Errorf("%w: the release's index lists %d packages; name the one to install", ErrRefused, len(ix.Packages))
		}
		for id := range ix.Packages {
			s.ID = id
		}
	}
	if s.Source.Kind == SourceRegistry {
		s.Source.Registry, s.Registry = reg.Name, reg.Name
	}
	s.index = ix
	rel, art, platform, err := ix.pick(s.ID, version, s.in.Protocols, Platform, s.in.CoreVersion)
	if err != nil {
		return fmt.Errorf("registry %s: %w", reg.Name, err)
	}
	entry := ix.Packages[s.ID]
	if s.expect != "" && art.SHA256 != s.expect {
		return &changedError{fmt.Sprintf("registry %s now offers %s %s with other files than the ones you were shown. Nothing was installed; look at it again before installing", reg.Name, s.ID, rel.Version)}
	}
	s.Tier, s.Signer = ix.TierOf(s.ID)
	if s.Tier == TierUnverified && !s.allow {
		u := unverified(s.Source, s.ID, rel.Version)
		u.Gate.Title, u.Gate.Summary, u.Gate.Kinds = entry.Title, entry.Summary, entry.kinds()
		u.Gate.SHA256, u.Gate.Size = art.SHA256, art.Size
		if ix.trust.Signer == "" {
			u.Gate.KeyID = ix.trust.KeyID
		} else {
			u.Gate.SignedBy = ix.trust.Signer
		}
		if entry.Permissions != nil {
			u.Gate.Permissions = slices.Clone(entry.Permissions)
		}
		u.Gate.ReadsPrompt = ix.ReadsPrompt(entry)
		return u
	}
	loc, err := resolve(ix.Base(), art.URL)
	if err != nil {
		return fmt.Errorf("registry %s: %w", reg.Name, err)
	}
	s.Version, s.URL, s.SHA256 = rel.Version, loc, art.SHA256
	archive := filepath.Join(s.dir, "archive.tar.gz")
	if err := download(ctx, client, loc, art, archive); err != nil {
		return err
	}
	return s.fromArchive(ctx, archive, pkg, &listing{protocols: rel.Protocol, platform: platform, permissions: entry.Permissions, kinds: entry.Kinds, readsPrompt: ix.ReadsPrompt(entry), client: entry.clientOnly(), versioned: ix.RegistryVersion >= IndexVersion})
}

func (in *Installer) index(ctx context.Context, client *http.Client, src Source) (Registry, *Index, error) {
	switch src.Kind {
	case SourceURL:
		r := Registry{Name: RedactURL(src.URL), URL: src.URL}
		ix, err := ReadIndex(ctx, client, r, in.Verifier)
		in.seen(Source{Kind: SourceURL, URL: src.URL}, ix)
		return r, ix, err
	case SourceGitHub:
		base := cmp.Or(in.GitHubURL, GitHubURL)
		release := "latest/download"
		if src.Tag != "" {
			release = "download/" + url.PathEscape(src.Tag)
		}
		r := Registry{Name: "github:" + src.Repo, URL: strings.TrimSuffix(base, "/") + "/" + src.Repo + "/releases/" + release + "/index.json"}
		ix, err := ReadIndex(ctx, client, r, in.Verifier)
		in.seen(Source{Kind: SourceGitHub, Repo: src.Repo}, ix)
		return r, ix, err
	}
	if src.Registry != "" {
		i := slices.IndexFunc(in.Registries, func(r Registry) bool { return r.Name == src.Registry })
		if i < 0 {
			return Registry{}, nil, fmt.Errorf("%w: no registry named %q", ErrNotFound, src.Registry)
		}
		ix, err := ReadIndex(ctx, client, in.Registries[i], in.Verifier)
		in.seen(Source{Kind: SourceRegistry, Registry: in.Registries[i].Name}, ix)
		return in.Registries[i], ix, err
	}
	if len(in.Registries) == 0 {
		return Registry{}, nil, fmt.Errorf("%w: no registries are configured", ErrNotFound)
	}
	var errs []error
	for _, r := range in.Registries {
		ix, err := ReadIndex(ctx, client, r, in.Verifier)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		in.seen(Source{Kind: SourceRegistry, Registry: r.Name}, ix)
		if _, ok := ix.Packages[src.ID]; ok {
			return r, ix, nil
		}
	}
	if len(errs) > 0 {
		return Registry{}, nil, fmt.Errorf("no readable registry lists %s: %w", src.ID, errors.Join(errs...))
	}
	return Registry{}, nil, fmt.Errorf("%w: no registry lists %s", ErrNotFound, src.ID)
}

func download(ctx context.Context, client *http.Client, loc string, art Artifact, dst string) error {
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	got, err := fetchTo(ctx, client, loc, limits{whole: DownloadTimeout, max: art.Size}, f)
	if cerr := f.Close(); err == nil && cerr != nil {
		return cerr
	}
	var big tooLarge
	switch {
	case errors.As(err, &big):
		return fmt.Errorf("%w: the archive is more than %d bytes; the registry lists %d", ErrRefused, art.Size, art.Size)
	case err != nil:
		return err
	case got.size != art.Size:
		return fmt.Errorf("%w: the archive is %d bytes; the registry lists %d", ErrRefused, got.size, art.Size)
	case got.sha256 != art.SHA256:
		return fmt.Errorf("%w: the archive's SHA-256 digest is %s, not the %s the registry pins", ErrRefused, got.sha256, art.SHA256)
	}
	return nil
}

func (s *Staged) fromArchive(ctx context.Context, archive, pkg string, l *listing) error {
	if err := unpackPackage(ctx, archive, pkg); err != nil {
		return err
	}
	if err := os.Remove(archive); err != nil {
		return err
	}
	return s.check(pkg, l)
}

func (s *Staged) fromFolder(src, pkg, expect string) error {
	shown := src
	if s.Source.Kind == SourceGit {
		shown = s.Source.String()
	}
	sum, err := copyPackage(src, shown, pkg)
	if err != nil {
		return err
	}
	if expect != "" && sum != expect {
		return &changedError{fmt.Sprintf("the files in %s are not the ones you were shown: they changed after that. Nothing was installed; look at it again before installing", s.Source.String())}
	}
	s.SHA256 = sum
	return s.check(pkg, nil)
}

type Upload struct {
	dir, path, sha256 string
	size              int64
}

func (in *Installer) Receive(r io.Reader) (*Upload, error) {
	dir, err := in.stage()
	if err != nil {
		return nil, err
	}
	u := &Upload{dir: dir, path: filepath.Join(dir, "archive.tar.gz")}
	f, err := os.OpenFile(u.path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		u.Discard()
		return nil, err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, MaxArchive+1))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	switch {
	case err != nil:
		u.Discard()
		return nil, err
	case n > MaxArchive:
		u.Discard()
		return nil, tooLarge{loc: "the package file", max: MaxArchive}
	case n == 0:
		u.Discard()
		return nil, fmt.Errorf("%w: the package file is empty", ErrRefused)
	}
	u.sha256, u.size = hex.EncodeToString(h.Sum(nil)), n
	return u, nil
}

func (u *Upload) Discard() {
	if u != nil && u.dir != "" {
		os.RemoveAll(u.dir)
	}
}

func archiveEntryName(raw string) (name, local string) {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(raw, "./"), "/")
	if trimmed == "" {
		trimmed = "."
	}
	if strings.Contains(trimmed, `\`) || !filepath.IsLocal(filepath.FromSlash(trimmed)) {
		return "", ""
	}
	name = path.Clean(trimmed)
	return name, filepath.FromSlash(name)
}

func unpackPackage(ctx context.Context, archive, pkg string) error {
	if err := os.Mkdir(pkg, 0o755); err != nil {
		return err
	}
	if err := unpack(ctx, archive, pkg); err != nil {
		return cmp.Or(ctx.Err(), err)
	}
	if fi, err := os.Lstat(filepath.Join(pkg, host.ManifestFile)); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: the package has no %s at its top", ErrRefused, host.ManifestFile)
	}
	return nil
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

func unpack(ctx context.Context, path, dir string) error {
	f, err := private.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	gz, err := gzip.NewReader(ctxReader{ctx, f})
	if err != nil {
		return fmt.Errorf("%w: the archive is not gzip-compressed: %v", ErrRefused, err)
	}
	stream := &io.LimitedReader{R: gz, N: maxUnpacked + maxEntries*tarEntryOverhead}
	tooBig := fmt.Errorf("%w: the archive unpacks to more than %d bytes", ErrRefused, maxUnpacked)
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
			return fmt.Errorf("%w: the archive is not a valid tar file: %v", ErrRefused, err)
		}
		if h.Typeflag != tar.TypeReg && h.Size != 0 {
			return fmt.Errorf("%w: the archive entry %q is not a file but carries %d bytes", ErrRefused, h.Name, h.Size)
		}
		if entries >= maxEntries {
			return fmt.Errorf("%w: the archive has more than %d entries", ErrRefused, maxEntries)
		}
		name, local := archiveEntryName(h.Name)
		if local == "" {
			return fmt.Errorf("%w: the archive entry %q leaves the package folder", ErrRefused, h.Name)
		}
		if name == "." && h.Typeflag == tar.TypeDir {
			continue
		}
		if name != host.ManifestFile && strings.EqualFold(name, host.ManifestFile) {
			return fmt.Errorf("%w: the archive entry %q differs from %s only in case; name it %s", ErrRefused, h.Name, host.ManifestFile, host.ManifestFile)
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := root.MkdirAll(local, 0o755); err != nil {
				return fmt.Errorf("%w: the archive entry %q: %v", ErrRefused, h.Name, err)
			}
		case tar.TypeReg:
			total += h.Size
			if h.Size < 0 || total > maxUnpacked {
				return tooBig
			}
			if err := root.MkdirAll(filepath.Dir(local), 0o755); err != nil {
				return fmt.Errorf("%w: the archive entry %q: %v", ErrRefused, h.Name, err)
			}
			mode := fs.FileMode(0o644)
			if h.Mode&0o111 != 0 {
				mode = 0o755
			}
			// O_EXCL: an entry never replaces another (a duplicate name, or one that differs only
			// in case on a case-insensitive file system).
			out, err := root.OpenFile(local, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return fmt.Errorf("%w: the archive entry %q: %v", ErrRefused, h.Name, err)
			}
			n, err := io.Copy(out, io.LimitReader(tr, h.Size))
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if stream.N <= 0 {
				return tooBig
			}
			if err != nil || n != h.Size {
				return fmt.Errorf("%w: the archive entry %q is cut short: %v", ErrRefused, h.Name, err)
			}
		default:
			return fmt.Errorf("%w: the archive entry %q is not a regular file or folder; archives hold only files and folders", ErrRefused, h.Name)
		}
	}
}

func (s *Staged) check(dir string, l *listing) error {
	mpath := filepath.Join(dir, host.ManifestFile)
	if fi, err := os.Lstat(mpath); err != nil || !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: the package has no %s at its top", ErrRefused, host.ManifestFile)
	}
	raw, err := private.ReadFile(mpath)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrRefused, host.ManifestFile, err)
	}
	m, err := host.ParseManifest(raw, dir)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrRefused, host.ManifestFile, err)
	}
	names := "the source names"
	if l != nil {
		names = "the registry lists"
	}
	if (s.ID != "" && m.ID != s.ID) || (s.Version != "" && m.Version != s.Version) {
		return fmt.Errorf("%w: the manifest is for %s %s, not the %s %s %s", ErrRefused, m.ID, m.Version, cmp.Or(s.ID, m.ID), cmp.Or(s.Version, m.Version), names)
	}
	s.ID, s.Version = m.ID, m.Version
	if set, err := m.RuleSet(); err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	} else if set != nil {
		if err := set.Filter(); err != nil {
			return fmt.Errorf("%w: %v", ErrRefused, err)
		}
	}
	if want := m.Requirements().Core; !host.CoreSatisfies(s.in.CoreVersion, want) {
		return fmt.Errorf("%w: %s %s needs core %s or later; this core is %s", ErrRefused, m.ID, m.Version, want, s.in.CoreVersion)
	}
	if m.Runs() {
		if l != nil && len(l.protocols) == 0 {
			return fmt.Errorf("%w: the registry lists %s %s with no protocol, as a package with no program, but its manifest runs a program", ErrRefused, m.ID, m.Version)
		}
		if l != nil && l.platform == AnyPlatform {
			return fmt.Errorf("%w: %s %s runs a program, but the registry lists it under the platform %s, which is only for packages with no program", ErrRefused, m.ID, m.Version, AnyPlatform)
		}
		if !slices.ContainsFunc(m.Protocol, func(v int) bool { return slices.Contains(s.in.Protocols, v) }) {
			return fmt.Errorf("%w: the program speaks protocol %v; this core speaks %v", ErrRefused, m.Protocol, s.in.Protocols)
		}

		prog, err := m.Program()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrRefused, err)
		}
		if fi, err := os.Lstat(prog); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("%w: the package does not hold the program its manifest names for %s", ErrRefused, Platform)
		}
	} else if _, ok := m.AppTool(); ok {
		if l != nil && l.platform == AnyPlatform {
			return fmt.Errorf("%w: %s %s holds a program, but the registry lists it under the platform %s, which is only for packages with no program", ErrRefused, m.ID, m.Version, AnyPlatform)
		}
		if l != nil && !l.client {
			return fmt.Errorf("%w: %s %s is a coding-tool add-on, but its registry entry does not say its kind is %s alone", ErrRefused, m.ID, m.Version, KindClient)
		}
		prog, err := m.AppProgram()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrRefused, err)
		}
		if fi, err := os.Lstat(prog); err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("%w: the package does not hold the program its manifest names for %s", ErrRefused, Platform)
		}
	}
	if l != nil && l.versioned {
		if extra := missingPermissions(append(slices.Clone(m.Permissions), m.UIPermissions()...), l.permissions); len(extra) > 0 {
			return fmt.Errorf("%w: %s %s asks for the permissions %v, which its registry entry does not list", ErrRefused, m.ID, m.Version, extra)
		}
		if got := m.Kinds(); len(l.kinds) > 0 && !sameWords(got, l.kinds) {
			return fmt.Errorf("%w: %s %s adds %v, but its registry entry says %v", ErrRefused, m.ID, m.Version, got, l.kinds)
		}
	}
	if l != nil && m.ReadsPrompt() && !l.readsPrompt {
		return fmt.Errorf("%w: %s %s reads the text of your requests, which its registry entry does not say", ErrRefused, m.ID, m.Version)
	}
	if s.Fingerprint, err = host.Fingerprint(mpath); err != nil {
		return fmt.Errorf("%w: %v", ErrRefused, err)
	}
	return nil
}

func (s *Staged) Commit() (Installed, error) {
	root, err := os.OpenRoot(s.in.Dir)
	if err != nil {
		s.Discard()
		return Installed{}, err
	}
	defer root.Close()
	staged, err := filepath.Rel(s.in.Dir, filepath.Join(s.dir, "pkg"))
	if err != nil {
		s.Discard()
		return Installed{}, err
	}
	final := s.Installed.rel()
	err = root.MkdirAll(filepath.Dir(final), 0o755)
	if err == nil {
		err = private.Rename(root, staged, final)
	}
	if err != nil {
		s.Discard()
		return Installed{}, err
	}
	s.InstalledAt = time.Now().UTC()
	return s.Installed, nil
}

func (s *Staged) Keep() { s.Discard() }

func (s *Staged) Discard() {
	if s.dir != "" {
		os.RemoveAll(s.dir)
	}
}

func ClearStaging(dir string, keep ...string) error {
	staging := filepath.Join(dir, stagingDir)
	if len(keep) == 0 {
		return os.RemoveAll(staging)
	}
	entries, err := os.ReadDir(staging)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if path := filepath.Join(staging, e.Name()); !slices.Contains(keep, path) {
			if err := os.RemoveAll(path); err != nil {
				return err
			}
		}
	}
	return nil
}

func ClearTrials(dir string) error {
	return os.RemoveAll(filepath.Join(dir, trialDir))
}

func ClearUnrecorded(dir string, st State) (removed []string, err error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var errs []error
	for _, p := range st.Sorted() {
		keep := []string{p.rel()}
		if p.Previous != nil {
			keep = append(keep, p.Previous.Restore(p.ID).rel())
		}
		parent := filepath.Dir(p.rel())
		entries, err := fs.ReadDir(root.FS(), filepath.ToSlash(parent))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, e := range entries {
			name := filepath.Join(parent, e.Name())
			if !e.IsDir() || !copyFolder(e.Name()) || slices.Contains(keep, name) {
				continue
			}
			if err := root.RemoveAll(name); err != nil {
				errs = append(errs, err)
				continue
			}
			removed = append(removed, filepath.Join(dir, name))
		}
	}
	return removed, errors.Join(errs...)
}

func copyFolder(name string) bool {
	version, _, _ := strings.Cut(name, "~")
	return host.ValidVersion(version) && (name == version || validFolder(version, name))
}

func (in *Installer) Keep(p Installed) (*Staged, error) {
	if !p.Trial {
		return nil, fmt.Errorf("%w: %s is not a trial", ErrConflict, p.ID)
	}
	dir, err := in.stage()
	if err != nil {
		return nil, err
	}
	s := &Staged{in: in, dir: dir, Installed: p}
	s.Trial = false
	pkg := filepath.Join(dir, "pkg")
	if _, err := copyPackage(p.Dir(in.Dir), p.Dir(in.Dir), pkg); err != nil {
		s.Discard()
		return nil, fmt.Errorf("copying the trial of %s %s: %w", p.ID, p.Version, err)
	}
	fp, err := host.Fingerprint(filepath.Join(pkg, host.ManifestFile))
	if err != nil || fp != p.Fingerprint {
		s.Discard()
		return nil, fmt.Errorf("%w: the files of the trial of %s %s changed since it was installed; install it again", ErrRefused, p.ID, p.Version)
	}
	if err := s.place(); err != nil {
		s.Discard()
		return nil, err
	}
	return s, nil
}

func Remove(dir string, p Installed) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	final := p.rel()
	if err := root.RemoveAll(final); err != nil {
		return err
	}
	name := filepath.Dir(final)
	_ = root.Remove(name)
	_ = root.Remove(filepath.Dir(name))
	if p.Trial {
		_ = root.Remove(trialDir)
	}
	return nil
}
