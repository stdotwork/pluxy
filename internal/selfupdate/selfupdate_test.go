package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/packages"
)

var (
	platform = runtime.GOOS + "/" + runtime.GOARCH
	progName = ProgramName(platform)
	programs = struct {
		sync.Mutex
		dir   string
		built map[string]string
	}{built: map[string]string{}}
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "selfupdate-programs-")
	if err != nil {
		panic(err)
	}
	programs.dir = dir
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

const programSource = `package main

import (
	"fmt"
	"os"
)

var version string

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Printf("pluxy %s (test, 2026-12-14T00:00:00Z)\n", version)
	}
}
`

type entry struct {
	name string
	body string
	mode int64
	kind byte
	link string
}

func program(version string) string {
	programs.Lock()
	defer programs.Unlock()
	if body, ok := programs.built[version]; ok {
		return body
	}
	src := filepath.Join(programs.dir, "main.go")
	if err := os.WriteFile(src, []byte(programSource), 0o600); err != nil {
		panic(err)
	}
	out := filepath.Join(programs.dir, version, progName)
	cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", out, src)
	if b, err := cmd.CombinedOutput(); err != nil {
		panic(fmt.Sprintf("building the stand-in pluxy %s: %v\n%s", version, err, b))
	}
	body, err := os.ReadFile(out)
	if err != nil {
		panic(err)
	}
	programs.built[version] = string(body)
	return string(body)
}

func releaseEntries(version string) []entry {
	top := "pluxy-" + version + "-" + strings.ReplaceAll(platform, "/", "-")
	return []entry{
		{name: top + "/", kind: tar.TypeDir, mode: 0o755},
		{name: top + "/" + progName, body: program(version), mode: 0o755},
		{name: top + "/bundled/index.json", body: `{"registry_version":1,"packages":{},"v":"` + version + `"}`, mode: 0o644},
		{name: top + "/" + NoticesName, body: "notices " + version, mode: 0o644},
	}
}

func tarGz(t *testing.T, entries []entry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		h := &tar.Header{Name: e.name, Mode: e.mode, Typeflag: kind, Linkname: e.link, ModTime: time.Unix(0, 0)}
		if kind == tar.TypeReg {
			h.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(e.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type site struct {
	*httptest.Server
	key    packages.KeyPair
	latest string
	files  map[string][]byte
}

func newSite(t *testing.T) *site {
	t.Helper()
	key, err := packages.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	s := &site{key: key, files: map[string][]byte{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/o/pluxy/releases/latest" {
			if s.latest == "" {
				http.NotFound(w, r)
				return
			}
			http.Redirect(w, r, "/o/pluxy/releases/tag/v"+s.latest, http.StatusFound)
			return
		}
		body, ok := s.files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *site) publicLine() string {
	_, line, _ := strings.Cut(strings.TrimSpace(s.key.Public), "\n")
	return line
}

func (s *site) client() *Client {
	return &Client{Site: s.URL + "/o/pluxy", Key: s.publicLine(), Platform: platform}
}

func (s *site) put(version, name string, body []byte) {
	s.files["/o/pluxy/releases/download/v"+version+"/"+name] = body
}

func (s *site) sign(t *testing.T, body []byte, name string) []byte {
	t.Helper()
	sig, err := packages.Sign([]byte(s.key.Secret), body, name, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

func (s *site) publish(t *testing.T, version string, archive []byte) {
	t.Helper()
	name := ArchiveName(version, platform)
	sum := sha256.Sum256(archive)
	sums := []byte(hex.EncodeToString(sum[:]) + "  " + name + "\n" + strings.Repeat("0", 64) + "  pluxy-app-" + version + "-linux-amd64.AppImage\n")
	s.put(version, name, archive)
	s.put(version, SumsName, sums)
	s.put(version, SumsName+".sig", s.sign(t, sums, SumsName))
	s.latest = version
}

func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if filepath.Base(name) == progName {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
}

type installed struct {
	root, dir, link, receiptLink string
}

func installerInstall(t *testing.T, version string) installed {
	t.Helper()
	root := realDir(t)
	dir := filepath.Join(root, "data", "pluxy-core")
	writeTree(t, dir, map[string]string{
		progName:             program(version),
		"bundled/index.json": `{"v":"` + version + `"}`,
		NoticesName:          "notices " + version,
	})
	prog := filepath.Join(dir, progName)
	link, receiptLink := prog, ""
	if runtime.GOOS != "windows" {
		link = filepath.Join(root, "bin", progName)
		receiptLink = link
		if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(prog, link); err != nil {
			t.Fatal(err)
		}
	}
	r := Receipt{Format: 1, Version: version, Platform: platform, Dir: dir, Program: prog, Link: receiptLink, Files: []string{progName, "bundled", NoticesName}}
	b, _ := json.Marshal(r)
	writeTree(t, dir, map[string]string{ReceiptName: string(b) + "\n"})
	return installed{root: root, dir: dir, link: link, receiptLink: receiptLink}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func find(t *testing.T, program, version string) *Install {
	t.Helper()
	in, err := Find(program, version)
	if err != nil {
		t.Fatalf("Find(%s, %s): %v", program, version, err)
	}
	return in
}

func noStages(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), stagePrefix) {
			t.Errorf("%s left %s behind", dir, e.Name())
		}
	}
}

func TestUpdateReplacesTheInstallerFilesKeepsTheOldOnesAndRollsBack(t *testing.T) {
	s := newSite(t)
	s.publish(t, "1.1.0", tarGz(t, releaseEntries("1.1.0")))
	in := installerInstall(t, "1.0.0")
	writeTree(t, in.dir, map[string]string{"someone-elses.txt": "keep me"})
	c := s.client()
	ctx := context.Background()

	latest, err := c.Latest(ctx)
	if err != nil || latest != "1.1.0" {
		t.Fatalf("Latest = %q, %v", latest, err)
	}
	rel, err := c.Release(ctx, latest)
	if err != nil {
		t.Fatal(err)
	}
	inst := find(t, in.link, "1.0.0")
	if inst.Kind != KindInstaller {
		t.Fatalf("kind %s, want installer", inst.Kind)
	}
	if err := c.Install(ctx, inst, rel); err != nil {
		t.Fatal(err)
	}
	if got, _ := ProgramVersion(ctx, in.link); got != "1.1.0" {
		t.Fatalf("the link runs %q after the update, want 1.1.0", got)
	}
	if got := read(t, filepath.Join(in.dir, "bundled", "index.json")); !strings.Contains(got, "1.1.0") {
		t.Errorf("bundled/index.json is %q, not the new release's", got)
	}
	if got, _ := ProgramVersion(ctx, filepath.Join(in.dir, PreviousName, progName)); got != "1.0.0" {
		t.Errorf("previous/ holds pluxy %q, want the replaced 1.0.0", got)
	}
	if got := read(t, filepath.Join(in.dir, PreviousName, "bundled", "index.json")); !strings.Contains(got, "1.0.0") {
		t.Errorf("previous/bundled is %q, want the replaced 1.0.0", got)
	}
	if got := read(t, filepath.Join(in.dir, "someone-elses.txt")); got != "keep me" {
		t.Errorf("a file pluxy did not place changed: %q", got)
	}
	r, err := ReadReceipt(in.link)
	if err != nil || r == nil {
		t.Fatalf("the receipt after the update: %v, %v", r, err)
	}
	if r.Version != "1.1.0" || r.Link != in.receiptLink || !slices.Equal(r.Files, []string{NoticesName, "bundled", progName, PreviousName}) {
		t.Errorf("receipt after the update: %+v", r)
	}
	noStages(t, in.dir)

	inst = find(t, in.link, "1.1.0")
	to, err := Rollback(ctx, inst)
	if err != nil || to != "1.0.0" {
		t.Fatalf("Rollback = %q, %v", to, err)
	}
	if got, _ := ProgramVersion(ctx, in.link); got != "1.0.0" {
		t.Fatalf("the link runs %q after the rollback, want 1.0.0", got)
	}
	if got, _ := ProgramVersion(ctx, filepath.Join(in.dir, PreviousName, progName)); got != "1.1.0" {
		t.Errorf("previous/ holds %q after the rollback, want 1.1.0 so the rollback can be undone", got)
	}
	if r, _ := ReadReceipt(in.link); r == nil || r.Version != "1.0.0" || !slices.Contains(r.Files, PreviousName) {
		t.Errorf("receipt after the rollback: %+v", r)
	}
	noStages(t, in.dir)
}

func TestRollbackFromAnInstallReadBeforeTheUpdateTakesBackTheNewFiles(t *testing.T) {
	s := newSite(t)
	entries := releaseEntries("1.1.0")
	top := strings.TrimSuffix(entries[1].name, "/"+progName)
	s.publish(t, "1.1.0", tarGz(t, append(entries, entry{name: top + "/extra.txt", body: "new in 1.1.0", mode: 0o644})))
	in := installerInstall(t, "1.0.0")
	before := find(t, in.link, "1.0.0")
	c := s.client()
	rel, err := c.Release(context.Background(), "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Install(context.Background(), before, rel); err != nil {
		t.Fatal(err)
	}
	if _, err := Rollback(context.Background(), before); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(in.dir, "extra.txt")); err == nil {
		t.Error("going back to 1.0.0 left 1.1.0's extra.txt in the install folder")
	}
	if r, _ := ReadReceipt(in.link); r == nil || r.Version != "1.0.0" || slices.Contains(r.Files, "extra.txt") {
		t.Errorf("receipt after going back: %+v", r)
	}
}

func TestUpdateInAReleaseFolderTouchesOnlyTheReleaseFiles(t *testing.T) {
	s := newSite(t)
	s.publish(t, "1.1.0", tarGz(t, releaseEntries("1.1.0")))
	dir := filepath.Join(realDir(t), "pluxy-1.0.0-linux-amd64")
	writeTree(t, dir, map[string]string{
		progName:             program("1.0.0"),
		"bundled/index.json": `{}`,
		NoticesName:          "old",
		"config.json":        `{"listen":"127.0.0.1:1"}`,
		"state/x.json":       "state",
	})
	inst := find(t, filepath.Join(dir, progName), "1.0.0")
	if inst.Kind != KindFolder {
		t.Fatalf("kind %s, want folder", inst.Kind)
	}
	c := s.client()
	rel, err := c.Release(context.Background(), "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Install(context.Background(), inst, rel); err != nil {
		t.Fatal(err)
	}
	if got := read(t, filepath.Join(dir, "config.json")); got != `{"listen":"127.0.0.1:1"}` {
		t.Errorf("config.json changed: %q", got)
	}
	if got := read(t, filepath.Join(dir, "state", "x.json")); got != "state" {
		t.Errorf("state changed: %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, ReceiptName)); err == nil {
		t.Error("an update wrote install.json into a folder install.sh did not make")
	}
	if got := read(t, filepath.Join(dir, PreviousName, NoticesName)); got != "old" {
		t.Errorf("previous notices %q", got)
	}
}

func TestReleaseRefusesWhatIsNotSignedByTheReleaseKey(t *testing.T) {
	archive := tarGz(t, releaseEntries("1.1.0"))
	other, err := packages.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		change func(s *site)
		want   string
	}{
		{"no signature", func(s *site) { delete(s.files, "/o/pluxy/releases/download/v1.1.0/SHA256SUMS.sig") }, "it has no SHA256SUMS.sig"},
		{"another key's signature", func(s *site) {
			sums := s.files["/o/pluxy/releases/download/v1.1.0/SHA256SUMS"]
			sig, _ := packages.Sign([]byte(other.Secret), sums, SumsName, time.Now())
			s.put("1.1.0", SumsName+".sig", sig)
		}, "not signed by the pluxy release key"},
		{"checksums changed after signing", func(s *site) {
			p := "/o/pluxy/releases/download/v1.1.0/SHA256SUMS"
			s.files[p] = append(s.files[p], []byte(strings.Repeat("1", 64)+"  evil\n")...)
		}, "changed after it was signed"},
		{"a signature of another file", func(s *site) {
			sums := s.files["/o/pluxy/releases/download/v1.1.0/SHA256SUMS"]
			s.put("1.1.0", SumsName+".sig", s.sign(t, sums, "registry.json"))
		}, `a file named "registry.json"`},
		{"no build for this platform", func(s *site) {
			sums := []byte(strings.Repeat("0", 64) + "  pluxy-1.1.0-plan9-386.tar.gz\n")
			s.put("1.1.0", SumsName, sums)
			s.put("1.1.0", SumsName+".sig", s.sign(t, sums, SumsName))
		}, "has no core download for " + platform},
		{"the archive listed twice", func(s *site) {
			sum := sha256.Sum256(archive)
			line := hex.EncodeToString(sum[:]) + "  " + ArchiveName("1.1.0", platform) + "\n"
			sums := []byte(line + line)
			s.put("1.1.0", SumsName, sums)
			s.put("1.1.0", SumsName+".sig", s.sign(t, sums, SumsName))
		}, "more than once"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			s.publish(t, "1.1.0", archive)
			tc.change(s)
			_, err := s.client().Release(context.Background(), "1.1.0")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Release: %v, want an error with %q", err, tc.want)
			}
		})
	}
	s := newSite(t)
	s.publish(t, "1.1.0", archive)
	c := s.client()
	c.Key = ""
	var refused *RefusedError
	if _, err := c.Release(context.Background(), "1.1.0"); !errors.Is(err, ErrNoKey) || !errors.As(err, &refused) {
		t.Errorf("Release with no release key: %v, want ErrNoKey", err)
	}
}

func TestInstallRefusesATamperedArchiveAndChangesNothing(t *testing.T) {
	s := newSite(t)
	s.publish(t, "1.1.0", tarGz(t, releaseEntries("1.1.0")))
	in := installerInstall(t, "1.0.0")
	c := s.client()
	rel, err := c.Release(context.Background(), "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	s.put("1.1.0", rel.Archive, tarGz(t, releaseEntries("6.6.6")))
	before := snapshot(t, in.root)
	err = c.Install(context.Background(), find(t, in.link, "1.0.0"), rel)
	if err == nil || !strings.Contains(err.Error(), "does not match the SHA-256") {
		t.Fatalf("Install of a tampered archive: %v", err)
	}
	if after := snapshot(t, in.root); after != before {
		t.Errorf("a refused update changed files:\nbefore %s\nafter  %s", before, after)
	}
}

func snapshot(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		fmt.Fprintf(&b, "%s:%v", rel, d.Type())
		if d.Type().IsRegular() {
			fmt.Fprintf(&b, "=%x", sha256.Sum256([]byte(read(t, p))))
		}
		b.WriteString(";")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestInstallRefusesAProgramThatNamesAnotherVersion(t *testing.T) {
	s := newSite(t)
	entries := releaseEntries("1.1.0")
	entries[1].body = program("1.0.9")
	s.publish(t, "1.1.0", tarGz(t, entries))
	in := installerInstall(t, "1.0.0")
	c := s.client()
	rel, err := c.Release(context.Background(), "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, in.root)
	if err := c.Install(context.Background(), find(t, in.link, "1.0.0"), rel); err == nil || !strings.Contains(err.Error(), "says it is pluxy 1.0.9, not 1.1.0") {
		t.Fatalf("Install: %v", err)
	}
	if snapshot(t, in.root) != before {
		t.Error("a refused update changed files")
	}
}

func TestInstallRefusesToReplaceAFileItDidNotPlace(t *testing.T) {
	s := newSite(t)
	top := "pluxy-1.1.0-" + strings.ReplaceAll(platform, "/", "-")
	s.publish(t, "1.1.0", tarGz(t, append(releaseEntries("1.1.0"), entry{name: top + "/notes.txt", body: "new", mode: 0o644})))
	in := installerInstall(t, "1.0.0")
	writeTree(t, in.dir, map[string]string{"notes.txt": "mine"})
	c := s.client()
	rel, err := c.Release(context.Background(), "1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, in.root)
	if err := c.Install(context.Background(), find(t, in.link, "1.0.0"), rel); err == nil || !strings.Contains(err.Error(), "did not put there") {
		t.Fatalf("Install: %v", err)
	}
	if snapshot(t, in.root) != before {
		t.Error("a refused update changed files")
	}
}

func TestUnpackRefusesEntriesOutsideTheReleaseFolder(t *testing.T) {
	top := "pluxy-1.1.0-" + strings.ReplaceAll(platform, "/", "-")
	for name, extra := range map[string]entry{
		"a path out":       {name: top + "/../escape", body: "x", mode: 0o644},
		"another folder":   {name: "elsewhere/pluxy", body: "x", mode: 0o644},
		"an absolute path": {name: "/etc/pluxy", body: "x", mode: 0o644},
		"a symlink":        {name: top + "/link", kind: tar.TypeSymlink, link: "/etc/passwd"},
		"a hard link":      {name: top + "/hard", kind: tar.TypeLink, link: top + "/pluxy"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "a.tar.gz")
			if err := os.WriteFile(archive, tarGz(t, append(releaseEntries("1.1.0"), extra)), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := Unpack(context.Background(), archive, "1.1.0", platform, filepath.Join(dir, "out")); err == nil {
				t.Fatal("Unpack took it")
			}
			if _, err := os.Lstat(filepath.Join(dir, "escape")); err == nil {
				t.Error("a file landed outside the folder")
			}
		})
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(archive, tarGz(t, releaseEntries("1.1.0")[:2]), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(context.Background(), archive, "1.1.0", platform, filepath.Join(dir, "out")); err == nil || !strings.Contains(err.Error(), "bundled/index.json") {
		t.Errorf("Unpack of an archive without bundled/: %v", err)
	}
}

func TestUnpackRefusesAFolderEntryThatCarriesABody(t *testing.T) {
	top := "pluxy-1.1.0-" + strings.ReplaceAll(platform, "/", "-")
	header := make([]byte, 512)
	copy(header[0:100], top+"/huge/")
	copy(header[100:108], "0000755\x00")
	copy(header[108:124], "0000000\x000000000\x00")
	copy(header[124:136], "00000002000\x00")
	copy(header[136:148], "00000000000\x00")
	copy(header[148:156], "        ")
	header[156] = tar.TypeDir
	copy(header[257:263], "ustar\x00")
	copy(header[263:265], "00")
	var sum int64
	for _, b := range header {
		sum += int64(b)
	}
	copy(header[148:156], fmt.Sprintf("%06o\x00 ", sum))
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	gz.Write(header)
	gz.Write(make([]byte, 1024))
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(archive, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Unpack(context.Background(), archive, "1.1.0", platform, filepath.Join(dir, "out")); err == nil || !strings.Contains(err.Error(), "carries 1024 bytes") {
		t.Errorf("Unpack of a folder entry with a 1024-byte body: %v", err)
	}
}

func TestUnpackStopsWhenTheContextEnds(t *testing.T) {
	dir := t.TempDir()
	archive := filepath.Join(dir, "a.tar.gz")
	if err := os.WriteFile(archive, tarGz(t, releaseEntries("1.1.0")), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Unpack(ctx, archive, "1.1.0", platform, filepath.Join(dir, "out")); !errors.Is(err, context.Canceled) {
		t.Errorf("Unpack with an ended context: %v, want context.Canceled", err)
	}
}

func TestRecoverFinishesOrUndoesACutOffSwap(t *testing.T) {
	for _, cut := range []int{0, 1, 2, 3, 4, 5, 6, 7, 8} {
		t.Run(fmt.Sprint(cut), func(t *testing.T) {
			in := installerInstall(t, "1.0.0")
			inst := find(t, in.link, "1.0.0")
			s, err := newStage(in.dir)
			if err != nil {
				t.Fatal(err)
			}
			newDir := filepath.Join(s.dir, "new")
			writeTree(t, newDir, map[string]string{progName: program("1.1.0"), "bundled/index.json": "{}", NoticesName: "new"})
			p, err := inst.prepare(newDir, "1.1.0")
			if err != nil {
				t.Fatal(err)
			}
			if err := writePlan(s.dir, p); err != nil {
				t.Fatal(err)
			}
			steps := swapSteps(in.dir, s.dir, p)
			for _, step := range steps[:min(cut, len(steps))] {
				if err := step(); err != nil {
					t.Fatal(err)
				}
			}
			s.lock.Close()
			committed := cut >= len(steps)
			want := map[bool]string{false: "1.0.0", true: "1.1.0"}[committed]
			runs, _ := ProgramVersion(context.Background(), in.link)
			if err := Recover(in.link, runs); err != nil {
				t.Fatal(err)
			}
			noStages(t, in.dir)
			if got := find(t, in.link, runs); got.Kind != KindInstaller || got.Receipt.Version != want {
				t.Fatalf("after a cut at step %d of %d, Find gives %s install of %s, want installer of %s", cut, len(steps), got.Kind, got.Receipt.Version, want)
			}
			if got, _ := ProgramVersion(context.Background(), in.link); got != want {
				t.Fatalf("after a cut at step %d of %d the link runs %q, want %s", cut, len(steps), got, want)
			}
			wantNotices := map[bool]string{false: "notices 1.0.0", true: "new"}[committed]
			if n := read(t, filepath.Join(in.dir, NoticesName)); n != wantNotices {
				t.Errorf("notices %q, want %q", n, wantNotices)
			}
			if committed != keptPrevious(t, in.dir) {
				t.Errorf("previous/ kept = %v, want %v", !committed, committed)
			}
		})
	}
}

func TestRecoverFinishesOrUndoesACutOffRollback(t *testing.T) {
	sawCommit := false
	for cut := range 12 {
		t.Run(fmt.Sprint(cut), func(t *testing.T) {
			in := updatedInstall(t)
			inst := find(t, in.link, "1.1.0")
			s, err := newStage(in.dir)
			if err != nil {
				t.Fatal(err)
			}
			newDir := filepath.Join(s.dir, "new")
			var p plan
			steps := []func() error{
				func() error { return writePlan(s.dir, plan{Program: progName, Rollback: true}) },
				func() error { return move(in.dir, inst.Previous(), newDir) },
				func() error {
					var err error
					if p, err = inst.prepare(newDir, "1.0.0"); err != nil {
						return err
					}
					p.Rollback = true
					return writePlan(s.dir, p)
				},
			}
			done := 0
			for ; done < cut && done < len(steps); done++ {
				if err := steps[done](); err != nil {
					t.Fatal(err)
				}
			}
			swapped := 0
			if cut > len(steps) {
				for _, step := range swapSteps(in.dir, s.dir, p)[:cut-len(steps)] {
					if err := step(); err != nil {
						t.Fatal(err)
					}
					swapped++
				}
			}
			s.lock.Close()
			committed := swapped == len(swapSteps(in.dir, s.dir, p)) && cut > len(steps)
			sawCommit = sawCommit || committed
			runs, _ := ProgramVersion(context.Background(), in.link)
			if err := Recover(in.link, runs); err != nil {
				t.Fatal(err)
			}
			noStages(t, in.dir)
			want, kept := "1.1.0", "1.0.0"
			if committed {
				want, kept = "1.0.0", "1.1.0"
			}
			if got := find(t, in.link, runs); got.Receipt.Version != want {
				t.Fatalf("after a rollback cut at step %d, Find reads a receipt of %s, want %s", cut, got.Receipt.Version, want)
			}
			if got, _ := ProgramVersion(context.Background(), in.link); got != want {
				t.Fatalf("after a rollback cut at step %d the link runs %q, want %s", cut, got, want)
			}
			if got, _ := ProgramVersion(context.Background(), filepath.Join(in.dir, PreviousName, progName)); got != kept {
				t.Fatalf("after a rollback cut at step %d previous/ holds %q, want %s", cut, got, kept)
			}
		})
	}
	if !sawCommit {
		t.Error("no cut came after the last step of the rollback")
	}
}

func updatedInstall(t *testing.T) installed {
	t.Helper()
	in := installerInstall(t, "1.0.0")
	if err := installVersion(t, find(t, in.link, "1.0.0"), "1.1.0"); err != nil {
		t.Fatal(err)
	}
	return in
}

func installVersion(t *testing.T, in *Install, version string) error {
	t.Helper()
	s := newSite(t)
	s.publish(t, version, tarGz(t, releaseEntries(version)))
	c := s.client()
	rel, err := c.Release(t.Context(), version)
	if err != nil {
		t.Fatal(err)
	}
	return c.Install(t.Context(), in, rel)
}

func TestRecoverRetriesSavingTheReplacedVersion(t *testing.T) {
	for _, tc := range []struct {
		name, blocked, version string
		rollback               bool
	}{
		{"update moving previous aside", "replaced", "1.2.0", false},
		{"update saving previous", PreviousName, "1.2.0", false},
		{"rollback saving previous", PreviousName, "1.0.0", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := updatedInstall(t)
			inst := find(t, in.link, "1.1.0")
			realRename := rename
			t.Cleanup(func() { rename = realRename })
			rename = func(root *os.Root, from, to string) error {
				if filepath.Base(to) == tc.blocked {
					return &os.LinkError{Op: "rename", Old: from, New: to, Err: os.ErrPermission}
				}
				return realRename(root, from, to)
			}
			var err error
			if tc.rollback {
				_, err = Rollback(t.Context(), inst)
			} else {
				err = installVersion(t, inst, tc.version)
			}
			if !errors.Is(err, os.ErrPermission) {
				t.Fatalf("saving the replaced version: %v, want permission denied", err)
			}
			if !strings.Contains(err.Error(), tc.version) {
				t.Errorf("error does not say which version was installed: %v", err)
			}
			if got := runs(t, in.link); got != tc.version {
				t.Fatalf("after the failed move the link runs %s, want %s", got, tc.version)
			}
			if err := Recover(in.link, tc.version); !errors.Is(err, os.ErrPermission) {
				t.Errorf("recovery while the move is blocked: %v, want permission denied", err)
			}
			rename = realRename
			if err := Recover(in.link, tc.version); err != nil {
				t.Fatal(err)
			}
			noStages(t, in.dir)
			wantPending := !tc.rollback
			if p, ok := pendingOf(t, in.dir); ok != wantPending || ok && p.To != tc.version {
				t.Errorf("after recovery of %s, pending update = %+v (%v)", tc.version, p, ok)
			}
			if got := runs(t, filepath.Join(inst.Previous(), progName)); got != "1.1.0" {
				t.Fatalf("after recovery previous/ runs %s, want 1.1.0", got)
			}
			if to, err := Rollback(t.Context(), find(t, in.link, tc.version)); err != nil || to != "1.1.0" {
				t.Fatalf("rollback after recovery = %q, %v", to, err)
			}
		})
	}
}

func TestALeftoverThatCannotBeDeletedDoesNotBlockTheNextUpdate(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder this user cannot write stands in for the running pluxy.exe Windows will not delete; on Windows, or as root, it does not keep the file")
	}
	in := updatedInstall(t)
	leftover := filepath.Join(in.dir, stagePrefix+"left", "replaced")
	writeTree(t, leftover, map[string]string{progName: program("1.0.0")})
	if err := os.Chmod(leftover, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(leftover, 0o755) })
	if err := Recover(in.link, "1.1.0"); err != nil {
		t.Fatalf("a finished update's leftover that cannot be deleted yet (as a running pluxy.exe on Windows): %v", err)
	}
	to, err := Rollback(context.Background(), find(t, in.link, "1.1.0"))
	if err != nil || to != "1.0.0" {
		t.Fatalf("Rollback past the leftover = %q, %v", to, err)
	}
}

func keptPrevious(t *testing.T, dir string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, PreviousName, progName))
	return err == nil
}

func swapSteps(dir, st string, p plan) []func() error {
	oldDir, newDir := filepath.Join(st, "old"), filepath.Join(st, "new")
	steps := []func() error{func() error { return os.Mkdir(oldDir, 0o755) }}
	for _, n := range p.Old {
		if n != p.Program {
			steps = append(steps, func() error { return move(dir, filepath.Join(dir, n), filepath.Join(oldDir, n)) })
		}
	}
	for _, n := range p.New {
		if n != p.Program {
			steps = append(steps, func() error { return move(dir, filepath.Join(newDir, n), filepath.Join(dir, n)) })
		}
	}
	return append(steps, func() error {
		return replaceProgram(dir, filepath.Join(dir, p.Program), filepath.Join(oldDir, p.Program), filepath.Join(newDir, p.Program), true)
	})
}

func TestFindSaysWhyAnInstallDoesNotUpdateItself(t *testing.T) {
	in := installerInstall(t, "1.0.0")
	if _, err := Find(in.link, "dev"); !isReason(err, ReasonSourceBuild) {
		t.Errorf("a source build: %v", err)
	}
	app := realDir(t)
	writeTree(t, app, map[string]string{progName: program("1.0.0"), "bundled/index.json": "{}", "app-tools/x": "x"})
	if _, err := Find(filepath.Join(app, progName), "1.0.0"); !isReason(err, ReasonDesktopApp) {
		t.Errorf("a core beside the desktop app: %v", err)
	}
	store := realDir(t)
	writeTree(t, store, map[string]string{"cores/versions/1.0.0/" + progName: program("1.0.0"), "cores/versions/1.0.0/bundled/index.json": "{}", "cores/records/1.0.0.json": "{}"})
	if _, err := Find(filepath.Join(store, "cores", "versions", "1.0.0", progName), "1.0.0"); !isReason(err, ReasonDesktopApp) {
		t.Errorf("a core in the desktop app's store of core versions: %v", err)
	}
	bare := realDir(t)
	writeTree(t, bare, map[string]string{progName: program("1.0.0")})
	if _, err := Find(filepath.Join(bare, progName), "1.0.0"); !isReason(err, ReasonLayout) {
		t.Errorf("a program alone in a folder: %v", err)
	}
	marker := filepath.Join(realDir(t), ".dockerenv")
	writeTree(t, filepath.Dir(marker), map[string]string{".dockerenv": ""})
	defer func(m []string) { containerMarkers = m }(containerMarkers)
	containerMarkers = []string{marker}
	if _, err := Find(in.link, "1.0.0"); !isReason(err, ReasonContainer) {
		t.Errorf("in a container: %v", err)
	}
	containerMarkers = nil
	for _, name := range containerEnv {
		t.Setenv(name, "")
	}
	if _, err := Find(in.link, "1.0.0"); err != nil {
		t.Errorf("outside a container: %v", err)
	}
	for name, value := range map[string]string{"KUBERNETES_SERVICE_HOST": "10.96.0.1", "container": "oci"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := Find(in.link, "1.0.0"); !isReason(err, ReasonContainer) {
				t.Errorf("with %s=%s: %v", name, value, err)
			}
		})
	}
	for p, want := range map[string]string{
		"/opt/homebrew/Cellar/pluxy/1.0.0/bin/pluxy":         "Homebrew",
		"/home/linuxbrew/.linuxbrew/bin/pluxy":               "Homebrew",
		"/nix/store/abc-pluxy-1.0.0/bin/pluxy":               "Nix",
		"/snap/pluxy/12/bin/pluxy":                           "Snap",
		"/usr/bin/pluxy":                                     map[bool]string{true: "", false: "the system's package manager"}[runtime.GOOS == "windows"],
		"/usr/local/bin/pluxy":                               "",
		"/home/me/.local/share/pluxy-core/pluxy":             "",
		"/home/me/scoop/apps/pluxy/current/pluxy":            "Scoop",
		"/home/me/AppData/Local/Microsoft/WinGet/Packages/x": "WinGet",
	} {
		if got, _ := packageManager(p); got != want {
			t.Errorf("packageManager(%s) = %q, want %q", p, got, want)
		}
	}
}

func isReason(err error, want Reason) bool {
	var not *NotUpdatable
	return errors.As(err, &not) && not.Reason == want
}

func TestLatestReadsTheReleaseTheSiteMarksLatest(t *testing.T) {
	s := newSite(t)
	if _, err := s.client().Latest(context.Background()); !errors.Is(err, ErrNoRelease) {
		t.Errorf("no release yet: %v", err)
	}
	s.latest = "2.0.0-rc.1"
	if v, err := s.client().Latest(context.Background()); err != nil || v != "2.0.0-rc.1" {
		t.Errorf("Latest = %q, %v", v, err)
	}
	s.latest = "not;a;version"
	if _, err := s.client().Latest(context.Background()); err == nil {
		t.Error("Latest took a tag that names no version")
	}
	c := s.client()
	c.Site = "http://example.com/o/pluxy"
	if _, err := c.Latest(context.Background()); err == nil || !strings.Contains(err.Error(), "not an https://") {
		t.Errorf("a plain http site that is not this computer: %v", err)
	}
}

func TestReleaseVersionTakesOnlyVersionsCoreCanCompare(t *testing.T) {
	for v, want := range map[string]bool{
		"1.0.0": true, "0.10.0": true, "2.0.0-rc.1": true, "1.0.0-0": true, "1.0.0-01a.build-01": true,
		"dev": false, "1.0": false, "v1.0.0": false, "1.0.0-..": false, "1.0.0-.a": false, "1.0.0+build": false,
		"01.0.0": false, "0.01.0": false, "1.0.01-rc": false, "1.0.0-rc.01": false, "1.0.0-00": false,
	} {
		if got := ReleaseVersion(v); got != want {
			t.Errorf("ReleaseVersion(%q) = %v, want %v", v, got, want)
		}
	}
}

func TestDownloadsFromAnHTTPSSiteStayOnHTTPS(t *testing.T) {
	for _, tc := range []struct {
		site, to string
		ok       bool
	}{
		{"https://github.com/stdotwork/pluxy", "https://objects.githubusercontent.com/x", true},
		{"https://github.com/stdotwork/pluxy", "http://127.0.0.1:8317/v0/management/stop", false},
		{"https://github.com/stdotwork/pluxy", "http://example.com/x", false},
		{"http://127.0.0.1:9/o/pluxy", "http://127.0.0.1:9/o/pluxy/releases/tag/v1.0.0", true},
		{"http://127.0.0.1:9/o/pluxy", "http://example.com/x", false},
	} {
		c := &Client{Site: tc.site}
		err := c.redirect(httptest.NewRequest(http.MethodGet, tc.to, nil), nil)
		if (err == nil) != tc.ok {
			t.Errorf("from %s, a redirect to %s: %v, want allowed %v", tc.site, tc.to, err, tc.ok)
		}
	}
}

func TestReleaseKeyIsTheInstallers(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^release_public_key='([^']*)'$`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("install.sh has no release_public_key line")
	}
	if string(m[1]) != ReleaseKey {
		t.Errorf("selfupdate.ReleaseKey is %q and install.sh's release_public_key is %q: pluxy update and install.sh must check releases against the same key", ReleaseKey, m[1])
	}
}
