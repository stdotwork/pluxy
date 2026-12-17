package e2e

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/testenv"
	mgmt "github.com/stdotwork/pluxy/next/management"
)

const (
	countPackage    = "pluxy/example-count"
	countTwoPackage = "pluxy-test/count-two"
	testCommandPkg  = "pluxy-test/commands"
)

var commandBuild struct {
	once sync.Once
	err  error
}

func buildCommandPackages() error {
	for _, p := range []struct{ dir, program, src string }{
		{"example-count", "count", "../examples/count"},
		{"testcommand", "testcommand", "./testcommand"},
	} {
		program := testenv.Exe(p.program)
		out := filepath.Join(binDir, p.dir)
		cmd := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(out, program), p.src)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("building %s: %w", p.src, err)
		}
		if err := writeProgramManifest(p.src, out, program, nil); err != nil {
			return err
		}
	}
	two := filepath.Join(binDir, "count-two")
	if err := os.MkdirAll(two, 0o755); err != nil {
		return err
	}
	program, err := os.ReadFile(filepath.Join(binDir, "example-count", testenv.Exe("count")))
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(two, testenv.Exe("count")), program, 0o755); err != nil {
		return err
	}
	return writeProgramManifest("../examples/count", two, testenv.Exe("count"), map[string]any{"id": countTwoPackage})
}

func writeProgramManifest(src, out, program string, set map[string]any) error {
	raw, err := os.ReadFile(filepath.Join(src, "pluxy-extension.json"))
	if err != nil {
		return err
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return err
	}
	manifest["programs"] = map[string]string{runtime.GOOS + "/" + runtime.GOARCH: program}
	for k, v := range set {
		manifest[k] = v
	}
	raw, _ = json.Marshal(manifest)
	return os.WriteFile(filepath.Join(out, "pluxy-extension.json"), raw, 0o644)
}

type commandRig struct {
	t      *testing.T
	dir    string
	base   string
	logs   *coreLog
	client *mgmt.Client
	env    []string
}

func startCommandRig(t *testing.T, idleStopMS int, folders ...string) *commandRig {
	t.Helper()
	commandBuild.once.Do(func() { commandBuild.err = buildCommandPackages() })
	if commandBuild.err != nil {
		t.Fatal(commandBuild.err)
	}
	dir := t.TempDir()
	cfg := hookConfig(dir, map[string]any{})
	if idleStopMS > 0 {
		idle := map[string]any{"idle_stop_ms": idleStopMS}
		cfg["extensions"] = map[string]any{countPackage: idle, countTwoPackage: idle, testCommandPkg: idle}
	}
	base, _, logs := runCoreArgs(t, cfg, noWatch...)
	r := &commandRig{t: t, dir: dir, base: base, logs: logs, client: &mgmt.Client{URL: base, Key: managementKey},
		env: []string{"PLUXY_URL=" + base, "PLUXY_MANAGEMENT_KEY=" + managementKey}}
	for _, f := range folders {
		res := runCLIInAgreeing(t, binDir, append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, r.env...), "ext", "install", "./"+f)
		if res.code != 0 || !strings.Contains(res.stdout, f+" ") && !strings.Contains(res.stdout, "installed") {
			t.Fatalf("installing %s: %s", f, res)
		}
	}
	return r
}

type commandRun struct {
	lines []mgmt.CommandOutput
	out   string
	err   string
	exit  *mgmt.CommandOutput
	fail  *mgmt.ErrorDetail
}

func (r *commandRig) run(req mgmt.CommandRunRequest) (commandRun, error) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var run commandRun
	err := r.client.RunCommand(ctx, req, func(l mgmt.CommandOutput) error {
		run.lines = append(run.lines, l)
		switch l.Type {
		case mgmt.CommandOut:
			run.out += l.Text
		case mgmt.CommandErr:
			run.err += l.Text
		case mgmt.CommandExit:
			run.exit = &l
		case mgmt.CommandError:
			run.fail = l.Error
		}
		return nil
	})
	return run, err
}

func (r *commandRig) mustRun(req mgmt.CommandRunRequest) commandRun {
	r.t.Helper()
	run, err := r.run(req)
	if err != nil {
		r.t.Fatalf("running %+v: %v", req, err)
	}
	return run
}

func (r *commandRig) state(id string) (state string, pid int) {
	r.t.Helper()
	var st mgmt.Status
	if code := manage(r.t, r.base, "GET", "/status", nil, &st); code != http.StatusOK {
		r.t.Fatalf("GET /status: %d", code)
	}
	for _, e := range st.Extensions {
		if e.ID == id && e.Current {
			return e.State, e.PID
		}
	}
	return "", 0
}

func (r *commandRig) waitState(id, want string) {
	r.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		state, _ := r.state(id)
		if state == want {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s is %q, want %q", id, state, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (r *commandRig) apiError(req mgmt.CommandRunRequest) *mgmt.APIError {
	r.t.Helper()
	_, err := r.run(req)
	var api *mgmt.APIError
	if !errors.As(err, &api) {
		r.t.Fatalf("running %+v: %v, want a refusal", req, err)
	}
	return api
}

func TestCommandsAreListedWithTheirPackage(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count", "testcommand")
	got, err := r.client.Commands(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range got {
		names = append(names, c.Name)
		if c.Name == "example-count" {
			want := mgmt.Command{Name: "example-count", Summary: "Counts to a number, one line at a time.", Usage: "[--slow] [--json] [n]",
				Package: countPackage, PackageTitle: "Example count", TimeoutSeconds: 600}
			if c != want {
				t.Errorf("example-count is %+v, want %+v", c, want)
			}
		}
		if c.Name == "test-sleep" && c.TimeoutSeconds != 1 {
			t.Errorf("test-sleep has timeout_seconds %d, want 1", c.TimeoutSeconds)
		}
	}
	if strings.Join(names, " ") != "example-count test-exit test-sleep test-token" {
		t.Errorf("commands %v, want all four sorted by name", names)
	}
}

func TestStreamedCommandRunIsNDJSONWithStartLinesAndExit(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count")
	body := `{"command":"example-count","args":["3"],"stream":true}`
	req, _ := http.NewRequest(http.MethodPost, r.base+"/v0/management/extensions/commands/run", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+managementKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	want := `{"type":"start","package":"pluxy/example-count","command":"example-count"}` + "\n" +
		`{"type":"out","text":"1\n"}` + "\n" + `{"type":"out","text":"2\n"}` + "\n" + `{"type":"out","text":"3\n"}` + "\n" + `{"type":"exit"}` + "\n"
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/x-ndjson" || string(raw) != want {
		t.Errorf("status %d, %s:\n%s\nwant:\n%s", resp.StatusCode, resp.Header.Get("Content-Type"), raw, want)
	}
	logged := r.logs.waitFor(t, "command example-count of pluxy/example-count: exit 0 after")
	if !strings.Contains(logged, "(1 args)") {
		t.Errorf("core's log: %s", logged)
	}
}

func TestCommandArgumentsReachTheProgramAndFlagsAreItsOwn(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count")
	run := r.mustRun(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"--json", "2"}})
	if run.out != "{\"count\":1}\n{\"count\":2}\n" || run.exit == nil || run.exit.Code != 0 {
		t.Errorf("--json run: %+v", run)
	}
	run = r.mustRun(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"2"}, TTY: true})
	if run.out != "Counting to 2\n1\n2\n" {
		t.Errorf("tty run: %q", run.out)
	}
	run = r.mustRun(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"--help"}})
	if run.exit == nil || run.exit.Code != 2 || !strings.Contains(run.err, "Usage: example-count [--slow] [--json] [n]") || run.out != "" {
		t.Errorf("--help run: %+v", run)
	}
	secret := "hunter2-argument-value"
	run = r.mustRun(mgmt.CommandRunRequest{Command: "example-count", Args: []string{secret}})
	if run.exit == nil || run.exit.Code != 2 {
		t.Errorf("a bad argument: %+v", run)
	}
	logged := r.logs.waitFor(t, "command example-count of pluxy/example-count: exit 2 after")
	if strings.Contains(logged, secret) {
		t.Errorf("core's log holds the value of an argument:\n%s", logged)
	}
}

func TestClosingTheRequestCancelsASlowRun(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	first := make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		var once sync.Once
		ended <- r.client.RunCommand(ctx, mgmt.CommandRunRequest{Command: "example-count", Args: []string{"--slow", "30"}}, func(l mgmt.CommandOutput) error {
			if l.Type == mgmt.CommandOut {
				once.Do(func() { close(first) })
			}
			return nil
		})
	}()
	select {
	case <-first:
	case <-time.After(10 * time.Second):
		t.Fatal("the slow run printed nothing")
	}
	began := time.Now()
	cancel()
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("RunCommand = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunCommand did not return after the request was closed")
	}
	logged := r.logs.waitFor(t, "] example-count: cancelled after")
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the program saw the cancel after %s", took)
	}
	if !strings.Contains(logged, "pluxy/example-count") || !strings.Contains(logged, "example-count: cancelled after 1 of 30") {
		t.Errorf("core's log shows no cancel by the program:\n%s", logged)
	}
	r.logs.waitFor(t, "command example-count of pluxy/example-count: cancelled after")
	if run := r.mustRun(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"1"}}); run.out != "1\n" {
		t.Errorf("a run after the cancelled one: %+v", run)
	}
}

func TestCommandRefusalsBeforeTheRunAreJSONErrors(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count", "count-two")
	cases := []struct {
		name   string
		req    mgmt.CommandRunRequest
		status int
		code   string
		in     string
	}{
		{"unknown command", mgmt.CommandRunRequest{Command: "nope", Stream: true}, 404, "not_found", `"nope"`},
		{"unknown package", mgmt.CommandRunRequest{Package: "acme/none", Command: "example-count"}, 404, "not_found", "acme/none"},
		{"bad name", mgmt.CommandRunRequest{Command: "No Such"}, 400, "invalid_request", "command must be"},
		{"no command", mgmt.CommandRunRequest{}, 400, "invalid_request", "command must be"},
		{"bad package", mgmt.CommandRunRequest{Package: "nope", Command: "example-count"}, 400, "invalid_request", "publisher/name"},
		{"too many arguments", mgmt.CommandRunRequest{Command: "example-count", Package: countPackage, Args: make([]string, 257)}, 400, "invalid_request", "at most 256"},
		{"ambiguous", mgmt.CommandRunRequest{Command: "example-count"}, 409, "conflict", countTwoPackage + " and " + countPackage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := r.apiError(tc.req)
			if api.Status != tc.status || api.Code != tc.code || !strings.Contains(api.Message, tc.in) {
				t.Errorf("refusal %+v, want %d %s mentioning %q", api, tc.status, tc.code, tc.in)
			}
		})
	}
	run := r.mustRun(mgmt.CommandRunRequest{Package: countTwoPackage, Command: "example-count", Args: []string{"1"}})
	if run.lines[0].Package != countTwoPackage || run.out != "1\n" {
		t.Errorf("naming the package: %+v", run)
	}
	if api := r.apiError(mgmt.CommandRunRequest{Package: testCommandPkg, Command: "example-count"}); api.Status != 404 {
		t.Errorf("a package that does not declare the command: %+v", api)
	}
}

func TestCommandRunThatIsNotStreamedReturnsTheBufferedResult(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count", "testcommand")
	var res mgmt.CommandResult
	body := map[string]any{"command": "example-count", "args": []string{"2"}}
	if code := manage(t, r.base, "POST", "/extensions/commands/run", body, &res); code != 200 {
		t.Fatalf("status %d", code)
	}
	if res.Package != countPackage || res.Command != "example-count" || res.Out != "1\n2\n" || res.Err != "" || res.ExitCode != 0 || res.Failed != nil || res.Truncated {
		t.Errorf("result %+v", res)
	}
	body = map[string]any{"command": "test-exit", "args": []string{"7"}}
	res = mgmt.CommandResult{}
	if code := manage(t, r.base, "POST", "/extensions/commands/run", body, &res); code != 200 || res.ExitCode != 7 || res.Failed != nil {
		t.Errorf("a run that exits 7: %d %+v", code, res)
	}
	body = map[string]any{"command": "test-sleep"}
	res = mgmt.CommandResult{}
	if code := manage(t, r.base, "POST", "/extensions/commands/run", body, &res); code != 200 || res.Failed == nil || res.Failed.Code != "extension_timeout" || res.Out != "sleeping\n" {
		t.Errorf("a run that passes its limit: %d %+v", code, res)
	}
}

func TestACommandPastItsTimeoutEndsWithExtensionTimeout(t *testing.T) {
	r := startCommandRig(t, 0, "testcommand")
	began := time.Now()
	run := r.mustRun(mgmt.CommandRunRequest{Command: "test-sleep", Stream: true})
	took := time.Since(began)
	if run.exit != nil || run.fail == nil || run.fail.Code != "extension_timeout" || !strings.Contains(run.fail.Message, "1s") || run.out != "sleeping\n" {
		t.Fatalf("run %+v, want the output and then extension_timeout naming 1s", run)
	}
	if took < 900*time.Millisecond || took > 8*time.Second {
		t.Errorf("the run took %s, want about its limit of 1s", took)
	}
	r.logs.waitFor(t, "command test-sleep of pluxy-test/commands: failed with extension_timeout after")
}

func TestACommandCannotPrintTheSecretsTheProgramHolds(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "testcommand")
	const token = "sk-e2e-command-token-0123456789"
	var reply map[string]any
	if code := manage(t, r.base, "PATCH", "/extensions/"+testCommandPkg+"/config", map[string]any{"values": map[string]any{"token": token}}, &reply); code != http.StatusOK {
		t.Fatalf("PATCH settings: %d %v", code, reply)
	}
	run := r.mustRun(mgmt.CommandRunRequest{Command: "test-token", Stream: true})
	if run.exit == nil || run.exit.Code != 0 || !strings.HasPrefix(run.out, "token=") {
		t.Fatalf("run %+v", run)
	}
	if strings.Contains(run.out, token) || strings.Contains(run.out, token[len(token)/2:]) {
		t.Errorf("the output holds the token: %q", run.out)
	}
}

func TestACommandStartsAnIdleProgramAndTheProgramIdlesAgain(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 300, "example-count")
	r.waitState(countPackage, "idle")
	if _, pid := r.state(countPackage); pid != 0 {
		t.Fatalf("the idle program still has pid %d", pid)
	}
	done := make(chan commandRun, 1)
	go func() {
		done <- r.mustRun(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"--slow", "3"}})
	}()
	r.waitState(countPackage, "active")
	time.Sleep(900 * time.Millisecond)
	if state, pid := r.state(countPackage); state != "active" || pid == 0 {
		t.Errorf("during the run the program is %q with pid %d, want active", state, pid)
	}
	run := <-done
	if run.exit == nil || run.out != "1\n2\n3\n" {
		t.Errorf("run %+v", run)
	}
	r.waitState(countPackage, "idle")
}

func TestAPackageRunsAtMostEightCommandsAtOnce(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 0, "example-count")
	ctx, cancel := context.WithCancel(context.Background())
	var started, finished sync.WaitGroup
	for range 8 {
		started.Add(1)
		finished.Add(1)
		go func() {
			defer finished.Done()
			var once sync.Once
			_ = r.client.RunCommand(ctx, mgmt.CommandRunRequest{Command: "example-count", Args: []string{"--slow", "30"}}, func(mgmt.CommandOutput) error {
				once.Do(started.Done)
				return nil
			})
		}()
	}
	started.Wait()
	api := r.apiError(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"1"}})
	if api.Status != http.StatusTooManyRequests || api.Code != "rate_limit" || !strings.Contains(api.Message, "8") {
		t.Errorf("the ninth run: %+v, want 429 rate_limit", api)
	}
	cancel()
	finished.Wait()
	deadline := time.Now().Add(10 * time.Second)
	for {
		run, err := r.run(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"1"}})
		if err == nil && run.out == "1\n" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("after the eight runs ended: %+v, %v", run, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestACommandOfAPackageThatCannotStartIsRefusedWith503(t *testing.T) {
	t.Parallel()
	r := startCommandRig(t, 300, "example-count")
	r.waitState(countPackage, "idle")
	var program string
	_ = filepath.WalkDir(filepath.Join(r.dir, "packages"), func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() == testenv.Exe("count") {
			program = p
		}
		return nil
	})
	if program == "" {
		t.Fatal("the installed package has no program")
	}
	original, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program+".new", append(original, "changed"...), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(program+".new", program); err != nil {
		t.Fatal(err)
	}
	api := r.apiError(mgmt.CommandRunRequest{Command: "example-count", Args: []string{"1"}, Stream: true})
	if api.Status != http.StatusServiceUnavailable || api.Code != "unavailable" || !strings.Contains(api.Message, "pluxy/example-count") {
		t.Errorf("refusal %+v, want 503 unavailable naming the package", api)
	}
}

func TestACommandInSafeModeIsRefusedWith503(t *testing.T) {
	t.Parallel()
	cfg := hookConfig(t.TempDir(), map[string]any{})
	base, _, _ := runCoreArgs(t, cfg, append(noWatch, "-safe-mode")...)
	r := &commandRig{t: t, base: base, client: &mgmt.Client{URL: base, Key: managementKey}}
	api := r.apiError(mgmt.CommandRunRequest{Command: "example-count"})
	if api.Status != http.StatusServiceUnavailable || api.Code != "unavailable" || !strings.Contains(api.Message, "safe mode") {
		t.Errorf("refusal %+v, want 503 unavailable naming safe mode", api)
	}
	if got, err := r.client.Commands(context.Background()); err != nil || len(got) != 0 {
		t.Errorf("commands in safe mode: %+v, %v, want none", got, err)
	}
}
