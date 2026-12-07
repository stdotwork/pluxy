package lint

import (
	"slices"
	"testing"
)

func TestTestSleepRuleSeparatesWaitsFromPollsThatGiveUp(t *testing.T) {
	r := rule{name: "testsleep", find: testSleeps}
	code := `package x
import (
	"testing"
	"time"
	clock "time"
)
func a(t *testing.T) {
	time.Sleep(50 * time.Millisecond)
	clock.Sleep(time.Second)
	for i := 0; i < 20; i++ {
		time.Sleep(time.Millisecond)
	}
	for range 3 {
		time.Sleep(2 * time.Millisecond)
	}
	for ready() == false {
		time.Sleep(3 * time.Millisecond)
	}
	for {
		time.Sleep(4 * time.Millisecond)
		if time.Now().After(deadline) {
			continue
		}
	}
	go func() {
		time.Sleep(5 * time.Millisecond)
	}()
	for deadline := time.Now().Add(time.Second); ; time.Sleep(6 * time.Millisecond) {
		if ready() {
			return
		}
		go func() {
			time.Sleep(7 * time.Millisecond)
		}()
	}
}
func b(t *testing.T) {
	deadline := time.Now().Add(time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("never ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(11 * time.Millisecond) {
		if ready() {
			return
		}
		if time.Since(start) > time.Second {
			break
		}
	}
	for time.Now().Before(deadline) && !ready() {
		time.Sleep(12 * time.Millisecond)
	}
	for !ready() {
		if time.Until(deadline) < 0 {
			panic("late")
		}
		time.Sleep(13 * time.Millisecond)
	}
	for i := 0; i < 5; i++ {
		time.Sleep(time.Until(deadline) / 5)
	}
}
`
	want := []string{
		`time.Sleep(50 * time.Millisecond)`,
		`clock.Sleep(time.Second)`,
		`time.Sleep(time.Millisecond)`,
		`time.Sleep(2 * time.Millisecond)`,
		`time.Sleep(3 * time.Millisecond)`,
		`time.Sleep(4 * time.Millisecond)`,
		`time.Sleep(5 * time.Millisecond)`,
		`time.Sleep(6 * time.Millisecond)`,
		`time.Sleep(7 * time.Millisecond)`,
		`time.Sleep(time.Until(deadline) / 5)`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
}

func TestParallelGlobalsRuleFindsAssignmentsInParallelFiles(t *testing.T) {
	vars := map[string]map[string]bool{"x x": {"keepAliveAfter": true, "calls": true, "table": true, "settings": true}}
	r := rule{name: "parallelglobals", find: parallelGlobalAssignments(vars)}
	code := `package x
import (
	"net/http"
	"os"
	"testing"
)
func TestA(t *testing.T) {
	t.Parallel()
	keepAliveAfter = 5
	old := keepAliveAfter
	t.Cleanup(func() { keepAliveAfter = old })
	calls++
	table["k"] = 1
	settings.Timeout = 3
	http.DefaultTransport = nil
	os.Args[0] = "x"
	local := 1
	local = 2
	other, calls = 1, 2
	_ = http.StatusOK
	got := table
	_ = got
}
func TestB(t *testing.T) {
	var settings struct{ Timeout int }
	settings.Timeout = 1
	for _, calls := range []int{1} {
		calls = 2
	}
	notAVariable = 5
}
func TestD(t *testing.T) {
	keepAliveAfter := 9
	keepAliveAfter = 10
}
`
	want := []string{
		`keepAliveAfter = 5`,
		`keepAliveAfter = old`,
		`calls++`,
		`table["k"] = 1`,
		`settings.Timeout = 3`,
		`http.DefaultTransport = nil`,
		`os.Args[0] = "x"`,
		`other, calls = 1, 2`,
	}
	if got := findIn(t, r, code); !slices.Equal(got, want) {
		t.Errorf("found %q\nwant  %q", got, want)
	}
	serial := "package x\nfunc TestC() {\n\tkeepAliveAfter = 5\n}\n"
	if got := findIn(t, r, serial); got != nil {
		t.Errorf("a file that never calls Parallel is checked: %q", got)
	}
}

func TestPackageVariablesCollectsEveryDeclarationForm(t *testing.T) {
	src, err := parseSource("x/x.go", "x.go", "package x\nvar a int\nvar (\n\tb, c = 1, 2\n\t_ = 3\n)\nconst d = 1\nfunc f() { var e int; _ = e }\n")
	if err != nil {
		t.Fatal(err)
	}
	got := packageVariables([]*source{src})["x x"]
	for _, name := range []string{"a", "b", "c"} {
		if !got[name] {
			t.Errorf("%s is missing from %v", name, got)
		}
	}
	for _, name := range []string{"d", "e", "_"} {
		if got[name] {
			t.Errorf("%s is wrongly in %v", name, got)
		}
	}
}
