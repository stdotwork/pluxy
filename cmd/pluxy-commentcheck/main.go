package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const rule = "no-new-comments"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("pluxy-commentcheck", flag.ContinueOnError)
	fs.SetOutput(stderr)
	base := fs.String("base", "", "revision the change is measured against (required), for example origin/main")
	head := fs.String("head", "", "revision to check; empty checks the working tree, untracked files included")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *base == "" {
		fmt.Fprintln(stderr, "pluxy-commentcheck: -base is required")
		return 2
	}
	res, err := checkRepo(".", *base, *head, defaultPolicy())
	if err != nil {
		fmt.Fprintln(stderr, "pluxy-commentcheck:", err)
		return 2
	}
	for _, f := range res.findings {
		more := ""
		if f.extra > 0 {
			more = fmt.Sprintf(" (and %d more comment lines in the same block)", f.extra)
		}
		fmt.Fprintf(stderr, "%s:%d: %s: added comment %q is not an allowed form%s\n", f.path, f.line, rule, f.text, more)
	}
	if len(res.findings) > 0 {
		fmt.Fprintf(stderr, "\n%s: %d added comment(s) outside CONTRIBUTING.md's keep list. Delete each one, change the code (names, types, tests) so it needs none, or, when something outside pluxy forces the behaviour, keep the comment and add a link to the issue, RFC or vendor doc. Existing comments are not checked: only lines this change adds or edits. Run `make comment-check` from the repository root before pushing.\n", rule, len(res.findings))
		return 1
	}
	fmt.Fprintf(stdout, "%s: ok, %d added comments in %d files checked\n", rule, res.examined, res.files)
	return 0
}

type result struct {
	findings []finding
	examined int
	files    int
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

func checkRepo(dir, base, head string, p policy) (result, error) {
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return result{}, err
	}
	root := strings.TrimSpace(top)
	tip := head
	if tip == "" {
		tip = "HEAD"
	}
	from := base
	if mb, err := git(root, "merge-base", base, tip); err == nil {
		from = strings.TrimSpace(mb)
	}
	diffArgs := []string{"diff", "-U0", "-w", "-M", "--no-color", "--no-ext-diff", "--src-prefix=a/", "--dst-prefix=b/", "--diff-filter=AMR", from}
	if head != "" {
		diffArgs = append(diffArgs, head)
	}
	patch, err := git(root, diffArgs...)
	if err != nil {
		return result{}, err
	}
	changed := parsePatch(patch)
	if head == "" {
		untracked, err := git(root, "ls-files", "-o", "--exclude-standard", "-z")
		if err != nil {
			return result{}, err
		}
		for _, name := range strings.Split(untracked, "\x00") {
			if name != "" {
				changed[name] = spans{{1, math.MaxInt}}
			}
		}
	}
	names := make([]string, 0, len(changed))
	for name := range changed {
		names = append(names, name)
	}
	sort.Strings(names)
	var res result
	for _, name := range names {
		var text string
		if head == "" {
			b, err := os.ReadFile(filepath.Join(root, name))
			if err != nil {
				continue
			}
			text = string(b)
		} else {
			text, err = git(root, "show", head+":"+name)
			if err != nil {
				return result{}, err
			}
		}
		found, examined := inspect(p, name, text, changed[name])
		if languageOf(name, text) != "" && !skippedPath(name) {
			res.files++
		}
		res.findings = append(res.findings, found...)
		res.examined += examined
	}
	return res, nil
}

var hunkHeader = regexp.MustCompile(`^@@ -\d+(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func parsePatch(patch string) map[string]spans {
	changed := map[string]spans{}
	var current string
	oldLeft, newLeft := 0, 0
	for _, line := range strings.Split(patch, "\n") {
		if oldLeft > 0 || newLeft > 0 {
			switch {
			case strings.HasPrefix(line, "-"):
				oldLeft--
			case strings.HasPrefix(line, "+"):
				newLeft--
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "+++ "):
			current = patchPath(strings.TrimPrefix(line, "+++ "))
		case strings.HasPrefix(line, "@@ ") && current != "":
			m := hunkHeader.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			oldLeft = count(m[1])
			start, _ := strconv.Atoi(m[2])
			newLeft = count(m[3])
			if newLeft > 0 {
				changed[current] = append(changed[current], span{start, start + newLeft - 1})
			}
		}
	}
	return changed
}

func count(s string) int {
	if s == "" {
		return 1
	}
	n, _ := strconv.Atoi(s)
	return n
}

func patchPath(s string) string {
	s, _, _ = strings.Cut(s, "\t")
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	return strings.TrimPrefix(s, "b/")
}
