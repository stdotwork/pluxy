package packages

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
)

func folderHeaderWithBody(name string, size int64) []byte {
	h := make([]byte, 512)
	octal := func(field []byte, n int64) {
		copy(field, fmt.Sprintf("%0*o", len(field)-1, n))
	}
	copy(h[0:100], name)
	octal(h[100:108], 0o755)
	octal(h[108:116], 0)
	octal(h[116:124], 0)
	octal(h[124:136], size)
	octal(h[136:148], 0)
	copy(h[148:156], "        ")
	h[156] = tar.TypeDir
	copy(h[257:263], "ustar\x00")
	copy(h[263:265], "00")
	var sum int64
	for _, b := range h {
		sum += int64(b)
	}
	copy(h[148:156], fmt.Sprintf("%06o\x00 ", sum))
	return h
}

func TestUnpackRefusesAFolderEntryThatCarriesABody(t *testing.T) {
	dir := t.TempDir()
	arc := filepath.Join(dir, "body.tar.gz")
	f, err := os.Create(arc)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	if _, err := gz.Write(folderHeaderWithBody("huge/", 1<<10)); err != nil {
		t.Fatal(err)
	}
	if _, err := gz.Write(make([]byte, 1<<10+1024)); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "pkg")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := unpack(context.Background(), arc, out); err == nil || !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "carries 1024 bytes") {
		t.Errorf("unpack of a folder entry with a 1024-byte body: error = %v, want it refused", err)
	}
}

func TestSameVersionCommitLeavesTheInstalledCopyInPlace(t *testing.T) {
	in, root := installer(t, "")
	folder := goodFolder(t)
	fetch := func() *Staged {
		t.Helper()
		s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceFolder, Path: folder}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	first := fetch()
	p, err := first.Commit()
	if err != nil {
		t.Fatal(err)
	}
	first.Keep()
	program := filepath.Join(p.Dir(root), "bin", "ext")
	running, err := os.Open(program)
	if err != nil {
		t.Fatal(err)
	}
	defer running.Close()

	const two = "#!/bin/sh\necho two\n"
	if err := os.WriteFile(filepath.Join(folder, "bin", "ext"), []byte(two), 0o755); err != nil {
		t.Fatal(err)
	}
	second := fetch()
	q, err := second.Commit()
	if err != nil {
		t.Fatalf("Commit of the same version while a file of the installed copy is open: %v", err)
	}
	second.Keep()
	if q.Dir(root) == p.Dir(root) {
		t.Fatalf("the new copy went into the installed copy's folder %s", p.Dir(root))
	}
	if got := read(program); got != "#!/bin/sh\n" {
		t.Errorf("after Commit the installed copy's program is %q, want it untouched", got)
	}
	if got := read(filepath.Join(q.Dir(root), "bin", "ext")); got != two {
		t.Errorf("the new copy's program is %q, want the new one", got)
	}
	nothingInstalledBesides(t, root)

	if err := SaveState(root, State{q.ID: q}); err != nil {
		t.Fatal(err)
	}
	st, _, err := LoadState(root)
	if err != nil || st[q.ID].Dir(root) != q.Dir(root) {
		t.Fatalf("read back, the record names %s (%v), want %s", st[q.ID].Dir(root), err, q.Dir(root))
	}
	running.Close()
	if err := Remove(root, p); err != nil {
		t.Fatal(err)
	}
	third := fetch()
	if third.Dir(root) != p.Dir(root) {
		t.Errorf("with the version's own folder free again, the next copy goes to %s, want %s", third.Dir(root), p.Dir(root))
	}
	third.Discard()
}

func TestLoadStateRefusesAFolderThatIsNotTheVersions(t *testing.T) {
	for _, folder := range []string{"2.0.0~2", "1.0.0~1", "1.0.0~02", "1.0.0~x", "1.0.0", "../1.0.0~2", "1.0.0~2/.."} {
		root := t.TempDir()
		b := `{"format": 0, "packages": [{"id": "test/ext", "version": "1.0.0", "folder": "` + folder + `"}]}`
		if err := os.WriteFile(filepath.Join(root, StateFile), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadState(root); err == nil {
			t.Errorf("LoadState with folder %q: no error", folder)
		}
		b = `{"format": 0, "packages": [{"id": "test/ext", "version": "2.0.0", "previous": {"version": "1.0.0", "folder": "` + folder + `"}}]}`
		if err := os.WriteFile(filepath.Join(root, StateFile), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadState(root); err == nil {
			t.Errorf("LoadState with a previous version's folder %q: no error", folder)
		}
	}
}

func nothingInstalledBesides(t *testing.T, root string) {
	t.Helper()
	if left, _ := os.ReadDir(filepath.Join(root, stagingDir)); len(left) != 0 {
		t.Errorf("staging folder not cleaned: %v", left)
	}
}

func gitRepoWith(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git program")
	}
	work := goodFolder(t)
	if err := os.RemoveAll(filepath.Join(work, ".git")); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(work, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bare := filepath.Join(t.TempDir(), "ext.git")
	for _, args := range [][]string{
		{"-C", work, "init", "-q", "-b", "main"},
		{"-C", work, "add", "."},
		{"-C", work, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one"},
		{"-C", work, "tag", "v1"},
		{"clone", "-q", "--bare", work, bare},
	} {
		cmd := exec.Command("git", args...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return bare
}

func TestMain(m *testing.M) {
	testenv.ApplyProgramEnv()
	switch os.Getenv("PACKAGESTEST_PROGRAM") {
	case "filter":
		_ = os.WriteFile(os.Getenv("PACKAGESTEST_MARKER"), nil, 0o644)
		_, _ = io.Copy(os.Stdout, os.Stdin)
		os.Exit(0)
	case "git":
		fakeGitWithAChild()
	case "sleep":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	os.Exit(testenv.Run(m))
}

func fakeGitWithAChild() {
	child := exec.Command(os.Getenv("PACKAGESTEST_SLEEPER"))
	if err := child.Start(); err != nil {
		os.Exit(1)
	}
	_ = os.WriteFile(os.Getenv("PACKAGESTEST_PIDFILE"), []byte(strconv.Itoa(child.Process.Pid)), 0o644)
	_ = child.Wait()
	os.Exit(0)
}

func TestGitCloneRunsNoFilterFromTheUsersConfig(t *testing.T) {
	bare := gitRepoWith(t, map[string]string{".gitattributes": "* filter=probe\n"})
	marker := filepath.Join(t.TempDir(), "filter-ran")
	probeDir := testenv.Dir(t)
	probe := filepath.Join(probeDir, testenv.Program(t, probeDir, "probe", "PACKAGESTEST_PROGRAM=filter", "PACKAGESTEST_MARKER="+marker))
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte("[filter \"probe\"]\n\tsmudge = "+filepath.ToSlash(probe)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	in, _ := installer(t, "")
	in.GitFile = true
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGit, URL: "file://" + filepath.ToSlash(bare), Ref: "v1"}})
	if err != nil {
		t.Fatal(err)
	}
	s.Discard()
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Errorf("a filter from the user's git config ran during the clone: %v", err)
	}
}

func TestGitRunsWithoutTheUsersGitSettings(t *testing.T) {
	env := gitEnv([]string{"PATH=/bin", "GIT_ASKPASS=/usr/bin/ksshaskpass", "git_config_parameters='x.y=z'", "GIT_CONFIG_COUNT=1", "HOME=/home/u"}, "https")
	var git []string
	for _, kv := range env {
		if strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			git = append(git, kv)
		}
	}
	want := []string{"GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_ALLOW_PROTOCOL=https"}
	if !slices.Equal(git, want) {
		t.Errorf("git's GIT_ variables = %q, want only %q", git, want)
	}
	if !slices.Contains(env, "PATH=/bin") || !slices.Contains(env, "HOME=/home/u") {
		t.Errorf("git's environment %q lost PATH or HOME", env)
	}
}

func TestGitCloneSizeCap(t *testing.T) {
	bare := gitRepoWith(t, map[string]string{"big.bin": strings.Repeat("x", 256<<10)})
	setFor(t, &maxClone, 64<<10)
	setFor(t, &cloneWatchGap, 5*time.Millisecond)
	in, root := installer(t, "")
	in.GitFile = true
	s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGit, URL: "file://" + filepath.ToSlash(bare), Ref: "v1"}})
	if err == nil {
		s.Discard()
		t.Fatal("installed a clone larger than the cap")
	}
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "the git clone of") || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("error = %v, want the clone refused as too large", err)
	}
	nothingInstalled(t, root)
}

func TestGitErrorRedactsTheURLsQuery(t *testing.T) {
	in, root := installer(t, "")
	_, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGit, URL: "https://127.0.0.1:1/repo.git?token=s3cr3t-value"}})
	if err == nil {
		t.Fatal("cloned from a port nothing listens on")
	}
	nothingInstalled(t, root)
	if strings.Contains(err.Error(), "s3cr3t-value") {
		t.Errorf("the git error holds the URL's query token: %v", err)
	}
}

func TestRefsMayHoldAnAtSign(t *testing.T) {
	for ref, ok := range map[string]bool{"release@1": true, "v1.0.0": true, "a@{1}": false, "-x": false, "a..b": false} {
		err := Source{Kind: SourceGit, URL: "https://git.example.com/acme/x.git", Ref: ref}.Check()
		if (err == nil) != ok {
			t.Errorf("ref %q: error = %v, want accepted %v", ref, err, ok)
		}
	}
}

func TestCloneCapCountsLinksAndFolders(t *testing.T) {
	dir := t.TempDir()
	for i := range 100 {
		if err := os.Symlink(strings.Repeat("t", 200), filepath.Join(dir, fmt.Sprintf("l%03d", i))); err != nil {
			t.Skip("no symbolic links here:", err)
		}
	}
	setFor(t, &maxClone, 100*blockSize)
	if err := cloneOverCap(dir); !errors.Is(err, errCloneSize) {
		t.Errorf("100 links against a cap of 100 blocks: %v, want the size cap", err)
	}
	setFor(t, &maxClone, 1<<30)
	setFor(t, &maxCloneEntries, 50)
	if err := cloneOverCap(dir); !errors.Is(err, errCloneEntries) {
		t.Errorf("100 links against a cap of 50 entries: %v, want the entry cap", err)
	}
}

func TestCancelledGitStopsItsChildren(t *testing.T) {
	dir := testenv.Dir(t)
	pidFile := filepath.Join(dir, "child.pid")
	sleeperDir := testenv.Dir(t)
	sleeper := filepath.Join(sleeperDir, testenv.Program(t, sleeperDir, "sleeper", "PACKAGESTEST_PROGRAM=sleep"))
	fake := filepath.Join(dir, testenv.Program(t, dir, "git", "PACKAGESTEST_PROGRAM=git", "PACKAGESTEST_SLEEPER="+sleeper, "PACKAGESTEST_PIDFILE="+pidFile))
	setFor(t, &gitProgram, fake)
	in, _ := installer(t, "")
	var b []byte
	for _, limit := range []time.Duration{300 * time.Millisecond, 2 * time.Second, 5 * time.Second} {
		setFor(t, &GitTimeout, limit)
		if s, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGit, URL: "https://git.example.com/acme/x.git"}}); err == nil {
			s.Discard()
			t.Fatal("the fake git that never finishes installed something")
		}
		var err error
		if b, err = os.ReadFile(pidFile); err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
		t.Logf("the clone was cancelled after %s, before the fake git started its child: trying again with longer", limit)
	}
	if b == nil {
		t.Fatal("the fake git never started its child before the clone was cancelled")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testenv.KillProcess(pid) })
	deadline := time.Now().Add(3 * time.Second)
	for testenv.ProcessExists(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("git's child %d still runs after the clone was cancelled", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestGitErrorRedactsAShortQueryNextToAUserName(t *testing.T) {
	in, _ := installer(t, "")
	for _, loc := range []string{"https://token@127.0.0.1:1/repo.git?token=abc", "https://token@127.0.0.1:1/repo.git?token=abc'def"} {
		_, err := in.Fetch(context.Background(), Request{AllowUnverified: true, Source: Source{Kind: SourceGit, URL: loc}})
		if err == nil {
			t.Fatal("cloned from a port nothing listens on")
		}
		if strings.Contains(err.Error(), "abc") || strings.Contains(err.Error(), "def") {
			t.Errorf("the git error for %s holds the URL's query: %v", loc, err)
		}
	}
}

func TestClearUnrecordedRemovesOnlyCopiesNoRecordNames(t *testing.T) {
	root := t.TempDir()
	st := State{"test/ext": {ID: "test/ext", Version: "1.0.0", Folder: "1.0.0~2", Previous: &Previous{Version: "0.9.0"}}}
	folders := []string{
		"test/ext/1.0.0~2", "test/ext/0.9.0", "test/ext/1.0.0", "test/ext/1.0.0~3", "test/ext/notes",
		"test/ext/.hidden", "test/ext/x~y", "test/ext/1.0.0~1", "test/ext/1.0.0~2~3", "other/pkg/1.0.0", ".staging/install-1", ".trial/test/ext/1.0.0",
	}
	for _, f := range folders {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(f), "bin"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "test", "ext", "1.1.0"), []byte("a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, err := ClearUnrecorded(root, st)
	if err != nil {
		t.Fatal(err)
	}
	gone := []string{"test/ext/1.0.0", "test/ext/1.0.0~3", "test/ext/notes"}
	var want []string
	for _, f := range gone {
		want = append(want, filepath.Join(root, filepath.FromSlash(f)))
	}
	slices.Sort(removed)
	if !slices.Equal(removed, want) {
		t.Errorf("removed %v, want %v", removed, want)
	}
	for _, f := range append(folders, "test/ext/1.1.0") {
		_, err := os.Lstat(filepath.Join(root, filepath.FromSlash(f)))
		if slices.Contains(gone, f) != errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: Lstat = %v, want it removed: %v", f, err, slices.Contains(gone, f))
		}
	}
	if removed, err := ClearUnrecorded(filepath.Join(root, "missing"), st); err != nil || len(removed) != 0 {
		t.Errorf("in a packages folder that does not exist: %v %v", removed, err)
	}
}

func TestClearUnrecordedLeavesALinkAndWhatItPointsTo(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "test", "ext", "1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "test", "ext", "2.0.0")
	testenv.Symlink(t, outside, link)
	removed, err := ClearUnrecorded(root, State{"test/ext": {ID: "test/ext", Version: "1.0.0"}})
	if err != nil || len(removed) != 0 {
		t.Errorf("ClearUnrecorded = %v, %v; want nothing removed", removed, err)
	}
	if _, err := os.Lstat(link); err != nil {
		t.Errorf("the link is gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "keep")); err != nil {
		t.Errorf("the file the link points to is gone: %v", err)
	}
}
