package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commit(t *testing.T, dir, msg string) {
	t.Helper()
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", msg)
}

func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "old.go", "package x\n\n// old narration\nfunc a() {\n\tb()\n}\n")
	write(t, dir, "next/cmd/tool/moved.go", "package x\n\n// moved narration\nfunc m() {\n\tb()\n}\n")
	write(t, dir, "keep.ts", "const a = 1; // old trailing\n")
	commit(t, dir, "base")
	return dir
}

func positions(res result) []string {
	var out []string
	for _, f := range res.findings {
		out = append(out, fmt.Sprintf("%s:%d", f.path, f.line))
	}
	return out
}

func TestCheckRepoRatchet(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "switch", "-q", "-c", "feature")
	write(t, dir, "old.go", "package x\n\n// old narration\nfunc a() {\n\tb()\n\tc()\n\t// new narration\n}\n")
	write(t, dir, "cmd/tool/renamed.go", "package x\n\n\t// moved narration\nfunc m() {\n\tb()\n\tc()\n}\n")
	runGit(t, dir, "rm", "next/cmd/tool/moved.go")
	write(t, dir, "added.ts", "export const x = 1; // trailing\n")
	write(t, dir, "ok.ts", "// https://example.com/issue/1\nexport const y = 1;\n")
	commit(t, dir, "change")

	res, err := checkRepo(dir, "main", "feature", defaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	got := positions(res)
	want := []string{"added.ts:1", "old.go:7"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("findings = %v, want %v", got, want)
	}
}

func TestCheckRepoIgnoresWhatTheBaseGainedAfterTheBranchPoint(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "switch", "-q", "-c", "feature")
	write(t, dir, "feature.go", "package x\n\nfunc f() {}\n")
	commit(t, dir, "feature")
	runGit(t, dir, "switch", "-q", "main")
	write(t, dir, "later.go", "package x\n\n// later narration\nfunc l() {}\n")
	commit(t, dir, "main moves on")

	res, err := checkRepo(dir, "main", "feature", defaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.findings) != 0 {
		t.Fatalf("findings = %+v, want none", res.findings)
	}
}

func TestCheckRepoWorkingTreeSeesUncommittedAndUntracked(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "old.go", "package x\n\n// old narration\nfunc a() {\n\tb()\n\t// staged narration\n}\n")
	runGit(t, dir, "add", "old.go")
	write(t, dir, "keep.ts", "const a = 1; // old trailing\nconst b = 2; // unstaged trailing\n")
	write(t, dir, "fresh.sh", "echo 1\n# untracked narration\n")

	res, err := checkRepo(dir, "main", "", defaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range res.findings {
		got = append(got, f.path)
	}
	if strings.Join(got, ",") != "fresh.sh,keep.ts,old.go" {
		t.Fatalf("findings in %v, want fresh.sh, keep.ts, old.go", got)
	}
}

func TestCheckRepoReindentedCommentIsNotAdded(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "indent.go", "package x\n\nfunc a() {\n\t// old narration\n\tb()\n}\n")
	commit(t, dir, "base with an indented comment")
	runGit(t, dir, "switch", "-q", "-c", "feature")
	write(t, dir, "indent.go", "package x\n\nfunc a() {\n\t\t// old narration\n\tb()\n}\n")
	commit(t, dir, "indent")
	res, err := checkRepo(dir, "main", "feature", defaultPolicy())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.findings) != 0 {
		t.Fatalf("findings = %+v, want none for a whitespace-only change", res.findings)
	}
}

func TestRunExitCodesAndOutput(t *testing.T) {
	dir := newRepo(t)
	runGit(t, dir, "switch", "-q", "-c", "feature")
	write(t, dir, "new.go", "package x\n\nfunc f() {\n\t// narration\n}\n")
	commit(t, dir, "bad")
	t.Chdir(dir)

	var out, errb bytes.Buffer
	if code := run([]string{"-base", "main", "-head", "feature"}, &out, &errb); code != 1 {
		t.Fatalf("exit = %d, want 1; stderr: %s", code, errb.String())
	}
	if !strings.Contains(errb.String(), `new.go:4: no-new-comments: added comment "// narration"`) || !strings.Contains(errb.String(), "make comment-check") {
		t.Fatalf("stderr = %q", errb.String())
	}

	out.Reset()
	errb.Reset()
	if code := run([]string{"-base", "main", "-head", "main"}, &out, &errb); code != 0 || !strings.Contains(out.String(), "ok") {
		t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, out.String(), errb.String())
	}

	if code := run(nil, &out, &errb); code != 2 {
		t.Fatalf("missing -base: exit = %d, want 2", code)
	}
	if code := run([]string{"-base", "nonexistent-rev", "-head", "feature"}, &out, &errb); code != 2 {
		t.Fatalf("bad revision: exit = %d, want 2", code)
	}
}
