package lint

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var waitForTimeoutCall = regexp.MustCompile(`\bwaitForTimeout\s*\(`)

func waitForTimeoutLines(text string) []int {
	var out []int
	for i, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") {
			continue
		}
		if waitForTimeoutCall.MatchString(line) {
			out = append(out, i+1)
		}
	}
	return out
}

func checkWaitForTimeouts(found map[string][]int, allowed map[string]int) []string {
	const fix = "a fixed pause waits for time, not for what the test needs: wait on the element, request or state it expects"
	var problems []string
	for _, p := range slices.Sorted(maps.Keys(found)) {
		got, limit := len(found[p]), allowed[p]
		if got > limit {
			for _, line := range found[p] {
				problems = append(problems, fmt.Sprintf("%s:%d: waitForTimeout: %s", p, line, fix))
			}
			problems = append(problems, fmt.Sprintf("%s has %d of these and the waitfortimeout allowlist lets it have %d", p, got, limit))
		}
		if got < limit {
			problems = append(problems, fmt.Sprintf("%s has %d of these now: lower its entry in the waitfortimeout allowlist from %d to %d (the list may only shrink)", p, got, limit, got))
		}
	}
	for p := range allowed {
		if len(found[p]) == 0 {
			problems = append(problems, fmt.Sprintf("%s has none of these now: take it out of the waitfortimeout allowlist", p))
		}
	}
	slices.Sort(problems)
	return problems
}

func TestWaitForTimeoutInEndToEndSpecs(t *testing.T) {
	root := filepath.Join(moduleRoot(t), "ui", "e2e")
	found := map[string][]int{}
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !(strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".tsx")) {
			return nil
		}
		files++
		text, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel := "ui/e2e/" + filepath.ToSlash(strings.TrimPrefix(p, root+string(filepath.Separator)))
		if lines := waitForTimeoutLines(string(text)); len(lines) > 0 {
			found[rel] = lines
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 20 {
		t.Fatalf("read %d files under ui/e2e, want at least 20", files)
	}
	for _, p := range checkWaitForTimeouts(found, waitfortimeoutAllowed) {
		t.Error(p)
	}
}

var waitfortimeoutAllowed = map[string]int{
	"ui/e2e/account-detail.spec.ts":  1,
	"ui/e2e/add-account.spec.ts":     4,
	"ui/e2e/config.spec.ts":          2,
	"ui/e2e/extension-pages.spec.ts": 1,
	"ui/e2e/lists.spec.ts":           1,
	"ui/e2e/routing.spec.ts":         1,
}

func TestWaitForTimeoutLinesSkipsComments(t *testing.T) {
	text := "await page.waitForTimeout(500);\n// await page.waitForTimeout(1)\n * page.waitForTimeout(2)\nconst x = page.waitForTimeout (3)\nawait page.waitForTimeoutLater()\nawait page.waitForSelector('a')\n"
	if got, want := waitForTimeoutLines(text), []int{1, 4}; !slices.Equal(got, want) {
		t.Errorf("found lines %v, want %v", got, want)
	}
}

func TestCheckWaitForTimeoutsReportsGrowthAndShrinkage(t *testing.T) {
	found := map[string][]int{"ui/e2e/a.spec.ts": {3, 9}}
	for _, c := range []struct {
		allowed map[string]int
		want    []string
	}{
		{map[string]int{"ui/e2e/a.spec.ts": 2}, nil},
		{map[string]int{"ui/e2e/a.spec.ts": 1}, []string{
			"ui/e2e/a.spec.ts has 2 of these and the waitfortimeout allowlist lets it have 1",
			"ui/e2e/a.spec.ts:3: waitForTimeout: a fixed pause waits for time, not for what the test needs: wait on the element, request or state it expects",
			"ui/e2e/a.spec.ts:9: waitForTimeout: a fixed pause waits for time, not for what the test needs: wait on the element, request or state it expects",
		}},
		{map[string]int{"ui/e2e/a.spec.ts": 3}, []string{"ui/e2e/a.spec.ts has 2 of these now: lower its entry in the waitfortimeout allowlist from 3 to 2 (the list may only shrink)"}},
		{map[string]int{"ui/e2e/a.spec.ts": 2, "ui/e2e/b.spec.ts": 1}, []string{"ui/e2e/b.spec.ts has none of these now: take it out of the waitfortimeout allowlist"}},
	} {
		if got := checkWaitForTimeouts(found, c.allowed); !slices.Equal(got, c.want) {
			t.Errorf("allowed %v: got %q, want %q", c.allowed, got, c.want)
		}
	}
}
