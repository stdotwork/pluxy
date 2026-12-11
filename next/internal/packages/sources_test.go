package packages

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func setFor[T any](t *testing.T, p *T, v T) {
	t.Helper()
	old := *p
	*p = v
	t.Cleanup(func() { *p = old })
}

func nothingInstalled(t *testing.T, root string) {
	t.Helper()
	left, _ := os.ReadDir(filepath.Join(root, stagingDir))
	if len(left) != 0 {
		t.Errorf("staging folder not cleaned: %v", left)
	}
	if _, err := os.Lstat(filepath.Join(root, "test")); !os.IsNotExist(err) {
		t.Errorf("something was installed: %v", err)
	}
}

func indexFor(arc []byte, url string) Index {
	return Index{Packages: map[string]Package{"test/ext": {Releases: []Release{{Version: "1.0.0", Protocol: []int{0},
		Artifacts: map[string]Artifact{Platform: {URL: url, SHA256: digest(arc), Size: int64(len(arc))}}}}}}}
}

func byName(id string) Request { return Request{Source: Source{Kind: SourceRegistry, ID: id}} }

func consented(r Request) Request {
	r.AllowUnverified = true
	return r
}

func TestDownloadDeadlines(t *testing.T) {
	arc := archive(t, good())
	for _, c := range []struct {
		name string
		body func(ctx context.Context) io.ReadCloser
		want string
	}{
		{"headers", nil, "no data came for 300ms"},
		{"stall", func(ctx context.Context) io.ReadCloser { return &pacedBody{ctx: ctx, data: arc[:10]} }, "no data came for 300ms"},
		{"slow", func(ctx context.Context) io.ReadCloser {
			return &pacedBody{ctx: ctx, data: arc, every: 100 * time.Millisecond}
		}, "did not finish within 1.5s"},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				setFor(t, &StallTimeout, 300*time.Millisecond)
				setFor(t, &DownloadTimeout, 1500*time.Millisecond)
				in, root := installer(t, "https://registry.test/index.json")
				in.Client = &http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
					if r.URL.Path == "/index.json" {
						b, _ := json.Marshal(indexFor(arc, "ext.tar.gz"))
						return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(b)), Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
					}
					if c.body == nil {
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					return &http.Response{StatusCode: http.StatusOK, ContentLength: int64(len(arc)), Body: c.body(r.Context()), Request: r}, nil
				})}
				s, err := in.Fetch(context.Background(), consented(byName("test/ext")))
				if err == nil {
					s.Discard()
					t.Fatal("installed")
				}
				if !errors.Is(err, ErrFetch) || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "test/ext 1.0.0 from registry test") {
					t.Errorf("error %q; want a fetch error naming test/ext 1.0.0 and %q", err, c.want)
				}
				nothingInstalled(t, root)
			})
		})
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type pacedBody struct {
	ctx   context.Context
	data  []byte
	every time.Duration
	sent  int
}

func (b *pacedBody) Read(p []byte) (int, error) {
	if b.sent > 0 && (b.every == 0 || b.sent == len(b.data)) {
		<-b.ctx.Done()
		return 0, b.ctx.Err()
	}
	if b.sent > 0 {
		select {
		case <-b.ctx.Done():
			return 0, b.ctx.Err()
		case <-time.After(b.every):
		}
	}
	n := len(b.data) - b.sent
	if b.every > 0 {
		n = 1
	}
	n = copy(p, b.data[b.sent:b.sent+n])
	b.sent += n
	return n, nil
}

func (b *pacedBody) Close() error { return nil }

func TestDownloadRefusesMoreThanListed(t *testing.T) {
	arc := archive(t, good())
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/length/index.json", "/chunked/index.json":
			_ = json.NewEncoder(w).Encode(indexFor(arc, "ext.tar.gz"))
		case "/length/ext.tar.gz":
			w.Header().Set("Content-Length", strconv.Itoa(len(arc)+1))
			_, _ = w.Write(append(arc, 0))
		case "/chunked/ext.tar.gz":
			w.(http.Flusher).Flush()
			_, _ = w.Write(append(arc, 0))
		}
	}))
	t.Cleanup(srv.Close)
	for _, name := range []string{"length", "chunked"} {
		in, root := installer(t, srv.URL+"/"+name+"/index.json")
		in.Client = srv.Client()
		_, err := in.Fetch(context.Background(), consented(byName("test/ext")))
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "the archive is more than "+strconv.Itoa(len(arc))+" bytes") {
			t.Errorf("%s: error = %v; want a refusal naming the listed size", name, err)
		}
		nothingInstalled(t, root)
	}
}

func TestUploadCapAndChecks(t *testing.T) {
	setFor(t, &MaxArchive, 4096)
	in, root := installer(t, "")
	if _, err := in.Receive(bytes.NewReader(make([]byte, 4097))); !errors.Is(err, ErrTooLarge) || !strings.Contains(err.Error(), "4096 bytes") {
		t.Errorf("an upload over the cap: error = %v, want one naming the 4096 bytes allowed", err)
	}
	nothingInstalled(t, root)

	bad := archive(t, append(good(), entry{name: "../escape", body: "x"}))
	up, err := in.Receive(bytes.NewReader(bad))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Upload: up}); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "leaves the package folder") {
		t.Errorf("an upload with an entry leaving the folder: error = %v", err)
	}
	nothingInstalled(t, root)

	arc := archive(t, good())
	for _, c := range []struct {
		id, want string
	}{{"test/other", "not the test/other"}, {"test/ext", ""}} {
		up, err := in.Receive(bytes.NewReader(arc))
		if err != nil {
			t.Fatal(err)
		}
		s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{ID: c.id}, Upload: up})
		if c.want != "" {
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("id %s: error = %v, want %q", c.id, err, c.want)
			}
			nothingInstalled(t, root)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if s.Source.Kind != SourceFile || s.Source.ID != "test/ext" || s.SHA256 != digest(arc) || s.Version != "1.0.0" {
			t.Errorf("staged = %+v", s.Installed)
		}
		s.Discard()
	}
}

func writeFolder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func goodFolder(t *testing.T) string {
	return writeFolder(t, map[string]string{"pluxy-extension.json": manifest("test/ext", "1.0.0", "bin/ext"), "bin/ext": "#!/bin/sh\n", ".git/config": "[core]\n"})
}

func TestFolderSource(t *testing.T) {
	in, root := installer(t, "")
	dir := goodFolder(t)
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceFolder, Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "test/ext" || p.Version != "1.0.0" || p.Source != (Source{Kind: SourceFolder, Path: dir, ID: "test/ext"}) || len(p.SHA256) != 64 || p.Fingerprint == "" {
		t.Errorf("record = %+v", p)
	}
	if fi, err := os.Stat(filepath.Join(root, "test", "ext", "1.0.0", "bin", "ext")); err != nil || (runtime.GOOS != "windows" && fi.Mode().Perm()&0o100 == 0) {
		t.Errorf("program copied: %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(root, "test", "ext", "1.0.0", ".git")); !os.IsNotExist(err) {
		t.Errorf("the .git folder was copied: %v", err)
	}
	again, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceFolder, Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	if again.SHA256 != p.SHA256 {
		t.Errorf("the same folder hashed to %s, then %s", p.SHA256, again.SHA256)
	}
	again.Discard()
	if err := os.WriteFile(filepath.Join(dir, "bin", "ext"), []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	changed, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceFolder, Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	if changed.SHA256 == p.SHA256 {
		t.Error("a changed program kept the folder's digest")
	}
	changed.Discard()
}

func TestFolderSourceRefusals(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, want string
		src        func(t *testing.T) Source
	}{
		{"not a package", "is not a package", func(t *testing.T) Source {
			return Source{Kind: SourceFolder, Path: writeFolder(t, map[string]string{"README": "x"})}
		}},
		{"not a folder", "is not a folder", func(t *testing.T) Source {
			return Source{Kind: SourceFolder, Path: filepath.Join(goodFolder(t), "bin", "ext")}
		}},
		{"link out of the package", "leaves the package folder", func(t *testing.T) Source {
			dir := goodFolder(t)
			testenv.Symlink(t, outside, filepath.Join(dir, "leak"))
			return Source{Kind: SourceFolder, Path: dir}
		}},
		{"other id", "not the test/other", func(t *testing.T) Source {
			return Source{Kind: SourceFolder, Path: goodFolder(t), ID: "test/other"}
		}},
		{"relative path", "absolute path", func(t *testing.T) Source { return Source{Kind: SourceFolder, Path: "pkg"} }},
	} {
		t.Run(c.name, func(t *testing.T) {
			in, root := installer(t, "")
			s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: c.src(t)})
			if err == nil {
				s.Discard()
				t.Fatal("installed")
			}
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %v; want a refusal naming %q", err, c.want)
			}
			nothingInstalled(t, root)
		})
	}
}

func TestFolderSourceFollowsLinksInsideThePackage(t *testing.T) {
	in, root := installer(t, "")
	dir := goodFolder(t)
	testenv.Symlink(t, filepath.Join("bin", "ext"), filepath.Join(dir, "alias"))
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceFolder, Path: dir}})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(filepath.Join(p.Dir(root), "alias"))
	if err != nil || !fi.Mode().IsRegular() {
		t.Errorf("the link inside the package was not copied as a file: %v %v", fi, err)
	}
}

func gitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git program")
	}
	work := goodFolder(t)
	if err := os.RemoveAll(filepath.Join(work, ".git")); err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(t.TempDir(), "ext.git")
	for _, args := range [][]string{
		{"-C", work, "init", "-q", "-b", "main"},
		{"-C", work, "add", "."},
		{"-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one"},
		{"-C", work, "tag", "v1"},
		{"clone", "-q", "--bare", work, bare},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return bare
}

func TestGitSource(t *testing.T) {
	bare := gitRepo(t)
	hooks := t.TempDir()
	marker := filepath.Join(t.TempDir(), "hook-ran")
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[core]\n\thooksPath = "+filepath.ToSlash(hooks)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)

	in, root := installer(t, "")
	src := Source{Kind: SourceGit, URL: "file://" + filepath.ToSlash(bare), Ref: "v1"}
	if s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: src}); err == nil {
		s.Discard()
		t.Fatal("cloned a file:// URL without the test switch")
	} else if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "only https://") {
		t.Errorf("file:// without the switch: error = %v", err)
	}
	nothingInstalled(t, root)

	in.GitFile = true
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: src})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if p.ID != "test/ext" || len(p.Source.Commit) < 40 || p.Source.Ref != "v1" || len(p.SHA256) != 64 {
		t.Errorf("record = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(p.Dir(root), ".git")); !os.IsNotExist(err) {
		t.Errorf("the clone's .git folder was installed: %v", err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a git hook ran during the clone: %v", err)
	}

	setFor(t, &gitProgram, "pluxy-test-no-such-git")
	if s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: src}); err == nil {
		s.Discard()
		t.Fatal("installed without git")
	} else if !strings.Contains(err.Error(), "needs the git program") {
		t.Errorf("no git: error = %v", err)
	}
}

func TestGitSourceDeadline(t *testing.T) {
	bare := gitRepo(t)
	setFor(t, &GitTimeout, time.Nanosecond)
	in, root := installer(t, "")
	in.GitFile = true
	_, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGit, URL: "file://" + filepath.ToSlash(bare)}})
	if !errors.Is(err, ErrFetch) || !strings.Contains(err.Error(), "did not finish within") {
		t.Errorf("error = %v; want the git deadline", err)
	}
	nothingInstalled(t, root)
}

func TestGitGateCarriesDigestCommitAndFactsAndRefusesAChangedRepo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git program")
	}
	work := askingFolder(t)
	bare := filepath.Join(t.TempDir(), "ext.git")
	runGitCmd := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGitCmd("-C", work, "init", "-q", "-b", "main")
	runGitCmd("-C", work, "add", ".")
	runGitCmd("-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one")
	firstCommit := runGitCmd("-C", work, "rev-parse", "HEAD")
	runGitCmd("clone", "-q", "--bare", work, bare)

	in, root := installer(t, "")
	in.GitFile = true
	src := Source{Kind: SourceGit, URL: "file://" + filepath.ToSlash(bare), Ref: "main"}

	_, err := in.Fetch(context.Background(), Request{Source: src})
	g := gateOf(t, err)
	wantDigest := folderDigest(t, work)
	if g.ID != "test/ext" || g.Version != "1.0.0" || g.Title != "Asking" || g.Summary != "Asks for a lot." ||
		g.SHA256 != wantDigest || g.Source.Commit != firstCommit {
		t.Fatalf("git gate = %+v, want ID test/ext, title Asking, digest %s, commit %s", g, wantDigest, firstCommit)
	}
	nothingInstalled(t, root)

	s, err := in.Fetch(context.Background(), Request{Source: src, AllowUnverified: true, ExpectSHA256: g.SHA256})
	if err != nil {
		t.Fatalf("installing git with the gate's digest: %v", err)
	}
	if s.SHA256 != g.SHA256 || s.Source.Commit != firstCommit {
		t.Errorf("staged = sha %q commit %q, want %q and %q", s.SHA256, s.Source.Commit, g.SHA256, firstCommit)
	}
	s.Discard()

	if err := os.WriteFile(filepath.Join(work, "bin", "ext"), []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd("-C", work, "add", ".")
	runGitCmd("-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "two")
	runGitCmd("-C", work, "push", "-q", bare, "main")

	_, err = in.Fetch(context.Background(), Request{Source: src, AllowUnverified: true, ExpectSHA256: g.SHA256})
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("changed git repo with old digest: %v, want ErrConflict", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, src.String()) || !strings.Contains(msg, "Nothing was installed") ||
		strings.Contains(msg, stagingDir) || strings.Contains(msg, g.SHA256) {
		t.Errorf("conflict message = %q, want source %q, no staging path and no digest", msg, src.String())
	}
	nothingInstalled(t, root)

	_, err = in.Fetch(context.Background(), Request{Source: Source{Kind: SourceGit, URL: src.URL, Ref: "no-such-ref"}})
	var gate *UnverifiedError
	if errors.As(err, &gate) || !errors.Is(err, ErrFetch) {
		t.Errorf("bad ref without consent: %v, want ErrFetch and no gate", err)
	}
	nothingInstalled(t, root)

	runGitCmd("-C", work, "rm", "-q", "pluxy-extension.json")
	runGitCmd("-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "three")
	runGitCmd("-C", work, "push", "-q", bare, "main")
	for _, allow := range []bool{false, true} {
		_, err = in.Fetch(context.Background(), Request{Source: src, AllowUnverified: allow})
		if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), src.String()+" is not a package") || strings.Contains(err.Error(), stagingDir) {
			t.Errorf("repo with no manifest (allow_unverified %v): %v, want a refusal naming %s and no staging path", allow, err, src.String())
		}
	}
	nothingInstalled(t, root)
}

func TestGitHubAndURLSources(t *testing.T) {
	arc := archive(t, good())
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/acme/ext/releases/download/v1.0.0/index.json", "/acme/ext/releases/latest/download/index.json", "/reg/index.json":
			_ = json.NewEncoder(w).Encode(indexFor(arc, "ext.tar.gz"))
		case "/acme/ext/releases/download/v1.0.0/ext.tar.gz", "/acme/ext/releases/latest/download/ext.tar.gz", "/reg/ext.tar.gz":
			_, _ = w.Write(arc)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	for _, c := range []struct {
		src  Source
		want string
	}{
		{Source{Kind: SourceGitHub, Repo: "acme/ext", Tag: "v1.0.0"}, "/acme/ext/releases/download/v1.0.0/ext.tar.gz"},
		{Source{Kind: SourceGitHub, Repo: "acme/ext"}, "/acme/ext/releases/latest/download/ext.tar.gz"},
		{Source{Kind: SourceURL, URL: srv.URL + "/reg/index.json", ID: "test/ext"}, "/reg/ext.tar.gz"},
	} {
		in, _ := installer(t, "")
		in.Client, in.GitHubURL = srv.Client(), srv.URL
		s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: c.src})
		if err != nil {
			t.Fatalf("%s: %v", c.src, err)
		}
		if s.ID != "test/ext" || s.SHA256 != digest(arc) || s.URL != srv.URL+c.want || s.Source.ID != "test/ext" || s.Registry != "" {
			t.Errorf("%s: staged = %+v", c.src, s.Installed)
		}
		s.Discard()
	}
	in, _ := installer(t, "")
	in.Client, in.GitHubURL = srv.Client(), srv.URL
	if _, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGitHub, Repo: "acme/ext", ID: "test/other"}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a github release without the named package: error = %v", err)
	}
}

func TestSourceChecks(t *testing.T) {
	registryFile := filepath.Join(t.TempDir(), "index.json")
	folder := filepath.Join(t.TempDir(), "x")
	for _, c := range []struct {
		src   Source
		ok    bool
		local bool
	}{
		{Source{Kind: SourceRegistry, ID: "a/b"}, true, false},
		{Source{Kind: SourceRegistry}, false, false},
		{Source{Kind: SourceURL, ID: "a/b", URL: "https://example.com/index.json"}, true, false},
		{Source{Kind: SourceURL, ID: "a/b", URL: registryFile}, true, true},
		{Source{Kind: SourceURL, ID: "a/b", URL: "http://example.com/index.json"}, false, true},
		{Source{Kind: SourceGitHub, Repo: "acme/x", Tag: "v1.2.3"}, true, false},
		{Source{Kind: SourceGitHub, Repo: "acme/../x"}, false, false},
		{Source{Kind: SourceGitHub, Repo: "acme/x", Tag: "-x"}, false, false},
		{Source{Kind: SourceGit, URL: "https://example.com/x.git", Ref: "main"}, true, true},
		{Source{Kind: SourceGit, URL: "https://example.com/x.git", Ref: "--upload-pack=x"}, false, true},
		{Source{Kind: SourceFolder, Path: folder}, true, true},
		{Source{Kind: SourceFolder, Path: folder, URL: "https://example.com"}, false, true},
		{Source{Kind: SourceFile}, false, false},
		{Source{Kind: "ftp"}, false, false},
		{Source{Kind: SourceRegistry, ID: "a/b", Commit: "abc"}, false, false},
	} {
		if err := c.src.Check(); (err == nil) != c.ok {
			t.Errorf("%+v: Check = %v, want ok %v", c.src, err, c.ok)
		}
		if c.src.Local() != c.local {
			t.Errorf("%+v: Local = %v, want %v", c.src, c.src.Local(), c.local)
		}
	}
}

func TestFolderSourceNamesTheFolderAsWritten(t *testing.T) {
	err := Source{Kind: SourceFolder, Path: `pkgs\demo`}.Check()
	if err == nil || !strings.Contains(err.Error(), `"pkgs\demo"`) {
		t.Errorf("Check = %v, want the folder named as written", err)
	}
	err = Source{Kind: SourceURL, ID: "a/b", URL: `registries\index.json`}.Check()
	if err == nil || !strings.Contains(err.Error(), `"registries\index.json"`) {
		t.Errorf("Check = %v, want the registry path named as written", err)
	}
}
