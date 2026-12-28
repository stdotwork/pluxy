package main

import (
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/server"
	"github.com/stdotwork/pluxy/internal/service"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func (f *fakeWalk) yes(args ...string) (setupReport, string, string, int) {
	out, errOut, code := runWithTerminalsTTY(f.srv, false, false, false, nil, append([]string{"setup", "--yes", "--json"}, args...)...)
	var rep setupReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		return rep, out, errOut, code
	}
	return rep, out, errOut, code
}

func stepOf(t *testing.T, rep setupReport, step string) setupStep {
	t.Helper()
	for _, st := range rep.Steps {
		if st.Step == step {
			return st
		}
	}
	t.Fatalf("no step %q in %+v", step, rep.Steps)
	return setupStep{}
}

func TestSetupYesStopsAtTheSignInAndNamesIt(t *testing.T) {
	f := freshWalk(t)
	rep, out, errOut, code := f.yes()
	if code != exitWaiting {
		t.Fatalf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", code, exitWaiting, out, errOut)
	}
	if st := stepOf(t, rep, "install"); st.State != stepDone || len(st.Did) == 0 || st.Did[0] != "pluxy/claude" {
		t.Errorf("install = %+v", st)
	}
	if st := stepOf(t, rep, "accounts"); st.State != stepWaiting || len(st.Next) != 1 || st.Next[0] != "pluxy account add pluxy/claude" {
		t.Errorf("accounts = %+v", st)
	}
	if st := stepOf(t, rep, "tools"); st.State != stepWaiting {
		t.Errorf("tools = %+v, want waiting for an account", st)
	}
	if st := stepOf(t, rep, "done"); st.State != stepOpen {
		t.Errorf("done = %+v", st)
	}
	if rep.Finished || strings.Join(rep.Next, "|") != "pluxy account add pluxy/claude|pluxy setup --yes" {
		t.Errorf("finished %v, next %q", rep.Finished, rep.Next)
	}
	if f.called("POST /setup/clients/claude-code/connect") != 0 || f.called("POST /setup/done") != 0 || f.called("POST /accounts") != 0 {
		t.Errorf("calls: %v", f.calls)
	}
}

func TestSetupYesConnectsToolsAndFinishesOnceAnAccountWorks(t *testing.T) {
	f := freshWalk(t)
	f.pick("pluxy/claude")["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	rep, out, errOut, code := f.yes()
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if st := stepOf(t, rep, "tools"); st.State != stepDone || len(st.Did) != 1 || st.Did[0] != "claude-code" {
		t.Errorf("tools = %+v", st)
	}
	if !rep.Finished || strings.Join(rep.Next, "|") != "pluxy tool test claude-code" {
		t.Errorf("finished %v, next %q", rep.Finished, rep.Next)
	}
	if f.called("POST /setup/done") != 1 {
		t.Errorf("calls: %v", f.calls)
	}
	if strings.Count(strings.TrimSpace(out), "\n") != 0 {
		t.Errorf("stdout is not one JSON line:\n%s", out)
	}
}

func TestSetupYesNamesTheProviderOfWorkingAccountsThatShareAName(t *testing.T) {
	f := freshWalk(t)
	f.pick("pluxy/claude")["installed"] = true
	f.pick("pluxy/codex")["installed"] = true
	ok := map[string]any{"state": "ok"}
	f.accounts = []map[string]any{
		{"id": "a1", "name": "sam@example.com", "extension": "pluxy/claude", "state": "active", "health": ok},
		{"id": "a2", "name": "sam@example.com", "extension": "pluxy/codex", "state": "active", "health": ok},
		{"id": "a3", "name": "Work", "extension": "pluxy/codex", "state": "active", "health": ok},
	}
	rep, out, errOut, code := f.yes()
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if st := stepOf(t, rep, "accounts"); st.Text != "working accounts: sam@example.com (pluxy/claude), sam@example.com (pluxy/codex) and Work" {
		t.Errorf("accounts = %q", st.Text)
	}
}

func TestSetupYesHumanOutputSaysEachStep(t *testing.T) {
	f := freshWalk(t)
	out, errOut, code := runWithTerminalsTTY(f.srv, false, false, false, nil, "setup", "--yes")
	if code != exitWaiting {
		t.Fatalf("exit %d\n%s\n%s", code, out, errOut)
	}
	wantAll(t, "stdout", out, "Found: coding tools Claude Code", "Install: installed Claude", "Accounts: waiting for a sign-in to Claude",
		"  next: pluxy account add pluxy/claude", "Tools: waiting for a working account", "Done: not finished yet: signing in to an account and connecting a coding tool still to do",
		"Setup is not finished: do what the steps above say, then run pluxy setup --yes again.")
}

func TestSetupYesToolChoices(t *testing.T) {
	working := func(t *testing.T) *fakeWalk {
		f := freshWalk(t)
		f.pick("pluxy/claude")["installed"] = true
		f.clients = append(f.clients, walkClient("codex", "Codex", "0.1", "not-configured", true))
		f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
		return f
	}
	t.Run("one", func(t *testing.T) {
		f := working(t)
		rep, _, _, code := f.yes("--tool", "codex")
		if code != exitOK || f.called("POST /setup/clients/codex/connect") != 1 || f.called("POST /setup/clients/claude-code/connect") != 0 {
			t.Errorf("exit %d, report %+v, calls %v", code, rep, f.calls)
		}
	})
	t.Run("none", func(t *testing.T) {
		f := working(t)
		rep, _, _, code := f.yes("--tool", "none")
		if code != exitOK || stepOf(t, rep, "tools").State != stepOpen || f.called("POST /setup/clients/codex/connect")+f.called("POST /setup/clients/claude-code/connect") != 0 {
			t.Errorf("exit %d, report %+v, calls %v", code, rep, f.calls)
		}
	})
	t.Run("unknown", func(t *testing.T) {
		f := working(t)
		rep, _, _, code := f.yes("--tool", "vim")
		if code != exitFailed || stepOf(t, rep, "tools").State != stepFailed || !strings.Contains(stepOf(t, rep, "tools").Text, "claude-code, codex") {
			t.Errorf("exit %d, report %+v", code, rep)
		}
	})
}

func TestSetupYesLeavesCLIProxyAPIUnlessToldWhatToDo(t *testing.T) {
	authDir := filepath.Join(t.TempDir(), ".cli-proxy-api")
	cpaConfig := filepath.Join(authDir, "config.yaml")
	cpa := func(t *testing.T) *fakeWalk {
		f := freshWalk(t)
		f.imports = []map[string]any{{"kind": "cliproxyapi", "config": cpaConfig, "auth_dir": authDir, "accounts": 2, "address": "127.0.0.1:8317"}}
		return f
	}
	t.Run("leave", func(t *testing.T) {
		f := cpa(t)
		rep, _, _, _ := f.yes()
		st := stepOf(t, rep, "switch")
		if st.State != stepOpen || strings.Join(st.Next, "|") != "pluxy setup --yes --cpa switch|pluxy setup --yes --cpa copy" || f.called("POST /setup/switch") != 0 {
			t.Errorf("switch = %+v, calls %v", st, f.calls)
		}
	})
	t.Run("ambiguous", func(t *testing.T) {
		f := cpa(t)
		f.imports = append(f.imports, map[string]any{"kind": "cliproxyapi", "config": "~/other/config.yaml", "accounts": 1})
		rep, out, errOut, code := f.yes("--cpa", "switch")
		if code != exitFailed || stepOf(t, rep, "switch").State != stepFailed || f.called("POST /setup/switch") != 0 || !strings.Contains(out+errOut, "several CLIProxyAPI") {
			t.Errorf("exit %d %s %s calls %v", code, out, errOut, f.calls)
		}
	})
	t.Run("switch", func(t *testing.T) {
		f := cpa(t)
		rep, _, _, _ := f.yes("--cpa", "switch")
		got := f.sent("POST /setup/switch")
		if st := stepOf(t, rep, "switch"); st.State != stepDone || len(got) != 1 || got[0]["dry_run"] == true || got[0]["config"] != cpaConfig {
			t.Errorf("switch = %+v, sent %v", st, got)
		}
	})
	t.Run("skip", func(t *testing.T) {
		f := cpa(t)
		rep, _, _, _ := f.yes("--cpa", "skip")
		if st := stepOf(t, rep, "switch"); st.State != stepSkipped || f.called("POST /setup/skip") != 1 {
			t.Errorf("switch = %+v, calls %v", st, f.calls)
		}
	})
}

func TestSetupChoicesNeedYes(t *testing.T) {
	f := freshWalk(t)
	for _, args := range [][]string{{"--cpa", "copy"}, {"--pick", "pluxy/claude"}, {"--tool", "codex"}, {"--update-check"}} {
		_, errOut, code := runWithTerminalsTTY(f.srv, false, false, false, nil, append([]string{"setup"}, args...)...)
		if code != exitUsage || !strings.Contains(errOut, "add --yes") {
			t.Errorf("%v: exit %d, %s", args, code, errOut)
		}
	}
	for _, args := range [][]string{{"--yes", "--cpa", "move"}, {"--yes", "--start", "docker"}} {
		_, errOut, code := runWithTerminalsTTY(f.srv, false, false, false, nil, append([]string{"setup"}, args...)...)
		if code != exitUsage || !strings.Contains(errOut, "give ") {
			t.Errorf("%v: exit %d, %s", args, code, errOut)
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("core was called: %v", f.calls)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	port, err := testenv.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

func serveAsCore(t *testing.T, f *fakeWalk, config string) {
	t.Helper()
	cfg, err := server.LoadConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			w.Write([]byte("ok"))
			return
		}
		f.serve(w, r)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	if err := os.MkdirAll(filepath.Dir(core.LocalKeyPath(config)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(core.LocalKeyPath(config), []byte("local-key\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func freshHome(t *testing.T, port int) (string, func(string) string) {
	dir := t.TempDir()
	env := map[string]string{"HOME": dir, "XDG_DATA_HOME": filepath.Join(dir, "data"), "XDG_CONFIG_HOME": filepath.Join(dir, "config"), "PLUXY_INIT_PORT": strconv.Itoa(port)}
	config, err := os.MkdirTemp(dir, "pluxy")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(config, "config.json"), func(k string) string { return env[k] }
}

func runFresh(getenv func(string) string, args ...string) (string, string, int) {
	var out, errOut strings.Builder
	code := runCLIWithInput(args, strings.NewReader(""), &out, &errOut, getenv, false)
	return out.String(), errOut.String(), code
}

func TestSetupYesStartsPluxyAsAProcessWhenNoneRuns(t *testing.T) {
	f := freshWalk(t)
	f.pick("pluxy/claude")["installed"] = true
	f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
	config, getenv := freshHome(t, freePort(t))
	var started []string
	old, oldExe := spawnCore, executable
	executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
	spawnCore = func(program string, args []string, dir string, log *os.File) (spawned, error) {
		started = append([]string{program}, args...)
		serveAsCore(t, f, config)
		return spawned{pid: 4242, exited: make(chan error), stop: func() {}}, nil
	}
	t.Cleanup(func() { spawnCore, executable = old, oldExe })
	out, errOut, code := runFresh(getenv, "setup", "--yes", "--json", "--start", "process", "--config", config)
	if code != exitOK {
		t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out, errOut)
	}
	if strings.Join(started, " ") != "/opt/pluxy/pluxy serve -config "+config {
		t.Errorf("started %q", started)
	}
	var rep setupReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if rep.Core.How != startProcess || rep.Core.PID != 4242 || rep.Core.Config != config || !strings.HasPrefix(rep.Core.URL, "http://127.0.0.1:") ||
		rep.Core.Log != filepath.Join(filepath.Dir(config), "logs", "background.log") {
		t.Errorf("core = %+v", rep.Core)
	}
	if _, err := os.Stat(config); err != nil {
		t.Errorf("no first config written: %v", err)
	}
	if !rep.Finished {
		t.Errorf("report = %+v", rep)
	}
}

func TestSetupOnATakenPortSaysToRunSetupAgain(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	config, getenv := freshHome(t, ln.Addr().(*net.TCPAddr).Port)
	fakeService(t, config)
	for _, start := range startWays[:2] {
		_, errOut, code := runFresh(getenv, "setup", "--yes", "--start", start, "--config", config)
		if code != exitFailed || !strings.Contains(errOut, "is in use by another program") ||
			!strings.Contains(errOut, "then run pluxy setup --yes again") || strings.Contains(errOut, "service install") {
			t.Errorf("--start %s: exit %d\n%s", start, code, errOut)
		}
	}
}

func TestSetupWithoutYesStartsNothingWithoutATerminal(t *testing.T) {
	config, getenv := freshHome(t, freePort(t))
	old := spawnCore
	spawnCore = func(string, []string, string, *os.File) (spawned, error) {
		t.Fatal("started a core")
		return spawned{}, nil
	}
	t.Cleanup(func() { spawnCore = old })
	_, errOut, code := runFresh(getenv, "setup", "--config", config)
	if code != exitNotFound || !strings.Contains(errOut, "pluxy setup --yes starts pluxy on this computer and sets it up") {
		t.Errorf("exit %d\n%s", code, errOut)
	}
	_, errOut, code = runFresh(getenv, "setup", "--yes", "--start", "no", "--config", config)
	if code != exitNotFound || !strings.Contains(errOut, "--start no was given") {
		t.Errorf("--start no: exit %d\n%s", code, errOut)
	}
	if _, err := os.Stat(config); err == nil {
		t.Errorf("a config was written")
	}
}

func TestSetupWalkOffersToStartPluxy(t *testing.T) {
	for answer, starts := range map[string]bool{"\n": true, "3\n": false} {
		t.Run(strings.TrimSpace(answer), func(t *testing.T) {
			f := freshWalk(t)
			config, getenv := freshHome(t, freePort(t))
			started := false
			old, oldExe, oldSystemd := spawnCore, executable, newService
			executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
			newService = func(func(string) string) (service.Manager, error) { return nil, service.ErrUnsupported }
			spawnCore = func(string, []string, string, *os.File) (spawned, error) {
				started = true
				serveAsCore(t, f, config)
				return spawned{pid: 4242, exited: make(chan error), stop: func() {}}, nil
			}
			oldOut, oldErr := stdoutIsTerminal, stderrIsTerminal
			stdoutIsTerminal = func(io.Writer) bool { return true }
			stderrIsTerminal = func(io.Writer) bool { return true }
			t.Cleanup(func() {
				spawnCore, executable, newService, stdoutIsTerminal, stderrIsTerminal = old, oldExe, oldSystemd, oldOut, oldErr
			})
			var out, errOut strings.Builder
			code := runCLIWithInput([]string{"setup", "--config", config}, strings.NewReader(answer+"\n\nn\n\n\n"), &out, &errOut, getenv, true)
			wantAll(t, "stdout", out.String(), "pluxy is not running on this computer. Setup can start it in the background", "no background service manager pluxy can use")
			wantAll(t, "stdout", out.String(), "How do you want to use pluxy?", "1. Sign in on this computer", "2. Use accounts from another computer", "3. Manage another computer without linking")
			wantAll(t, "stderr", errOut.String(), "Answer [1/2/3, Enter for 1]: ")
			if started != starts {
				t.Fatalf("started %v, want %v\nstdout:\n%s\nstderr:\n%s", started, starts, out.String(), errOut.String())
			}
			if !starts {
				if code != exitOK {
					t.Errorf("exit %d", code)
				}
				wantAll(t, "stdout", out.String(), "pluxy setup --url http://<address>:7589 --key <management key>", "PLUXY_URL and PLUXY_MANAGEMENT_KEY", "Nothing was set up on this computer.")
				if step := regexp.MustCompile(`(?m)^\d+/\d+ `).FindString(out.String()); step != "" {
					t.Errorf("the walk went on to step %q after another computer was picked:\n%s", step, out.String())
				}
				return
			}
			if code != exitOK {
				t.Fatalf("exit %d\nstdout:\n%s\nstderr:\n%s", code, out.String(), errOut.String())
			}
			wantAll(t, "stdout", out.String(), "pluxy is running in the background at http://127.0.0.1:", "(process 4242), until this computer restarts", "1/5 Found", "Setup is finished.")
		})
	}
}

func TestSetupYesInstallsTheProviderCopiedAccountsNeed(t *testing.T) {
	f := freshWalk(t)
	f.pick("pluxy/claude")["installed"] = true
	f.picks = append(f.picks, walkPick("pluxy/openai-compatible", "provider", "OpenAI-compatible", false, false, ""))
	f.accounts = []map[string]any{{"id": "upstream-1", "name": "upstream", "extension": "pluxy/openai-compatible", "state": "active", "health": map[string]any{"state": "ok"}}}
	rep, out, errOut, _ := f.yes()
	if st := stepOf(t, rep, "install"); st.State != stepDone || !slices.Contains(st.Did, "pluxy/openai-compatible") {
		t.Errorf("install = %+v\n%s\n%s", st, out, errOut)
	}
}

func TestSetupWalkTicksTheProviderCopiedAccountsNeed(t *testing.T) {
	f := freshWalk(t)
	f.pick("pluxy/claude")["suggested"] = false
	f.picks = append(f.picks, walkPick("pluxy/openai-compatible", "provider", "OpenAI-compatible", false, false, ""))
	f.accounts = []map[string]any{{"id": "upstream-1", "name": "upstream", "extension": "pluxy/openai-compatible", "state": "active", "health": map[string]any{"state": "ok"}}}
	out, errOut, _ := f.walk("\n\n")
	wantAll(t, "stdout", out, "[x] Other service: an account pluxy already has uses it")
	if got := f.sent("POST /setup/apply"); len(got) != 1 || got[0]["picks"].([]any)[0] != "pluxy/openai-compatible" {
		t.Errorf("apply: %v\n%s\n%s", got, out, errOut)
	}
}

func TestSetupStopsABackgroundProcessThatNeverAnswers(t *testing.T) {
	config, getenv := freshHome(t, freePort(t))
	stopped := false
	old, oldExe, oldWait := spawnCore, executable, processWait
	executable = func() (string, error) { return "/opt/pluxy/pluxy", nil }
	processWait = 500 * time.Millisecond
	spawnCore = func(string, []string, string, *os.File) (spawned, error) {
		return spawned{pid: 4242, exited: make(chan error), stop: func() { stopped = true }}, nil
	}
	t.Cleanup(func() { spawnCore, executable, processWait = old, oldExe, oldWait })
	_, errOut, code := runFresh(getenv, "setup", "--yes", "--start", "process", "--config", config)
	if code != exitFailed || !stopped || !strings.Contains(errOut, "did not answer") || !strings.Contains(errOut, "so setup stopped it again") {
		t.Errorf("exit %d, stopped %v\n%s", code, stopped, errOut)
	}
}

func TestAccountAddLineNamesTheValuesAKeySignInNeeds(t *testing.T) {
	methods := management.LoginMethodsReply{Extensions: []management.LoginMethods{
		{Extension: "pluxy/openai-compatible", Methods: []protocol.LoginMethod{{Method: "api_key", Kind: "input", Inputs: []protocol.LoginInput{
			{Name: "base_url"}, {Name: "api_key", Secret: true}, {Name: "wire_api", Optional: true}}}}},
		{Extension: "pluxy/claude", Methods: []protocol.LoginMethod{{Method: "oauth"}, {Method: "api_key", Inputs: []protocol.LoginInput{{Name: "api_key", Secret: true}}}}},
	}}
	if line, secret := accountAddLine(methods, "pluxy/openai-compatible"); line != "pluxy account add pluxy/openai-compatible --input base_url=<base_url>" || !secret {
		t.Errorf("%q %v", line, secret)
	}
	if line, secret := accountAddLine(methods, "pluxy/claude"); line != "pluxy account add pluxy/claude" || secret {
		t.Errorf("%q %v", line, secret)
	}
	if line, _ := accountAddLine(management.LoginMethodsReply{}, "pluxy/gemini"); line != "pluxy account add pluxy/gemini" {
		t.Errorf("%q", line)
	}
}

func TestSetupYesChecksCurrentProviders(t *testing.T) {
	ext := func(state string, current bool) map[string]any {
		return map[string]any{"id": "pluxy/claude", "state": state, "current": current}
	}
	for _, tc := range []struct {
		state              string
		current, available bool
	}{
		{"active", true, true}, {"idle", true, true}, {"active", false, false},
		{"draining", false, false}, {"stopped", true, false}, {"quarantined", true, false},
	} {
		f := freshWalk(t)
		f.picks = f.picks[:1]
		f.picks[0]["installed"] = true
		f.extensions = []map[string]any{ext(tc.state, tc.current), ext("draining", false)}
		f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
		rep, out, errOut, _ := f.yes()
		if !tc.available {
			summary := stepOf(t, rep, "done").Text
			wantNone(t, "done", summary, "installing a kind of AI account", "signing in to an account")
			wantAll(t, "done", summary, "pluxy ext list")
		}
		if !tc.available && (!slices.Contains(rep.Next, "pluxy ext list") || slices.Contains(rep.Next, "pluxy account add pluxy/claude")) {
			t.Errorf("%+v: next commands %q", tc, rep.Next)
		}
		if rep.Finished != tc.available || (f.called("POST /setup/clients/claude-code/connect") != 0) != tc.available {
			t.Errorf("%+v: %s %s calls %v", tc, out, errOut, f.calls)
		}
	}
}

func TestSetupYesRetryKeepsExplicitPick(t *testing.T) {
	f := freshWalk(t)
	const digest = "5b5f1d0c5b0a4a9a8f4e8d5d3c9d3a1f0e7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	f.gates = map[string]map[string]any{"pluxy/codex": {"id": "pluxy/codex", "version": "1.0.0", "sha256": digest, "tier": "unverified"}}
	rep, _, _, _ := f.yes("--pick", "pluxy/codex", "--tool", "none", "--start", "no")
	next := stepOf(t, rep, "install").Next
	if len(next) != 1 {
		t.Fatalf("retry = %v", next)
	}
	args, ok := strings.CutPrefix(next[0], "pluxy setup --yes ")
	if !ok {
		t.Fatalf("retry = %v", next)
	}
	rep, out, errOut, _ := f.yes(strings.Fields(args)...)
	if stepOf(t, rep, "tools").State != stepOpen || stepOf(t, rep, "install").State != stepDone || f.pick("pluxy/codex")["installed"] != true || f.pick("pluxy/claude")["installed"] == true {
		t.Errorf("retry %v: %s %s sent %v", next, out, errOut, f.sent("POST /setup/apply"))
	}
	if !slices.Contains(rep.Next, "pluxy setup --yes --pick pluxy/codex --tool none --start no") {
		t.Errorf("resume after sign-in = %v", rep.Next)
	}
}

func TestSetupYesSavesUpdateChoiceOnce(t *testing.T) {
	for _, tc := range []struct{ installed, fail bool }{{false, false}, {true, false}, {true, true}, {false, true}} {
		f := freshWalk(t)
		f.picks = f.picks[:1]
		f.picks[0]["installed"] = tc.installed
		f.updateError = tc.fail
		f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
		rep, out, errOut, code := f.yes("--tool", "none", "--update-check=false")
		got := f.sent("POST /setup/apply")
		if len(got) != 1 || got[0]["update_check"] != false {
			t.Errorf("%+v: sent %v", tc, got)
		}
		if tc.fail {
			if code != exitFailed || rep.Finished || f.called("POST /setup/done") != 0 || !strings.Contains(out+errOut, "cannot save preference") || !strings.Contains(strings.Join(rep.Next, " "), "--update-check=false") {
				t.Errorf("exit %d %s %s calls %v", code, out, errOut, f.calls)
			}
		} else if code != exitOK || !rep.Finished {
			t.Errorf("%+v: exit %d %s %s", tc, code, out, errOut)
		}
	}
}

func TestSetupYesWhenCPAIsRescanned(t *testing.T) {
	f := freshWalk(t)
	f.imports = []map[string]any{{"kind": "cliproxyapi", "config": "~/cpa/config.yaml", "accounts": 2, "address": "127.0.0.1:8317"}}
	f.dropImports = true
	rep, out, errOut, code := f.yes("--cpa", "switch")
	if code != exitFailed || rep.Finished || f.called("POST /setup/switch") != 0 || !strings.Contains(stepOf(t, rep, "switch").Text, "CLIProxyAPI") {
		t.Errorf("%s %s calls %v", out, errOut, f.calls)
	}
}

func TestSetupStopsWhenStatusIsUnavailable(t *testing.T) {
	for _, interactive := range []bool{true, false} {
		f := freshWalk(t)
		f.pick("pluxy/claude")["installed"] = true
		f.accounts = []map[string]any{{"id": "a1", "name": "Work", "extension": "pluxy/claude", "state": "active", "health": map[string]any{"state": "ok"}}}
		f.statusError = true
		var code int
		var out, errOut string
		if interactive {
			out, errOut, code = f.walk("\n\n\n\n")
		} else {
			_, out, errOut, code = f.yes()
		}
		if code == exitOK || !strings.Contains(out+errOut, "status unavailable") || f.called("POST /setup/clients/claude-code/connect") != 0 || f.called("POST /setup/done") != 0 {
			t.Errorf("interactive %v: exit %d %s %s calls %v", interactive, code, out, errOut, f.calls)
		}
	}
}

func TestSetupYesKeepsExplicitTarget(t *testing.T) {
	for _, mode := range []string{"url", "config", "unsafe URL"} {
		t.Run(mode, func(t *testing.T) {
			f := freshWalk(t)
			key := newAccountID()
			cfg := filepath.Join(t.TempDir(), "work setup", "config.json")
			writeConfig(t, cfg, f.srv.Listener.Addr().(*net.TCPAddr).Port, key)
			flags := []string{"--config", cfg}
			if mode != "config" {
				address := f.srv.URL
				if mode == "unsafe URL" {
					address = strings.Replace(address, "://", "://test:"+key+"@", 1)
				}
				flags = []string{"--url", address, "--key", key}
			}
			out, errOut, code := runFresh(noEnv, append([]string{"setup", "--yes", "--json", "--start", "no"}, flags...)...)
			var rep setupReport
			if code != exitWaiting || json.Unmarshal([]byte(out), &rep) != nil || len(rep.Next) < 2 {
				t.Fatalf("exit %d, %d next commands", code, len(rep.Next))
			}
			if strings.Contains(out+errOut, key) {
				t.Error("setup echoed a credential")
			}
			if mode == "unsafe URL" && rep.Core.URL != "" {
				t.Error("unsafe URL in report")
			}
			for _, cmd := range rep.Next {
				args, err := examplePluxyArgs(cmd)
				if err != nil {
					t.Fatal(err)
				}
				index := slices.Index(args, flags[0])
				want := flags[1]
				if mode == "unsafe URL" {
					want = "<core address>"
				}
				if index < 0 || index+1 >= len(args) || args[index+1] != want {
					t.Fatalf("missing target in %s command", args[0])
				}
				if args[0] == "setup" && mode == "config" {
					before := f.called("GET /setup")
					_, _, code := runFresh(noEnv, args...)
					if code != exitWaiting || f.called("GET /setup") == before {
						t.Fatalf("retry missed the selected core, exit %d", code)
					}
				}
			}
		})
	}
}
