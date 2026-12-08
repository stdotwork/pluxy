package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cpa"
	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	switchMgmtKey  = "fake-mgmt-key"
	cpaClientKey   = "fake-cpa-client-key"
	switchLoginOld = "fake-access-old"
)

type fakeListeners struct {
	mu     sync.Mutex
	addrs  []string
	open   map[string]net.Listener
	refuse error
	health int
	listen []string
	closed []string
}

func newFakeListeners(t *testing.T, original string) *fakeListeners {
	t.Helper()
	l := &fakeListeners{addrs: []string{original}, open: map[string]net.Listener{}, health: http.StatusOK}
	t.Cleanup(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, ln := range l.open {
			ln.Close()
		}
	})
	return l
}

func (l *fakeListeners) Listen(addr string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listen = append(l.listen, addr)
	if l.refuse != nil {
		return "", l.refuse
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return "", err
	}
	status := l.health
	go func() {
		_ = (&http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) })}).Serve(ln)
	}()
	bound := ln.Addr().String()
	l.open[bound] = ln
	l.addrs = append(l.addrs, bound)
	return bound, nil
}

func (l *fakeListeners) Close(bound string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = append(l.closed, bound)
	if !slices.Contains(l.addrs, bound) {
		return fmt.Errorf("not open: %s", bound)
	}
	l.addrs = slices.DeleteFunc(l.addrs, func(a string) bool { return a == bound })
	if ln, ok := l.open[bound]; ok {
		delete(l.open, bound)
		return ln.Close()
	}
	return nil
}

func (l *fakeListeners) Addrs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.addrs)
}

func (l *fakeListeners) listened() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.listen)
}

func (l *fakeListeners) closedAddrs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.closed)
}

type fakeCPAControl struct {
	mu        sync.Mutex
	calls     []string
	stopped   []cpaStart
	started   []cpaStart
	stopErr   error
	startErr  error
	afterStop func(r *cpa.Runner)
	unitOff   bool
}

func (f *fakeCPAControl) stop(_ context.Context, _ cpa.Env, r *cpa.Runner) (cpaStart, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "stop")
	if f.stopErr != nil {
		return cpaStart{}, f.stopErr
	}
	s := cpaStart{Exe: r.Exe, Args: r.Args, Cwd: r.Cwd, App: r.App}
	if r.Unit != "" {
		s = cpaStart{Unit: r.Unit, WasEnabled: !f.unitOff}
	}
	f.stopped = append(f.stopped, s)
	if f.afterStop != nil {
		f.afterStop(r)
	}
	return s, nil
}

func (f *fakeCPAControl) enabled(context.Context, string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.unitOff
}

func (f *fakeCPAControl) start(_ context.Context, s cpaStart, _, _ string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "start")
	f.started = append(f.started, s)
	return f.startErr
}

func (f *fakeCPAControl) callList() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

type switchEnv struct {
	t          *testing.T
	home       string
	proc       string
	cpaDir     string
	cpaConfig  string
	authDir    string
	cpaAddr    string
	coreConfig string
	coreListen string
	c          *Core
	ln         *fakeListeners
	ctl        *fakeCPAControl
}

var pickLoopbackAddr = freeLoopbackAddr

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

type fakeProcess struct {
	pid     int
	ppid    int
	exe     string
	argv    []string
	cwd     string
	cgroup  string
	environ []string
}

func (e *switchEnv) addProcess(p fakeProcess) {
	e.t.Helper()
	dir := filepath.Join(e.proc, strconv.Itoa(p.pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		e.t.Fatal(err)
	}
	for name, target := range map[string]string{"exe": p.exe, "cwd": p.cwd} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			e.t.Fatal(err)
		}
	}
	uid := os.Getuid()
	for name, body := range map[string]string{
		"cmdline": strings.Join(p.argv, "\x00") + "\x00",
		"cgroup":  p.cgroup,
		"stat":    fmt.Sprintf("%d (cli-proxy-api) S %d 1 1 0 -1\n", p.pid, max(p.ppid, 1)),
		"status":  fmt.Sprintf("Name:\tx\nUid:\t%d\t%d\t%d\t%d\n", uid, uid, uid, uid),
	} {
		writeTestFile(e.t, filepath.Join(dir, name), body)
	}
	if p.environ != nil {
		writeTestFile(e.t, filepath.Join(dir, "environ"), strings.Join(p.environ, "\x00")+"\x00")
	}
}

func (e *switchEnv) runner(pid int) {
	e.t.Helper()
	e.addProcess(fakeProcess{pid: pid, exe: filepath.Join(e.cpaDir, "cli-proxy-api"),
		argv: []string{filepath.Join(e.cpaDir, "cli-proxy-api"), "-config", e.cpaConfig}, cwd: e.cpaDir})
}

func (e *switchEnv) removeProcess(pid int) {
	e.t.Helper()
	if err := os.RemoveAll(filepath.Join(e.proc, strconv.Itoa(pid))); err != nil {
		e.t.Fatal(err)
	}
}

func claudeAuthFile(access, refresh string) string {
	b, _ := json.Marshal(map[string]any{"type": "claude", "access_token": access, "refresh_token": refresh,
		"email": "user@example.com", "expired": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339),
		"custom_key": "keep-me", "last_refresh": "2020-01-01T00:00:00Z"})
	return string(b)
}

func newSwitchEnv(t *testing.T, cpaAddr string) *switchEnv {
	t.Helper()
	return newSwitchEnvOn(t, cpaAddr, "")
}

func newSwitchEnvOn(t *testing.T, cpaAddr, coreListen string) *switchEnv {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	for k, v := range homeEnv(home) {
		t.Setenv(k, v)
	}
	e := &switchEnv{t: t, home: home, proc: filepath.Join(root, "proc"), cpaDir: filepath.Join(home, "cliproxyapi"),
		authDir: filepath.Join(home, "cpa-auths")}
	e.cpaConfig = filepath.Join(e.cpaDir, "config.yaml")
	if cpaAddr == "" {
		cpaAddr = pickLoopbackAddr(t)
	}
	e.cpaAddr = cpaAddr
	host, port, _ := net.SplitHostPort(cpaAddr)
	if err := os.MkdirAll(e.proc, 0o755); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, e.cpaConfig, fmt.Sprintf("host: %q\nport: %s\napi-keys: [%s]\nauth-dir: %q\n", host, port, cpaClientKey, e.authDir))
	writeTestFile(t, filepath.Join(e.authDir, "claude-a.json"), claudeAuthFile(switchLoginOld+"-a", "fake-refresh-old-a"))
	writeTestFile(t, filepath.Join(e.authDir, "claude-b.json"), claudeAuthFile(switchLoginOld+"-b", "fake-refresh-old-b"))

	e.coreListen = coreListen
	for coreListen == "" && (e.coreListen == "" || samePort(e.coreListen, cpaAddr)) {
		e.coreListen = pickLoopbackAddr(t)
	}
	e.coreConfig = filepath.Join(root, "core", "config.json")
	writeTestFile(t, e.coreConfig, `{"listen":"`+e.coreListen+`","client_keys":["fake-client-key-1"],"management_key":"`+switchMgmtKey+`"}`)
	c, err := Start(Options{ConfigPath: e.coreConfig, SafeMode: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	e.c = c
	e.ln = newFakeListeners(t, e.coreListen)
	e.ctl = &fakeCPAControl{}
	c.SetListeners(e.ln)
	c.cpaCtl = e.ctl
	c.cpaEnv = func() cpa.Env { return cpa.Env{Home: home, Proc: e.proc, UID: os.Getuid()} }
	previous := scanProcRoot
	scanProcRoot = e.proc
	t.Cleanup(func() { scanProcRoot = previous })
	return e
}

func (e *switchEnv) call(path string, body any) (int, management.SwitchReport, string) {
	e.t.Helper()
	b, _ := json.Marshal(body)
	req := httptest.NewRequest(http.MethodPost, "/v0/management"+path, bytes.NewReader(b))
	req.Header.Set("Authorization", "Bearer "+switchMgmtKey)
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	e.c.Management().ServeHTTP(rec, req)
	var rep management.SwitchReport
	_ = json.Unmarshal(rec.Body.Bytes(), &rep)
	return rec.Code, rep, rec.Body.String()
}

func (e *switchEnv) switchCPA(dry bool) (int, management.SwitchReport, string) {
	e.t.Helper()
	return e.call("/setup/switch", management.SwitchRequest{Config: e.cpaConfig, DryRun: dry})
}

func (e *switchEnv) switchBack(dry bool) (int, management.SwitchReport, string) {
	e.t.Helper()
	return e.call("/setup/switch/back", management.SwitchBackRequest{DryRun: dry})
}

func (e *switchEnv) mustSwitch() management.SwitchReport {
	e.t.Helper()
	code, rep, body := e.switchCPA(false)
	if code != http.StatusOK || !rep.Done {
		e.t.Fatalf("switch: %d %s", code, body)
	}
	return rep
}

func (e *switchEnv) mustSwitchBack() management.SwitchReport {
	e.t.Helper()
	code, rep, body := e.switchBack(false)
	if code != http.StatusOK || !rep.Done {
		e.t.Fatalf("switch back: %d %s", code, body)
	}
	return rep
}

func (e *switchEnv) stateFile(name string) string {
	return filepath.Join(StateDir(e.coreConfig), name)
}

func (e *switchEnv) fileListen() string {
	e.t.Helper()
	b, err := os.ReadFile(e.coreConfig)
	if err != nil {
		e.t.Fatal(err)
	}
	var doc struct {
		Listen string `json:"listen"`
	}
	if err := json.Unmarshal(b, &doc); err != nil {
		e.t.Fatalf("%v: %s", err, b)
	}
	return doc.Listen
}

func (e *switchEnv) snapshot() map[string]string {
	e.t.Helper()
	out := folderState(e.t, filepath.Dir(e.coreConfig))
	for k, v := range folderState(e.t, e.cpaDir) {
		out[k] = v
	}
	for k, v := range folderState(e.t, e.authDir) {
		out[k] = v
	}
	return out
}

func stepOf(rep management.SwitchReport, what string) *management.SwitchStep {
	for i := range rep.Steps {
		if rep.Steps[i].What == what {
			return &rep.Steps[i]
		}
	}
	return nil
}

func stepStatuses(rep management.SwitchReport) []string {
	var out []string
	for _, s := range rep.Steps {
		out = append(out, s.What+"="+s.Status)
	}
	return out
}

func assertNothingTaken(t *testing.T, e *switchEnv, before map[string]string) {
	t.Helper()
	if after := e.snapshot(); !mapsEqual(before, after) {
		t.Errorf("files changed:\nbefore %v\nafter  %v", before, after)
	}
	if _, err := os.Stat(e.stateFile(switchFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the switch record exists: %v", err)
	}
	if calls := e.ctl.callList(); len(calls) != 0 {
		t.Errorf("CLIProxyAPI was touched: %v", calls)
	}
	if got := e.ln.listened(); len(got) != 0 {
		t.Errorf("core listened on %v", got)
	}
	if got := e.c.Config().Listen; got != e.coreListen {
		t.Errorf("core listens on %s, want %s", got, e.coreListen)
	}
	if slices.Contains(e.c.Config().ClientKeys, cpaClientKey) {
		t.Errorf("the CLIProxyAPI client key came across")
	}
}

func TestSwitchFromCPATakesItsAddress(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }

	before := scanSetup(t, e.c, switchMgmtKey)
	if len(before.Found.Imports) != 1 || before.Found.Imports[0].Running == nil || before.Found.Imports[0].Running.PID != 4242 ||
		before.Found.Imports[0].Address != e.cpaAddr || before.Found.Imports[0].Switched != nil {
		t.Fatalf("the setup before: %+v", before.Found.Imports)
	}

	rep := e.mustSwitch()
	if rep.DryRun || rep.Address != e.cpaAddr {
		t.Errorf("report %+v", rep)
	}
	for what, want := range map[string]string{
		"import":                                 management.SwitchStepDone,
		"stop CLIProxyAPI":                       management.SwitchStepDone,
		"answer on " + displayAddress(e.cpaAddr): management.SwitchStepDone,
	} {
		if s := stepOf(rep, what); s == nil || s.Status != want {
			t.Errorf("step %q: %+v, want status %s (all: %v)", what, s, want, stepStatuses(rep))
		}
	}
	for _, s := range rep.Steps {
		if s.Status == management.SwitchStepFailed {
			t.Errorf("step failed: %+v", s)
		}
	}
	if rep.Import == nil || len(rep.Import.Brought) == 0 {
		t.Errorf("no import report: %+v", rep.Import)
	}

	if got := e.fileListen(); got != e.cpaAddr {
		t.Errorf("the config file's listen is %q, want %q", got, e.cpaAddr)
	}
	if got := e.c.Config().Listen; got != e.cpaAddr {
		t.Errorf("core's live listen is %q, want %q", got, e.cpaAddr)
	}
	if !slices.Contains(e.c.Config().ClientKeys, cpaClientKey) {
		t.Errorf("client keys %v lack CLIProxyAPI's", e.c.Config().ClientKeys)
	}
	if calls := e.ctl.callList(); !slices.Equal(calls, []string{"stop"}) {
		t.Errorf("CLIProxyAPI calls %v", calls)
	}
	if got := e.ln.listened(); !slices.Equal(got, []string{e.cpaAddr}) {
		t.Errorf("core listened on %v, want [%s]", got, e.cpaAddr)
	}
	if !slices.Contains(e.ln.Addrs(), e.cpaAddr) || !slices.Contains(e.ln.Addrs(), e.coreListen) {
		t.Errorf("core answers on %v", e.ln.Addrs())
	}

	b, err := os.ReadFile(e.stateFile(switchFileName))
	if err != nil {
		t.Fatalf("no switch record: %v", err)
	}
	var rec switchRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Config != e.cpaConfig || rec.Address != e.cpaAddr || rec.Before != e.coreListen || rec.CPA == nil ||
		rec.CPA.Exe != filepath.Join(e.cpaDir, "cli-proxy-api") || len(rec.Accounts) != 2 {
		t.Errorf("record %+v", rec)
	}

	after, body := getSetup(t, e.c, switchMgmtKey)
	if len(after.Found.Imports) != 1 {
		t.Fatalf("setup imports: %s", body)
	}
	im := after.Found.Imports[0]
	if im.Switched == nil || im.Switched.Address != e.cpaAddr || im.Switched.Before != e.coreListen || im.Running != nil || im.Address != e.cpaAddr {
		t.Errorf("the import after the switch: %+v switched %+v", im, im.Switched)
	}
	if strings.Contains(body, "fake-refresh-old") || strings.Contains(body, switchLoginOld) {
		t.Errorf("GET /setup holds a secret: %s", body)
	}
}

func TestSwitchFromCPADryRunChangesNothing(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	before := e.snapshot()

	code, rep, body := e.switchCPA(true)
	if code != http.StatusOK || !rep.DryRun || rep.Done {
		t.Fatalf("dry run: %d %s", code, body)
	}
	for _, what := range []string{"import", "stop CLIProxyAPI", "answer on " + displayAddress(e.cpaAddr)} {
		if s := stepOf(rep, what); s == nil || s.Status != management.SwitchStepWould {
			t.Errorf("step %q: %+v (all: %v)", what, s, stepStatuses(rep))
		}
	}
	assertNothingTaken(t, e, before)
	if len(e.c.creds.Records()) != 0 {
		t.Errorf("the dry run imported accounts")
	}
	if s, _ := getSetup(t, e.c, switchMgmtKey); len(s.Found.Imports) > 0 && s.Found.Imports[0].Switched != nil {
		t.Errorf("setup says switched")
	}
}

func TestSwitchFromCPARollsBackWhenTheAddressCannotBeTaken(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.runner(4242)
		e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
		e.ln.refuse = errors.New("permission denied")

		code, rep, body := e.switchCPA(false)
		if code != http.StatusOK || rep.Done {
			t.Fatalf("switch: %d %s", code, body)
		}
		if got := e.ctl.callList(); !slices.Equal(got, []string{"stop", "start"}) {
			t.Errorf("CLIProxyAPI calls %v, want stop then start", got)
		}
		if len(e.ctl.stopped) != 1 || len(e.ctl.started) != 1 || !equalStart(e.ctl.stopped[0], e.ctl.started[0]) {
			t.Errorf("started %+v, want what stop returned: %+v", e.ctl.started, e.ctl.stopped)
		}
		take := "answer on " + displayAddress(e.cpaAddr)
		if s := stepOf(rep, take); s == nil || s.Status != management.SwitchStepFailed || !strings.Contains(s.Detail, "permission denied") {
			t.Errorf("step %q: %+v (all: %v)", take, s, stepStatuses(rep))
		}
		if s := stepOf(rep, "start CLIProxyAPI again"); s == nil || s.Status != management.SwitchStepUndone {
			t.Errorf("no undone start: %v", stepStatuses(rep))
		}
		if got := e.fileListen(); got != e.coreListen {
			t.Errorf("the config file's listen is %q, want %q", got, e.coreListen)
		}
		if got := e.c.Config().Listen; got != e.coreListen {
			t.Errorf("live listen %q", got)
		}
		if _, err := os.Stat(e.stateFile(switchFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("record exists: %v", err)
		}
		if got := e.ln.Addrs(); !slices.Equal(got, []string{e.coreListen}) {
			t.Errorf("core answers on %v", got)
		}
	})

	t.Run("a listener that does not answer is closed", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.runner(4242)
		e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
		e.ln.health = http.StatusInternalServerError

		code, rep, body := e.switchCPA(false)
		if code != http.StatusOK || rep.Done {
			t.Fatalf("switch: %d %s", code, body)
		}
		if got := e.ctl.callList(); !slices.Equal(got, []string{"stop", "start"}) {
			t.Errorf("CLIProxyAPI calls %v", got)
		}
		if got := e.ln.closedAddrs(); !slices.Equal(got, []string{e.cpaAddr}) {
			t.Errorf("closed %v, want [%s]", got, e.cpaAddr)
		}
		if got := e.ln.Addrs(); !slices.Equal(got, []string{e.coreListen}) {
			t.Errorf("core answers on %v", got)
		}
		take := "answer on " + displayAddress(e.cpaAddr)
		if s := stepOf(rep, take); s == nil || s.Status != management.SwitchStepFailed {
			t.Errorf("step %q: %+v", take, s)
		}
		if got := e.fileListen(); got != e.coreListen {
			t.Errorf("the config file's listen is %q, want %q", got, e.coreListen)
		}
		if got := e.c.Config().Listen; got != e.coreListen {
			t.Errorf("core's live listen stayed %q after the rollback, want %q", got, e.coreListen)
		}
		if _, err := os.Stat(e.stateFile(switchFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("record exists: %v", err)
		}
	})
}

func equalStart(a, b cpaStart) bool {
	return a.Unit == b.Unit && a.WasEnabled == b.WasEnabled && a.Exe == b.Exe && slices.Equal(a.Args, b.Args) && a.Cwd == b.Cwd && a.App == b.App
}

func TestSwitchFromCPAStopFailureTakesNothing(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.stopErr = errors.New("PID 4242 did not stop")
	code, rep, body := e.switchCPA(false)
	if code != http.StatusOK || rep.Done {
		t.Fatalf("switch: %d %s", code, body)
	}
	if s := stepOf(rep, "stop CLIProxyAPI"); s == nil || s.Status != management.SwitchStepFailed {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if got := e.ctl.callList(); !slices.Equal(got, []string{"stop"}) {
		t.Errorf("calls %v", got)
	}
	if got := e.ln.listened(); len(got) != 0 {
		t.Errorf("core listened on %v", got)
	}
	if _, err := os.Stat(e.stateFile(switchFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("record exists: %v", err)
	}
}

func TestSwitchRefusals(t *testing.T) {
	t.Run("a system service runs it", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.addProcess(fakeProcess{pid: 300, exe: filepath.Join(e.cpaDir, "cli-proxy-api"),
			argv: []string{filepath.Join(e.cpaDir, "cli-proxy-api"), "-config", e.cpaConfig}, cwd: e.cpaDir,
			cgroup: "0::/system.slice/cliproxyapi.service\n"})
		before := e.snapshot()
		code, _, body := e.switchCPA(false)
		if code != http.StatusConflict || !strings.Contains(body, "sudo systemctl disable --now cliproxyapi.service") {
			t.Errorf("%d %s", code, body)
		}
		assertNothingTaken(t, e, before)
	})
	t.Run("two programs run it", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.runner(300)
		e.runner(301)
		before := e.snapshot()
		code, _, body := e.switchCPA(false)
		if code != http.StatusConflict || !strings.Contains(body, "2 programs run CLIProxyAPI") {
			t.Errorf("%d %s", code, body)
		}
		assertNothingTaken(t, e, before)
	})
	t.Run("already switched", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.runner(4242)
		e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
		e.mustSwitch()
		record, _ := os.ReadFile(e.stateFile(switchFileName))
		code, _, body := e.switchCPA(false)
		if code != http.StatusConflict || !strings.Contains(body, "already took over") || !strings.Contains(body, "switch back first") {
			t.Errorf("%d %s", code, body)
		}
		if again, _ := os.ReadFile(e.stateFile(switchFileName)); !bytes.Equal(record, again) {
			t.Errorf("the record changed")
		}
		if got := e.ctl.callList(); !slices.Equal(got, []string{"stop"}) {
			t.Errorf("calls %v", got)
		}
	})
	t.Run("a config outside the home folder", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		outside := filepath.Join(t.TempDir(), "config.yaml")
		writeTestFile(t, outside, "port: 19999\n")
		before := e.snapshot()
		code, _, body := e.call("/setup/switch", management.SwitchRequest{Config: outside})
		if code != http.StatusBadRequest || !strings.Contains(body, "not inside the home folder") {
			t.Errorf("%d %s", code, body)
		}
		assertNothingTaken(t, e, before)
	})
	t.Run("a config that is not named", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		code, _, body := e.call("/setup/switch", management.SwitchRequest{})
		if code != http.StatusBadRequest {
			t.Errorf("%d %s", code, body)
		}
	})
	t.Run("switch back with nothing switched", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		before := e.snapshot()
		code, _, body := e.switchBack(false)
		if code != http.StatusConflict || !strings.Contains(body, "has not taken over") {
			t.Errorf("%d %s", code, body)
		}
		assertNothingTaken(t, e, before)
	})
	t.Run("a core that cannot take another address", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.runner(4242)
		e.c.SetListeners(nil)
		before := e.snapshot()
		code, _, body := e.switchCPA(false)
		if code != http.StatusConflict || !strings.Contains(body, "cannot take another address") {
			t.Errorf("%d %s", code, body)
		}
		if after := e.snapshot(); !mapsEqual(before, after) {
			t.Errorf("files changed")
		}
		if calls := e.ctl.callList(); len(calls) != 0 {
			t.Errorf("calls %v", calls)
		}
	})
}

func TestSwitchRefusesAnAddressAnotherProgramHolds(t *testing.T) {
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	e := newSwitchEnv(t, held.Addr().String())
	before := e.snapshot()

	code, _, body := e.switchCPA(false)
	if code != http.StatusConflict || !strings.Contains(body, "another program") || !strings.Contains(body, held.Addr().String()) {
		t.Errorf("%d %s", code, body)
	}
	assertNothingTaken(t, e, before)
	if len(e.c.creds.Records()) != 0 {
		t.Errorf("accounts were imported")
	}

	code, _, body = e.switchCPA(true)
	if code != http.StatusConflict {
		t.Errorf("dry run: %d %s", code, body)
	}
}

func accountByID(t *testing.T, e *switchEnv, id string) (disabled bool) {
	t.Helper()
	for _, r := range e.c.creds.Records() {
		if r.ID == id {
			return r.Disabled
		}
	}
	t.Fatalf("no account %s among %d", id, len(e.c.creds.Records()))
	return false
}

func TestSwitchBack(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	e.mustSwitch()

	rep := e.mustSwitchBack()
	if rep.DryRun || rep.Address != e.coreListen {
		t.Errorf("report %+v", rep)
	}
	move := "answer on " + displayAddress(e.coreListen) + " again"
	if s := stepOf(rep, move); s == nil || s.Status != management.SwitchStepDone {
		t.Errorf("step %q: %v", move, stepStatuses(rep))
	}
	if s := stepOf(rep, "start CLIProxyAPI"); s == nil || s.Status != management.SwitchStepDone {
		t.Errorf("start step: %v", stepStatuses(rep))
	}
	if got := e.fileListen(); got != e.coreListen {
		t.Errorf("the config file's listen is %q, want %q", got, e.coreListen)
	}
	if got := e.c.Config().Listen; got != e.coreListen {
		t.Errorf("live listen %q, want %q", got, e.coreListen)
	}
	if got := e.ln.Addrs(); !slices.Equal(got, []string{e.coreListen}) {
		t.Errorf("core answers on %v, want only %s", got, e.coreListen)
	}
	if got := e.ln.closedAddrs(); !slices.Equal(got, []string{e.cpaAddr}) {
		t.Errorf("closed %v, want [%s]", got, e.cpaAddr)
	}
	if conn, err := net.DialTimeout("tcp", e.cpaAddr, time.Second); err == nil {
		conn.Close()
		t.Errorf("something still answers on %s", e.cpaAddr)
	}
	if got := e.ctl.callList(); !slices.Equal(got, []string{"stop", "start"}) {
		t.Errorf("calls %v", got)
	}
	if len(e.ctl.started) != 1 || !equalStart(e.ctl.started[0], e.ctl.stopped[0]) {
		t.Errorf("started %+v, stopped %+v", e.ctl.started, e.ctl.stopped)
	}
	if _, err := os.Stat(e.stateFile(switchFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
	if !accountByID(t, e, "claude-a") || !accountByID(t, e, "claude-b") {
		t.Errorf("the shared accounts are not turned off")
	}
	var back map[string][]switchAccount
	b, err := os.ReadFile(e.stateFile(switchBackName))
	if err != nil || json.Unmarshal(b, &back) != nil {
		t.Fatalf("%v: %s", err, b)
	}
	off := accountIDs(back[e.authDir])
	slices.Sort(off)
	if len(back) != 1 || !slices.Equal(off, []string{"claude-a", "claude-b"}) {
		t.Errorf("turned off: %v", back)
	}
	if s, _ := getSetup(t, e.c, switchMgmtKey); len(s.Found.Imports) > 0 && s.Found.Imports[0].Switched != nil {
		t.Errorf("setup still says switched")
	}

	e.runner(4343)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4343) }
	rep = e.mustSwitch()
	s := stepOf(rep, "turn the shared accounts on again")
	if s == nil || s.Status != management.SwitchStepDone || !strings.Contains(s.Detail, "claude-a") || !strings.Contains(s.Detail, "claude-b") {
		t.Errorf("step: %+v (all: %v)", s, stepStatuses(rep))
	}
	if accountByID(t, e, "claude-a") || accountByID(t, e, "claude-b") {
		t.Errorf("the shared accounts are still off")
	}
	if _, err := os.Stat(e.stateFile(switchBackName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the turned-off list is still there: %v", err)
	}
	if got := e.c.Config().Listen; got != e.cpaAddr {
		t.Errorf("live listen %q after switching again, want %q", got, e.cpaAddr)
	}
}

func TestSwitchBackDryRunChangesNothing(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	e.mustSwitch()
	before := e.snapshot()
	record, _ := os.ReadFile(e.stateFile(switchFileName))

	code, rep, body := e.switchBack(true)
	if code != http.StatusOK || !rep.DryRun || rep.Done {
		t.Fatalf("%d %s", code, body)
	}
	for _, s := range rep.Steps {
		if s.Status != management.SwitchStepWould {
			t.Errorf("step %+v is not a would", s)
		}
	}
	if after := e.snapshot(); !mapsEqual(before, after) {
		t.Errorf("files changed")
	}
	if again, _ := os.ReadFile(e.stateFile(switchFileName)); !bytes.Equal(record, again) {
		t.Errorf("the record changed")
	}
	if got := e.c.Config().Listen; got != e.cpaAddr {
		t.Errorf("live listen %q", got)
	}
	if got := e.ctl.callList(); !slices.Equal(got, []string{"stop"}) {
		t.Errorf("calls %v", got)
	}
	if accountByID(t, e, "claude-a") {
		t.Errorf("the dry run turned an account off")
	}
}

func (e *switchEnv) renewLogin(id, access, refresh string, expires int64) {
	e.t.Helper()
	var rec *struct{ found bool }
	for _, r := range e.c.creds.Records() {
		if r.ID != id {
			continue
		}
		rec = &struct{ found bool }{true}
		if err := e.c.creds.Remove(id); err != nil {
			e.t.Fatal(err)
		}
		r.Credential.AccessToken, r.Credential.RefreshToken, r.Credential.ExpiresAt = access, refresh, expires
		if _, err := e.c.creds.Create(r); err != nil {
			e.t.Fatal(err)
		}
	}
	if rec == nil {
		e.t.Fatalf("no account %s", id)
	}
}

func TestSwitchBackHandsRenewedLoginsBack(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	e.mustSwitch()

	pathA, pathB := filepath.Join(e.authDir, "claude-a.json"), filepath.Join(e.authDir, "claude-b.json")
	originalA, _ := os.ReadFile(pathA)
	originalB, _ := os.ReadFile(pathB)
	infoB, _ := os.Stat(pathB)
	time.Sleep(20 * time.Millisecond)

	expires := time.Now().Add(72 * time.Hour).Unix()
	e.renewLogin("claude-a", "fake-access-new", "fake-refresh-new", expires)

	started := time.Now().UTC().Add(-time.Second)
	rep := e.mustSwitchBack()
	hand := stepOf(rep, "hand the sign-ins back to CLIProxyAPI")
	if hand == nil || hand.Status != management.SwitchStepDone || !strings.Contains(hand.Detail, "1 of 2 auth files") {
		t.Fatalf("step %+v (all: %v)", hand, stepStatuses(rep))
	}

	b, _ := os.ReadFile(pathA)
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	var old map[string]any
	_ = json.Unmarshal(originalA, &old)
	want := map[string]any{"access_token": "fake-access-new", "refresh_token": "fake-refresh-new",
		"expired": time.Unix(expires, 0).UTC().Format(time.RFC3339)}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	for k, v := range old {
		if _, renewed := want[k]; renewed || k == "last_refresh" {
			continue
		}
		if got[k] != v {
			t.Errorf("the key %s became %v, was %v", k, got[k], v)
		}
	}
	refreshed, err := time.Parse(time.RFC3339, fmt.Sprint(got["last_refresh"]))
	if err != nil || refreshed.Before(started) {
		t.Errorf("last_refresh %v: %v", got["last_refresh"], err)
	}
	if len(got) != len(old) {
		t.Errorf("keys %v, were %v", got, old)
	}

	backup, err := os.ReadFile(filepath.Join(e.stateFile(switchBackupDir), "claude-a.json"))
	if err != nil || !bytes.Equal(backup, originalA) {
		t.Errorf("backup %q (%v), want the file as it was: %q", backup, err, originalA)
	}
	if _, err := os.Stat(filepath.Join(e.stateFile(switchBackupDir), "claude-b.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("an unchanged account was backed up: %v", err)
	}
	afterB, _ := os.ReadFile(pathB)
	infoAfterB, _ := os.Stat(pathB)
	if !bytes.Equal(afterB, originalB) || !infoAfterB.ModTime().Equal(infoB.ModTime()) {
		t.Errorf("claude-b.json was rewritten")
	}
}

func TestSwitchBackDryRunCountsRenewedLoginsWithoutWriting(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	e.mustSwitch()
	e.renewLogin("claude-a", "fake-access-new", "fake-refresh-new", time.Now().Add(time.Hour).Unix())
	original, _ := os.ReadFile(filepath.Join(e.authDir, "claude-a.json"))

	code, rep, body := e.switchBack(true)
	if code != http.StatusOK {
		t.Fatalf("%d %s", code, body)
	}
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || s.Status != management.SwitchStepWould || !strings.Contains(s.Detail, "1 of 2") {
		t.Errorf("step %+v", s)
	}
	if after, _ := os.ReadFile(filepath.Join(e.authDir, "claude-a.json")); !bytes.Equal(after, original) {
		t.Errorf("the dry run wrote the auth file")
	}
	if _, err := os.Stat(e.stateFile(switchBackupDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the dry run made a backup: %v", err)
	}
}

func TestSwitchBackMovesToAnotherPortWhenTheOldAddressIsTaken(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	e.mustSwitch()
	e.ln.mu.Lock()
	e.ln.addrs = slices.DeleteFunc(e.ln.addrs, func(a string) bool { return a == e.coreListen })
	e.ln.mu.Unlock()
	held, err := net.Listen("tcp", e.coreListen)
	if err != nil {
		t.Fatalf("the old address cannot be held: %v", err)
	}
	defer held.Close()

	rep := e.mustSwitchBack()
	if rep.Address == e.coreListen || !strings.HasPrefix(rep.Address, "127.0.0.1:") {
		t.Errorf("core answers on %s, want another port on 127.0.0.1 because %s is held", rep.Address, e.coreListen)
	}
	if s := stepOf(rep, "answer on "+rep.Address); s == nil || s.Status != management.SwitchStepDone {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if got := e.c.Config().Listen; got != rep.Address {
		t.Errorf("live listen %q, want %q", got, rep.Address)
	}
	if got := e.fileListen(); got != rep.Address {
		t.Errorf("the config file's listen is %q, want %q", got, rep.Address)
	}
	if got := e.ln.Addrs(); !slices.Equal(got, []string{rep.Address}) {
		t.Errorf("core answers on %v", got)
	}
}

func TestSameAddress(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want bool
	}{
		{"127.0.0.1:80", "127.0.0.1:80", true},
		{"127.0.0.1:80", "127.0.0.1:81", false},
		{"localhost:80", "127.0.0.1:80", true},
		{"LOCALHOST:80", "localhost:80", true},
		{"[::1]:80", "127.0.0.1:80", false},
		{"127.0.0.2:80", "127.0.0.1:80", false},
		{"[::1]:80", "[0:0:0:0:0:0:0:1]:80", true},
		{":80", "0.0.0.0:80", true},
		{":80", "[::]:80", true},
		{"0.0.0.0:80", "[::]:80", true},
		{":80", ":81", false},
		{":80", "127.0.0.1:80", false},
		{"0.0.0.0:80", "127.0.0.1:80", false},
		{"10.0.0.1:80", "10.0.0.2:80", false},
		{"10.0.0.1:80", "10.0.0.1:80", true},
		{"10.0.0.1:80", "127.0.0.1:80", false},
		{"garbage", "garbage", false},
		{"", "", false},
		{"127.0.0.1:80", "garbage", false},
	} {
		if got := sameAddress(tc.a, tc.b); got != tc.want {
			t.Errorf("sameAddress(%q, %q) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
		if got := sameAddress(tc.b, tc.a); got != tc.want {
			t.Errorf("sameAddress(%q, %q) = %v, want %v", tc.b, tc.a, got, tc.want)
		}
	}
}

func TestDisplayAddress(t *testing.T) {
	for in, want := range map[string]string{
		":8317":          "port 8317 on every network address",
		"0.0.0.0:9000":   "port 9000 on every network address",
		"[::]:9000":      "port 9000 on every network address",
		"127.0.0.1:8317": "127.0.0.1:8317",
		"10.1.2.3:80":    "10.1.2.3:80",
		"[::1]:80":       "[::1]:80",
		"nonsense":       "nonsense",
		"":               "",
	} {
		if got := displayAddress(in); got != want {
			t.Errorf("displayAddress(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSwitchBackFromTheAddressCoreAlreadyHad(t *testing.T) {
	addr := freeLoopbackAddr(t)
	e := newSwitchEnvOn(t, addr, addr)
	rep := e.mustSwitch()
	if s := stepOf(rep, "answer on "+addr); s == nil || s.Status != management.SwitchStepSkipped {
		t.Fatalf("steps %v, want the answer step skipped", stepStatuses(rep))
	}
	back := e.mustSwitchBack()
	if back.Address == addr || !strings.HasPrefix(back.Address, "127.0.0.1:") {
		t.Errorf("core answers on %s, want another port so CLIProxyAPI gets %s back", back.Address, addr)
	}
	if got := e.ln.Addrs(); !slices.Equal(got, []string{back.Address}) {
		t.Errorf("core answers on %v, want only %s", got, back.Address)
	}
	if got := e.fileListen(); got != back.Address {
		t.Errorf("the config file's listen is %q, want %q", got, back.Address)
	}
	if got := e.c.Config().Listen; got != back.Address {
		t.Errorf("live listen %q, want %q", got, back.Address)
	}
}

func TestSwitchWhenCoreHoldsThePortOnLoopbackOnly(t *testing.T) {
	core := freeLoopbackAddr(t)
	_, port, _ := net.SplitHostPort(core)
	e := newSwitchEnvOn(t, ":"+port, core)
	held, err := net.Listen("tcp", core)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	rep := e.mustSwitch()
	if rep.Address != core {
		t.Errorf("address %q, want %q: core keeps answering where it did", rep.Address, core)
	}
	var take *management.SwitchStep
	for i, s := range rep.Steps {
		if strings.HasPrefix(s.What, "answer on ") {
			take = &rep.Steps[i]
		}
	}
	if take == nil || take.Status != management.SwitchStepSkipped {
		t.Fatalf("steps %v, want the answer step skipped", stepStatuses(rep))
	}
	if !slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, `"listen": ":`+port+`"`) }) {
		t.Errorf("advice %q does not say how to answer on every network address", rep.Advice)
	}
	for _, r := range rep.Import.Changed {
		if strings.Contains(r.Why, "listen cannot change") {
			t.Errorf("import row %+v says the listen cannot change, though the switch handles it", r)
		}
	}
	back := e.mustSwitchBack()
	if samePort(back.Address, core) {
		t.Errorf("after switching back core answers on %s, want another port so CLIProxyAPI gets %s", back.Address, port)
	}
	if got := e.ln.Addrs(); len(got) != 1 || samePort(got[0], core) {
		t.Errorf("core answers on %v, want one address off port %s", got, port)
	}
}

func (e *switchEnv) switchWith(pid int) management.SwitchReport {
	e.t.Helper()
	e.runner(pid)
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(pid) }
	return e.mustSwitch()
}

func (e *switchEnv) record() switchRecord {
	e.t.Helper()
	b, err := os.ReadFile(e.stateFile(switchFileName))
	if err != nil {
		e.t.Fatal(err)
	}
	var rec switchRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		e.t.Fatalf("%v: %s", err, b)
	}
	return rec
}

func (e *switchEnv) writeRecord(rec switchRecord) {
	e.t.Helper()
	b, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		e.t.Fatal(err)
	}
	if err := os.WriteFile(e.stateFile(switchFileName), b, 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *switchEnv) login(id string) (access, refresh string) {
	e.t.Helper()
	for _, r := range e.c.creds.Records() {
		if r.ID == id {
			return r.Credential.AccessToken, r.Credential.RefreshToken
		}
	}
	e.t.Fatalf("no account %s", id)
	return "", ""
}

func (e *switchEnv) authFile(name string) map[string]any {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.authDir, name))
	if err != nil {
		e.t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		e.t.Fatalf("%v: %s", err, b)
	}
	return m
}

func (e *switchEnv) readAuth(name string) []byte {
	e.t.Helper()
	b, err := os.ReadFile(filepath.Join(e.authDir, name))
	if err != nil {
		e.t.Fatal(err)
	}
	return b
}

func (e *switchEnv) turnOnAgain(id string) {
	e.t.Helper()
	if _, err := e.c.creds.SetDisabled(id, false); err != nil {
		e.t.Fatal(err)
	}
}

func TestSwitchLeavesAnAccountWithAnotherSignInAlone(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.mustSwitchBack()
	if err := os.Remove(e.stateFile(switchBackName)); err != nil {
		t.Fatal(err)
	}
	e.renewLogin("claude-a", "fake-access-pluxy", "fake-refresh-pluxy", time.Now().Add(time.Hour).Unix())
	e.turnOnAgain("claude-a")
	file := e.readAuth("claude-a.json")

	rep := e.switchWith(4343)
	rec := e.record()
	if got := accountIDs(rec.Accounts); !slices.Equal(got, []string{"claude-b"}) {
		t.Errorf("the record holds %v, want only claude-b", got)
	}
	if !slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "claude-a") && strings.Contains(a, "claude-a.json") }) {
		t.Errorf("advice %q does not name claude-a and claude-a.json", rep.Advice)
	}
	if accountByID(t, e, "claude-a") {
		t.Errorf("claude-a was turned off")
	}
	if access, refresh := e.login("claude-a"); access != "fake-access-pluxy" || refresh != "fake-refresh-pluxy" {
		t.Errorf("claude-a holds %s %s", access, refresh)
	}

	e.mustSwitchBack()
	if accountByID(t, e, "claude-a") {
		t.Errorf("switch back turned claude-a off")
	}
	if !accountByID(t, e, "claude-b") {
		t.Errorf("claude-b is still on")
	}
	if got := e.readAuth("claude-a.json"); !bytes.Equal(got, file) {
		t.Errorf("claude-a.json changed:\n%s\nwas\n%s", got, file)
	}
}

func TestSwitchBackHandsBackTheCodexSIWCPart(t *testing.T) {
	e := newSwitchEnv(t, "")
	expired := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	original := fmt.Sprintf(`{
  "type": "codex",
  "access_token": "fake-access-top",
  "refresh_token": "fake-refresh-top",
  "expired": %q,
  "email": "user@example.com",
  "use_siwc": true,
  "quota": 12345678901234567890,
  "ratio": 0.1,
  "siwc": {
    "access_token": "fake-access-siwc",
    "refresh_token": "fake-refresh-siwc",
    "expires_at": %q
  }
}
`, expired, expired)
	writeTestFile(t, filepath.Join(e.authDir, "codex-c.json"), original)
	e.switchWith(4242)

	var parts []string
	for _, a := range e.record().Accounts {
		if strings.HasPrefix(a.ID, "codex-c") {
			parts = append(parts, a.ID+"/"+a.Part)
		}
	}
	slices.Sort(parts)
	if !slices.Equal(parts, []string{"codex-c-siwc/siwc", "codex-c/"}) {
		t.Fatalf("linked accounts %v", parts)
	}

	expires := time.Now().Add(72 * time.Hour).Unix()
	e.renewLogin("codex-c-siwc", "fake-access-siwc-new", "fake-refresh-siwc-new", expires)
	rep := e.mustSwitchBack()
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || s.Status != management.SwitchStepDone || !strings.Contains(s.Detail, "1 of 3") {
		t.Errorf("step %+v", s)
	}

	raw := string(e.readAuth("codex-c.json"))
	for _, want := range []string{`"quota": 12345678901234567890`, `"ratio": 0.1`} {
		if !strings.Contains(raw, want) {
			t.Errorf("the file lost %s:\n%s", want, raw)
		}
	}
	m := e.authFile("codex-c.json")
	if m["access_token"] != "fake-access-top" || m["refresh_token"] != "fake-refresh-top" || m["expired"] != expired {
		t.Errorf("the top-level sign-in changed: %v", m)
	}
	siwc, _ := m["siwc"].(map[string]any)
	if siwc["access_token"] != "fake-access-siwc-new" || siwc["refresh_token"] != "fake-refresh-siwc-new" ||
		siwc["expires_at"] != time.Unix(expires, 0).UTC().Format(time.RFC3339) {
		t.Errorf("the siwc part: %v", siwc)
	}
	if !accountByID(t, e, "codex-c") || !accountByID(t, e, "codex-c-siwc") {
		t.Errorf("the codex accounts are not both off")
	}
}

func TestSwitchBackLeavesAFileChangedSinceTheSwitch(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.renewLogin("claude-a", "fake-access-pluxy", "fake-refresh-pluxy", time.Now().Add(time.Hour).Unix())
	rewritten := claudeAuthFile("fake-access-login-again", "fake-refresh-login-again")
	writeTestFile(t, filepath.Join(e.authDir, "claude-a.json"), rewritten)

	rep := e.mustSwitchBack()
	if got := e.readAuth("claude-a.json"); string(got) != rewritten {
		t.Errorf("claude-a.json was written:\n%s", got)
	}
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || !strings.Contains(s.Detail, "changed since the switch") {
		t.Errorf("step %+v", s)
	}
	if !accountByID(t, e, "claude-a") {
		t.Errorf("claude-a is still on")
	}
	if _, err := os.Stat(e.stateFile(switchBackupDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a backup was made: %v", err)
	}
}

func TestSwitchBackRefusesABadRecordBeforeMoving(t *testing.T) {
	check := func(t *testing.T, e *switchEnv, outside, want string) {
		t.Helper()
		listened, closed := len(e.ln.listened()), len(e.ln.closedAddrs())
		code, rep, body := e.switchBack(false)
		if code != http.StatusOK || rep.Done {
			t.Fatalf("switch back: %d %s", code, body)
		}
		if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || s.Status != management.SwitchStepFailed {
			t.Errorf("steps %v", stepStatuses(rep))
		}
		if got := e.c.Config().Listen; got != e.cpaAddr {
			t.Errorf("live listen %q, want %q", got, e.cpaAddr)
		}
		if got := e.fileListen(); got != e.cpaAddr {
			t.Errorf("the config file's listen is %q, want %q", got, e.cpaAddr)
		}
		if !slices.Contains(e.ln.Addrs(), e.cpaAddr) || len(e.ln.listened()) != listened || len(e.ln.closedAddrs()) != closed {
			t.Errorf("core's listeners changed: %v, listened %v, closed %v", e.ln.Addrs(), e.ln.listened(), e.ln.closedAddrs())
		}
		if got, _ := os.ReadFile(outside); string(got) != want {
			t.Errorf("the file outside the auth folder changed: %s", got)
		}
		if accountByID(t, e, "claude-a") || accountByID(t, e, "claude-b") {
			t.Errorf("an account was turned off")
		}
		if _, err := os.Stat(e.stateFile(switchFileName)); err != nil {
			t.Errorf("the record is gone: %v", err)
		}
		if _, err := os.Stat(e.stateFile(switchBackName)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("accounts were listed as turned off: %v", err)
		}
		if calls := e.ctl.callList(); !slices.Equal(calls, []string{"stop"}) {
			t.Errorf("calls %v", calls)
		}
	}

	t.Run("a file name that leaves the folder", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		e.switchWith(4242)
		outside := filepath.Join(e.home, "escape.json")
		secret := claudeAuthFile("fake-access-outside", "fake-refresh-outside")
		writeTestFile(t, outside, secret)
		e.renewLogin("claude-a", "fake-access-pluxy", "fake-refresh-pluxy", time.Now().Add(time.Hour).Unix())
		rec := e.record()
		for i := range rec.Accounts {
			if rec.Accounts[i].ID == "claude-a" {
				rec.Accounts[i].File = "../escape.json"
			}
		}
		e.writeRecord(rec)
		check(t, e, outside, secret)
	})

}

func TestSwitchAgainKeepsAccountIDsWhenAnAuthFileIsAdded(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.mustSwitchBack()
	writeTestFile(t, filepath.Join(e.authDir, "claude", "a.json"), claudeAuthFile("fake-access-new-file", "fake-refresh-new-file"))
	e.switchWith(4243)
	var linked []string
	for _, a := range e.record().Accounts {
		linked = append(linked, a.File+":"+a.ID)
	}
	slices.Sort(linked)
	if len(linked) != 3 || linked[0] != "claude-a.json:claude-a" || linked[1] != "claude-b.json:claude-b" || !strings.HasPrefix(linked[2], filepath.Join("claude", "a.json")+":claude-a-") {
		t.Errorf("linked %v", linked)
	}
	holders := map[string]int{}
	for _, r := range e.c.creds.Records() {
		holders[r.Credential.RefreshToken]++
	}
	for token, n := range holders {
		if n > 1 {
			t.Errorf("%d accounts hold the refresh token %s", n, token)
		}
	}
	if len(holders) != 3 {
		t.Errorf("accounts %v, want claude-a, claude-b and the new file's", holders)
	}
}

func TestSwitchTurnsOffTheAccountThatHoldsAnAuthFilesSignIn(t *testing.T) {
	e := newSwitchEnv(t, "")
	var a map[string]any
	if err := json.Unmarshal(e.readAuth("claude-a.json"), &a); err != nil {
		t.Fatal(err)
	}
	addMine(t, e, "pluxy/claude", a["access_token"].(string), a["refresh_token"].(string))
	rep := e.switchWith(4242)
	if rep.Import == nil || !slices.ContainsFunc(rep.Import.NotBrought, func(r management.ImportRow) bool {
		return r.Name == "claude-a.json" && strings.Contains(r.Why, `already in pluxy as the account "mine"`)
	}) {
		t.Fatalf("import %+v", rep.Import)
	}
	if !slices.ContainsFunc(e.record().Accounts, func(a switchAccount) bool { return a.File == "claude-a.json" && a.ID == "mine" }) {
		t.Errorf("claude-a.json is not linked to mine: %+v", e.record().Accounts)
	}
	e.mustSwitchBack()
	if !accountByID(t, e, "mine") {
		t.Errorf("mine is still on after switching back, so pluxy and CLIProxyAPI would both renew its sign-in")
	}
}

func TestSwitchAgainAdoptsCLIProxyAPIsRenewalIntoTheAccountThatHeldTheSignIn(t *testing.T) {
	e := newSwitchEnv(t, "")
	var a map[string]any
	if err := json.Unmarshal(e.readAuth("claude-a.json"), &a); err != nil {
		t.Fatal(err)
	}
	addMine(t, e, "pluxy/claude", a["access_token"].(string), a["refresh_token"].(string))
	e.switchWith(4242)
	e.mustSwitchBack()
	writeTestFile(t, filepath.Join(e.authDir, "claude-a.json"), claudeAuthFile("fake-access-cpa-new", "fake-refresh-cpa-new"))

	rep := e.switchWith(4343)
	if accountByID(t, e, "mine") {
		t.Errorf("mine is still off")
	}
	if access, refresh := e.login("mine"); access != "fake-access-cpa-new" || refresh != "fake-refresh-cpa-new" {
		t.Errorf("mine holds %s %s, want what CLIProxyAPI renewed", access, refresh)
	}
	for _, r := range e.c.creds.Records() {
		if r.ID != "mine" && r.Credential.RefreshToken == "fake-refresh-cpa-new" {
			t.Errorf("the renewed sign-in was imported again as %s", r.ID)
		}
	}
	if rep.Import == nil || !slices.ContainsFunc(rep.Import.NotBrought, func(r management.ImportRow) bool {
		return r.Name == "claude-a.json" && strings.Contains(r.Why, `belongs to the account "mine"`)
	}) {
		t.Errorf("import %+v", rep.Import)
	}
	if len(rep.Advice) > 0 && strings.Contains(strings.Join(rep.Advice, " "), "stays off") {
		t.Errorf("advice %v", rep.Advice)
	}
}

func addMine(t *testing.T, e *switchEnv, extension, access, refresh string) {
	t.Helper()
	if _, err := e.c.creds.Create(cred.Record{ID: "mine", Extension: extension, State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: access, RefreshToken: refresh}}); err != nil {
		t.Fatal(err)
	}
}

func TestSwitchBackTurnsOffTheAccountAPlainImportBroughtAfterARenewal(t *testing.T) {
	e := newSwitchEnv(t, "")
	addMine(t, e, "pluxy/claude", switchLoginOld+"-a", "fake-refresh-old-a")
	e.switchWith(4242)
	e.mustSwitchBack()
	writeTestFile(t, filepath.Join(e.authDir, "claude-a.json"), claudeAuthFile("fake-access-cpa-new", "fake-refresh-cpa-new"))
	if _, err := e.c.ImportCPA(management.SetupImportRequest{Config: e.cpaConfig}); err != nil {
		t.Fatal(err)
	}
	rep := e.switchWith(4343)
	if rep.Import == nil || slices.ContainsFunc(rep.Import.NotBrought, func(r management.ImportRow) bool { return strings.Contains(r.Why, `"mine"`) }) {
		t.Errorf("import %+v, want claude-a.json's row to name claude-a, which holds its sign-in", rep.Import)
	}
	e.mustSwitchBack()
	if !accountByID(t, e, "claude-a") {
		t.Errorf("claude-a, which holds CLIProxyAPI's renewed sign-in, is still on after switching back")
	}
}

func TestSwitchLeavesATurnedOffNameNowUsedByAnotherProviderAlone(t *testing.T) {
	e := newSwitchEnv(t, "")
	addMine(t, e, "pluxy/claude", switchLoginOld+"-a", "fake-refresh-old-a")
	e.switchWith(4242)
	e.mustSwitchBack()
	if err := e.c.creds.Remove("mine"); err != nil {
		t.Fatal(err)
	}
	addMine(t, e, "pluxy/codex", "fake-codex-access", "fake-codex-refresh")
	e.switchWith(4343)
	if slices.ContainsFunc(e.record().Accounts, func(a switchAccount) bool { return a.ID == "mine" }) {
		t.Fatalf("a Claude auth file is linked to the Codex account mine: %+v", e.record().Accounts)
	}
	original := string(e.readAuth("claude-a.json"))
	e.renewLogin("mine", "fake-codex-access-2", "fake-codex-refresh-2", time.Now().Add(time.Hour).Unix())
	e.mustSwitchBack()
	if got := string(e.readAuth("claude-a.json")); got != original {
		t.Errorf("claude-a.json changed: %s", got)
	}
}

func TestSwitchBackRefusesASubfolderThatBecameALinkOutOfTheFolder(t *testing.T) {
	e := newSwitchEnv(t, "")
	nested := claudeAuthFile("fake-access-nested", "fake-refresh-nested")
	writeTestFile(t, filepath.Join(e.authDir, "team", "claude-c.json"), nested)
	e.switchWith(4242)
	e.renewLogin("team-claude-c", "fake-access-pluxy", "fake-refresh-pluxy", time.Now().Add(time.Hour).Unix())
	outside := filepath.Join(e.home, "elsewhere")
	writeTestFile(t, filepath.Join(outside, "claude-c.json"), nested)
	if err := os.RemoveAll(filepath.Join(e.authDir, "team")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(e.authDir, "team")); err != nil {
		t.Fatal(err)
	}
	code, rep, body := e.switchBack(false)
	if code != http.StatusOK || rep.Done {
		t.Fatalf("switch back: %d %s", code, body)
	}
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || s.Status != management.SwitchStepFailed {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if got, _ := os.ReadFile(filepath.Join(outside, "claude-c.json")); string(got) != nested {
		t.Errorf("the file outside the auth folder changed: %s", got)
	}
}

func TestSwitchBackLeavesALinkToAnotherSignInAlone(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.renewLogin("claude-a", "fake-access-pluxy", "fake-refresh-pluxy", time.Now().Add(time.Hour).Unix())
	outside := filepath.Join(e.home, "outside.json")
	other := claudeAuthFile("fake-access-outside", "fake-refresh-outside")
	writeTestFile(t, outside, other)
	link := filepath.Join(e.authDir, "claude-a.json")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	rep := e.mustSwitchBack()
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || !strings.Contains(s.Detail, "changed since the switch") {
		t.Errorf("step %+v", s)
	}
	if got, _ := os.ReadFile(outside); string(got) != other {
		t.Errorf("the file outside the auth folder changed: %s", got)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symlink was replaced: %v", err)
	}
}

func TestSwitchBringsAndHandsBackLinkedAndNestedAuthFiles(t *testing.T) {
	e := newSwitchEnv(t, "")
	synced := filepath.Join(e.home, "synced", "claude-linked")
	writeTestFile(t, synced, claudeAuthFile("fake-access-linked", "fake-refresh-linked"))
	if err := os.Chmod(synced, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(synced, filepath.Join(e.authDir, "claude-linked.json")); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(e.authDir, "team", "claude-c.json")
	writeTestFile(t, nested, claudeAuthFile("fake-access-nested", "fake-refresh-nested"))

	e.switchWith(4242)
	if got := e.record().Accounts; len(got) != 4 {
		t.Fatalf("linked accounts %+v, want claude-a, claude-b, claude-linked and team-claude-c", got)
	}
	expires := time.Now().Add(72 * time.Hour).Unix()
	e.renewLogin("claude-linked", "fake-access-linked-new", "fake-refresh-linked-new", expires)
	e.renewLogin("team-claude-c", "fake-access-nested-new", "fake-refresh-nested-new", expires)

	rep := e.mustSwitchBack()
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || !strings.Contains(s.Detail, "2 of 4 auth files") {
		t.Errorf("step %+v", s)
	}
	link := filepath.Join(e.authDir, "claude-linked.json")
	for path, want := range map[string]string{link: "fake-refresh-linked-new", nested: "fake-refresh-nested-new", synced: "fake-refresh-linked"} {
		b, err := os.ReadFile(path)
		var m map[string]any
		if err != nil || json.Unmarshal(b, &m) != nil || m["refresh_token"] != want {
			t.Errorf("%s: %s (%v), want the refresh token %s", path, b, err, want)
		}
	}
	if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Errorf("the link was not replaced by a private plain file, as CLIProxyAPI does when it renews a sign-in: %v %v", info.Mode(), err)
	}
	if _, err := os.Stat(filepath.Join(e.stateFile(switchBackupDir), "team", "claude-c.json")); err != nil {
		t.Errorf("no backup of the nested file: %v", err)
	}
}

func TestSwitchAgainAdoptsTheSignInCLIProxyAPIRenewed(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.mustSwitchBack()
	writeTestFile(t, filepath.Join(e.authDir, "claude-a.json"), claudeAuthFile("fake-access-cpa-new", "fake-refresh-cpa-new"))

	rep := e.switchWith(4343)
	if accountByID(t, e, "claude-a") || accountByID(t, e, "claude-b") {
		t.Errorf("the shared accounts are still off")
	}
	if access, refresh := e.login("claude-a"); access != "fake-access-cpa-new" || refresh != "fake-refresh-cpa-new" {
		t.Errorf("claude-a holds %s %s, want what CLIProxyAPI renewed", access, refresh)
	}
	if access, refresh := e.login("claude-b"); access != switchLoginOld+"-b" || refresh != "fake-refresh-old-b" {
		t.Errorf("claude-b holds %s %s", access, refresh)
	}
	if s := stepOf(rep, "turn the shared accounts on again"); s == nil || s.Status != management.SwitchStepDone {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	for _, a := range e.record().Accounts {
		if a.ID == "claude-a" && a.Seen != fingerprint("fake-access-cpa-new", "fake-refresh-cpa-new") {
			t.Errorf("the record's fingerprint of claude-a is %s", a.Seen)
		}
	}
}

func TestSwitchAgainKeepsAnAccountTheUserTurnedOff(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	if _, err := e.c.creds.SetDisabled("claude-b", true); err != nil {
		t.Fatal(err)
	}
	e.mustSwitchBack()
	e.switchWith(4343)
	if !accountByID(t, e, "claude-b") {
		t.Errorf("claude-b was turned on")
	}
	if accountByID(t, e, "claude-a") {
		t.Errorf("claude-a is still off")
	}
	var back map[string][]switchAccount
	if b, err := os.ReadFile(e.stateFile(switchBackName)); err == nil {
		if err := json.Unmarshal(b, &back); err != nil {
			t.Fatal(err)
		}
		for _, a := range back[e.authDir] {
			if a.ID == "claude-b" {
				t.Errorf("claude-b is listed as turned off by switch back: %v", back)
			}
		}
	}
}

func TestSwitchRollbackAfterTheImportTurnsTheSharedAccountsOffUntilTheNextSwitch(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	e.ln.refuse = errors.New("permission denied")

	code, rep, body := e.switchCPA(false)
	if code != http.StatusOK || rep.Done {
		t.Fatalf("switch: %d %s", code, body)
	}
	if s := stepOf(rep, "turn off the accounts that share a sign-in with CLIProxyAPI"); s == nil || s.Status != management.SwitchStepUndone {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if !accountByID(t, e, "claude-a") || !accountByID(t, e, "claude-b") {
		t.Errorf("the shared accounts are still on after the rollback")
	}
	var back map[string][]switchAccount
	b, err := os.ReadFile(e.stateFile(switchBackName))
	if err != nil || json.Unmarshal(b, &back) != nil {
		t.Fatalf("%v: %s", err, b)
	}
	off := accountIDs(back[e.authDir])
	slices.Sort(off)
	if !slices.Equal(off, []string{"claude-a", "claude-b"}) {
		t.Errorf("turned off: %v", back)
	}

	e.ln.refuse = nil
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	rep = e.mustSwitch()
	if s := stepOf(rep, "turn the shared accounts on again"); s == nil || s.Status != management.SwitchStepDone {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if accountByID(t, e, "claude-a") || accountByID(t, e, "claude-b") {
		t.Errorf("the shared accounts are still off")
	}
	if _, err := os.Stat(e.stateFile(switchBackName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the turned-off list is still there: %v", err)
	}
}

func TestSwitchBackReportsACLIProxyAPIThatDidNotStart(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.ctl.startErr = errors.New("exec format error")

	code, rep, body := e.switchBack(false)
	if code != http.StatusOK || rep.Done {
		t.Fatalf("switch back: %d %s", code, body)
	}
	if s := stepOf(rep, "start CLIProxyAPI"); s == nil || s.Status != management.SwitchStepFailed || !strings.Contains(s.Detail, "exec format error") {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if !slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "yourself") }) {
		t.Errorf("advice %q", rep.Advice)
	}
	if _, err := os.Stat(e.stateFile(switchFileName)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the record is still there: %v", err)
	}
	if got := e.c.Config().Listen; got != e.coreListen {
		t.Errorf("live listen %q, want %q", got, e.coreListen)
	}
}

func TestSwitchKeepsAStoppedUserServiceFromStartingAtLogin(t *testing.T) {
	e := newSwitchEnv(t, "")
	writeTestFile(t, filepath.Join(e.home, ".config", "systemd", "user", "cliproxyapi.service"),
		"[Service]\nExecStart="+filepath.Join(e.cpaDir, "cli-proxy-api")+" -config "+e.cpaConfig+"\n")

	rep := e.mustSwitch()
	if got := e.ctl.callList(); !slices.Equal(got, []string{"stop"}) {
		t.Errorf("calls %v", got)
	}
	if s := stepOf(rep, "stop CLIProxyAPI"); s == nil || s.Status != management.SwitchStepDone || !strings.Contains(s.Detail, "cliproxyapi.service") {
		t.Errorf("steps %v: %+v", stepStatuses(rep), s)
	}
	want := cpaStart{Unit: "cliproxyapi.service", WasEnabled: true, Idle: true}
	if rec := e.record(); rec.CPA == nil || !equalStart(*rec.CPA, want) || !rec.CPA.Idle {
		t.Errorf("the record's CLIProxyAPI is %+v, want %+v", rec.CPA, want)
	}

	e.mustSwitchBack()
	if len(e.ctl.started) != 1 || !equalStart(e.ctl.started[0], want) || !e.ctl.started[0].Idle {
		t.Errorf("started %+v, want %+v", e.ctl.started, want)
	}
}

func TestSwitchRefusesHTTPSCLIProxyAPI(t *testing.T) {
	for name, extra := range map[string]string{
		"top level": "tls:\n  enable: true\n  cert: x\n  key: y\n",
		"in server": "server:\n  tls:\n    enable: true\n    cert: x\n    key: y\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newSwitchEnv(t, "")
			e.runner(4242)
			config, err := os.ReadFile(e.cpaConfig)
			if err != nil {
				t.Fatal(err)
			}
			writeTestFile(t, e.cpaConfig, string(config)+extra)
			before := e.snapshot()
			code, _, body := e.switchCPA(false)
			if code != http.StatusConflict || !strings.Contains(body, "HTTPS") {
				t.Errorf("%d %s", code, body)
			}
			assertNothingTaken(t, e, before)
			if len(e.c.creds.Records()) != 0 {
				t.Errorf("accounts were imported")
			}
		})
	}
}

func TestBoundOnPort(t *testing.T) {
	for _, tc := range []struct {
		name string
		core []string
		addr string
		want string
	}{
		{"the same address", []string{"127.0.0.1:9000"}, "127.0.0.1:9000", "127.0.0.1:9000"},
		{"localhost is loopback", []string{"127.0.0.1:9000"}, "localhost:9000", "127.0.0.1:9000"},
		{"another loopback address", []string{"127.0.0.1:9000"}, "127.0.0.2:9000", ""},
		{"every address while core has loopback", []string{"127.0.0.1:9000"}, ":9000", "127.0.0.1:9000"},
		{"0.0.0.0 while core has loopback", []string{"127.0.0.1:9000"}, "0.0.0.0:9000", "127.0.0.1:9000"},
		{"[::] while core has loopback", []string{"127.0.0.1:9000"}, "[::]:9000", "127.0.0.1:9000"},
		{"ipv6 loopback while core has ipv4", []string{"127.0.0.1:9000"}, "[::1]:9000", ""},
		{"another port", []string{"127.0.0.1:9000"}, ":9001", ""},
		{"every address while core has ipv6 loopback", []string{"[::1]:9000"}, ":9000", ""},
		{"every address while core has a network address", []string{"10.0.0.1:9000"}, ":9000", ""},
		{"loopback while core has every address", []string{"0.0.0.0:9000"}, "127.0.0.2:9000", "0.0.0.0:9000"},
		{"ipv6 loopback while core has every address", []string{"0.0.0.0:9000"}, "[::1]:9000", "0.0.0.0:9000"},
		{"a network address while core has every address", []string{":9000"}, "10.0.0.1:9000", ":9000"},
		{"another port while core has every address", []string{"0.0.0.0:9000"}, "127.0.0.1:9001", ""},
		{"nothing", nil, "127.0.0.1:9000", ""},
		{"not an address", []string{"127.0.0.1:9000"}, "garbage", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Core{listeners: &fakeListeners{addrs: tc.core}}
			if got := c.boundOnPort(tc.addr); got != tc.want {
				t.Errorf("boundOnPort(%q) with core on %v = %q, want %q", tc.addr, tc.core, got, tc.want)
			}
		})
	}
}

func (e *switchEnv) turnedOff() map[string][]switchAccount {
	e.t.Helper()
	b, err := os.ReadFile(e.stateFile(switchBackName))
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]switchAccount{}
	}
	if err != nil {
		e.t.Fatal(err)
	}
	var back map[string][]switchAccount
	if err := json.Unmarshal(b, &back); err != nil {
		e.t.Fatalf("%v: %s", err, b)
	}
	return back
}

func TestSwitchBackFailureAfterMovingPutsCoreBackOnTheCPAAddress(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.renewLogin("claude-a", "fake-access-new", "fake-refresh-new", time.Now().Add(72*time.Hour).Unix())
	blocker := e.stateFile(switchBackupDir)
	writeTestFile(t, blocker, "not a folder")

	code, rep, body := e.switchBack(false)
	if code != http.StatusOK || rep.Done {
		t.Fatalf("switch back: %d %s", code, body)
	}
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || s.Status != management.SwitchStepFailed {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	again := "answer on " + displayAddress(e.cpaAddr) + " again"
	if s := stepOf(rep, again); s == nil || s.Status != management.SwitchStepUndone {
		t.Errorf("step %q: %v", again, stepStatuses(rep))
	}
	if rep.Address != e.cpaAddr {
		t.Errorf("report address %q, want %q", rep.Address, e.cpaAddr)
	}
	if got := e.c.Config().Listen; got != e.cpaAddr {
		t.Errorf("live listen %q, want %q", got, e.cpaAddr)
	}
	if got := e.fileListen(); got != e.cpaAddr {
		t.Errorf("the config file's listen is %q, want %q", got, e.cpaAddr)
	}
	if !slices.Contains(e.ln.Addrs(), e.cpaAddr) {
		t.Errorf("core answers on %v, want %s among them", e.ln.Addrs(), e.cpaAddr)
	}
	if conn, err := net.DialTimeout("tcp", e.cpaAddr, time.Second); err != nil {
		t.Errorf("nothing answers on %s: %v", e.cpaAddr, err)
	} else {
		conn.Close()
	}
	if accountByID(t, e, "claude-a") || accountByID(t, e, "claude-b") {
		t.Errorf("the accounts are still off")
	}
	if _, err := os.Stat(e.stateFile(switchFileName)); err != nil {
		t.Errorf("the record is gone: %v", err)
	}
	if back := e.turnedOff(); len(back[e.authDir]) != 0 {
		t.Errorf("accounts still listed as turned off: %v", back)
	}
	if calls := e.ctl.callList(); !slices.Equal(calls, []string{"stop"}) {
		t.Errorf("calls %v", calls)
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	e.mustSwitchBack()
	if got := e.authFile("claude-a.json"); got["access_token"] != "fake-access-new" || got["refresh_token"] != "fake-refresh-new" {
		t.Errorf("claude-a.json holds %v", got)
	}
	if got := e.c.Config().Listen; got != e.coreListen {
		t.Errorf("live listen %q, want %q", got, e.coreListen)
	}
	if calls := e.ctl.callList(); !slices.Equal(calls, []string{"stop", "start"}) {
		t.Errorf("calls %v", calls)
	}
}

func TestSwitchBackFailureKeepsWhatItAlreadyWrittenAsSeen(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	rec := e.record()
	if len(rec.Accounts) != 2 {
		t.Fatalf("record %+v", rec.Accounts)
	}
	first, second := rec.Accounts[0], rec.Accounts[1]
	expires := time.Now().Add(72 * time.Hour).Unix()
	for _, a := range rec.Accounts {
		e.renewLogin(a.ID, "fake-access-new-"+a.ID, "fake-refresh-new-"+a.ID, expires)
	}
	secondOriginal := e.readAuth(second.File)
	blocker := filepath.Join(e.stateFile(switchBackupDir), second.File)
	if err := os.MkdirAll(blocker, 0o700); err != nil {
		t.Fatal(err)
	}

	code, rep, body := e.switchBack(false)
	if code != http.StatusOK || rep.Done {
		t.Fatalf("switch back: %d %s", code, body)
	}
	if s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI"); s == nil || s.Status != management.SwitchStepFailed {
		t.Fatalf("steps %v", stepStatuses(rep))
	}
	if got := e.authFile(first.File); got["access_token"] != "fake-access-new-"+first.ID {
		t.Fatalf("%s was not written first: %v", first.File, got)
	}
	if got := e.readAuth(second.File); !bytes.Equal(got, secondOriginal) {
		t.Errorf("%s changed though its backup failed", second.File)
	}
	saved := e.record()
	for _, a := range saved.Accounts {
		want := second.Seen
		if a.File == first.File {
			want = fingerprint("fake-access-new-"+first.ID, "fake-refresh-new-"+first.ID)
		}
		if a.Seen != want {
			t.Errorf("the record's fingerprint of %s is %s, want %s", a.File, a.Seen, want)
		}
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	firstWritten := e.readAuth(first.File)
	rep = e.mustSwitchBack()
	s := stepOf(rep, "hand the sign-ins back to CLIProxyAPI")
	if s == nil || strings.Contains(s.Detail, "changed since") || !strings.Contains(s.Detail, "1 of 2") {
		t.Errorf("step %+v", s)
	}
	if got := e.authFile(second.File); got["access_token"] != "fake-access-new-"+second.ID {
		t.Errorf("%s holds %v", second.File, got)
	}
	if got := e.readAuth(first.File); !bytes.Equal(got, firstWritten) {
		t.Errorf("%s was written again", first.File)
	}
}

func TestSwitchKeepsAnAccountWhoseAuthFileWasDeleted(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.mustSwitchBack()
	if err := os.Remove(filepath.Join(e.authDir, "claude-a.json")); err != nil {
		t.Fatal(err)
	}

	rep := e.switchWith(4343)
	if accountByID(t, e, "claude-b") {
		t.Errorf("claude-b is still off")
	}
	if !accountByID(t, e, "claude-a") {
		t.Errorf("claude-a was turned on")
	}
	if !slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "claude-a") && strings.Contains(a, "claude-a.json") }) {
		t.Errorf("advice %q does not name claude-a and claude-a.json", rep.Advice)
	}
	back := e.turnedOff()
	if got := accountIDs(back[e.authDir]); !slices.Equal(got, []string{"claude-a"}) {
		t.Errorf("turned off: %v", back)
	}
}

func TestSwitchFindsTheSameAuthFolderUnderAnotherSpelling(t *testing.T) {
	for name, spell := range map[string]func(e *switchEnv) string{
		"a trailing slash": func(e *switchEnv) string { return e.authDir + "/" },
		"a symlink": func(e *switchEnv) string {
			link := filepath.Join(e.home, "auths-link")
			if err := os.Symlink(e.authDir, link); err != nil {
				e.t.Fatal(err)
			}
			return link
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newSwitchEnv(t, "")
			e.runner(4242)
			e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
			code, rep, body := e.call("/setup/switch", management.SwitchRequest{Config: e.cpaConfig, AuthDir: spell(e)})
			if code != http.StatusOK || !rep.Done {
				t.Fatalf("switch: %d %s", code, body)
			}
			if got := e.record().AuthDir; got != e.authDir {
				t.Errorf("the record's auth_dir is %q, want %q", got, e.authDir)
			}
			e.mustSwitchBack()
			if got := e.turnedOff(); len(got[e.authDir]) != 2 || len(got) != 1 {
				t.Fatalf("turned off: %v", got)
			}

			e.switchWith(4343)
			if accountByID(t, e, "claude-a") || accountByID(t, e, "claude-b") {
				t.Errorf("the shared accounts are still off")
			}
			if got := e.turnedOff(); len(got) != 0 {
				t.Errorf("leftover entries: %v", got)
			}
		})
	}
}

func TestSwitchStopsTheProcessAndTheUserServiceThatWouldStartItAgain(t *testing.T) {
	unit := func(e *switchEnv) {
		writeTestFile(e.t, filepath.Join(e.home, ".config", "systemd", "user", "cliproxyapi.service"),
			"[Service]\nExecStart="+filepath.Join(e.cpaDir, "cli-proxy-api")+" -config "+e.cpaConfig+"\n")
	}

	t.Run("enabled", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		unit(e)
		rep := e.switchWith(4242)
		if got := e.ctl.callList(); !slices.Equal(got, []string{"stop", "stop"}) {
			t.Fatalf("calls %v", got)
		}
		if len(e.ctl.stopped) != 2 || e.ctl.stopped[0].Exe == "" || e.ctl.stopped[1].Unit != "cliproxyapi.service" {
			t.Errorf("stopped %+v", e.ctl.stopped)
		}
		if s := stepOf(rep, "stop CLIProxyAPI"); s == nil || s.Status != management.SwitchStepDone || !strings.Contains(s.Detail, "cliproxyapi.service") {
			t.Errorf("step %+v", s)
		}
		cpaRec := e.record().CPA
		if cpaRec == nil || cpaRec.Exe != filepath.Join(e.cpaDir, "cli-proxy-api") || cpaRec.Unit != "cliproxyapi.service" || !cpaRec.WasEnabled || !cpaRec.Idle {
			t.Fatalf("the record's CLIProxyAPI is %+v", cpaRec)
		}
		e.mustSwitchBack()
		if len(e.ctl.started) != 1 || !equalStart(e.ctl.started[0], *cpaRec) || !e.ctl.started[0].Idle {
			t.Errorf("started %+v, want %+v", e.ctl.started, *cpaRec)
		}
		if got := e.ctl.callList(); !slices.Equal(got, []string{"stop", "stop", "start"}) {
			t.Errorf("calls %v", got)
		}
	})

	t.Run("not enabled", func(t *testing.T) {
		e := newSwitchEnv(t, "")
		unit(e)
		e.ctl.unitOff = true
		rep := e.switchWith(4242)
		if got := e.ctl.callList(); !slices.Equal(got, []string{"stop"}) {
			t.Fatalf("calls %v, want only the program stopped", got)
		}
		cpaRec := e.record().CPA
		if cpaRec == nil || cpaRec.Exe == "" || cpaRec.Unit != "" || cpaRec.WasEnabled || cpaRec.Idle {
			t.Errorf("the record's CLIProxyAPI is %+v", cpaRec)
		}
		if s := stepOf(rep, "stop CLIProxyAPI"); s == nil || strings.Contains(s.Detail, "cliproxyapi.service") {
			t.Errorf("step %+v", s)
		}
	})
}

func TestSwitchEnvNeverGivesCoreTheCLIProxyAPIPort(t *testing.T) {
	taken, other := freeLoopbackAddr(t), freeLoopbackAddr(t)
	picks := []string{taken, taken, other}
	previous := pickLoopbackAddr
	pickLoopbackAddr = func(*testing.T) string {
		next := picks[0]
		picks = picks[1:]
		return next
	}
	t.Cleanup(func() { pickLoopbackAddr = previous })
	e := newSwitchEnv(t, "")
	if e.cpaAddr != taken || e.coreListen != other {
		t.Fatalf("CLIProxyAPI on %s and core on %s, want %s and %s", e.cpaAddr, e.coreListen, taken, other)
	}
}

func TestSwitchWaitsForCLIProxyAPIToLetGoOfItsAddress(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.runner(4242)
	var lingering net.Listener
	e.ctl.afterStop = func(*cpa.Runner) {
		e.removeProcess(4242)
		ln, err := net.Listen("tcp", e.cpaAddr)
		if err != nil {
			t.Errorf("holding %s: %v", e.cpaAddr, err)
			return
		}
		lingering = ln
		time.AfterFunc(500*time.Millisecond, func() { ln.Close() })
	}
	rep := e.mustSwitch()
	if lingering == nil {
		t.Fatal("nothing held the address after the stop")
	}
	take := "answer on " + displayAddress(e.cpaAddr)
	if s := stepOf(rep, take); s == nil || s.Status != management.SwitchStepDone {
		t.Errorf("step %q: %+v (all: %v)", take, s, stepStatuses(rep))
	}
	got := e.ln.listened()
	if len(got) < 2 || slices.ContainsFunc(got, func(a string) bool { return a != e.cpaAddr }) {
		t.Errorf("core tried %v, want several tries on %s while it was held", got, e.cpaAddr)
	}
	if !slices.Contains(e.ln.Addrs(), e.cpaAddr) {
		t.Errorf("core answers on %v, want %s among them", e.ln.Addrs(), e.cpaAddr)
	}
}

func plannedSteps(rep management.SwitchReport) []string {
	var out []string
	for _, s := range rep.Steps {
		status := s.Status
		if status == management.SwitchStepWould {
			status = management.SwitchStepDone
		}
		out = append(out, s.What+" | "+status+" | "+s.Detail)
	}
	return out
}

func TestSwitchDryRunSaysWhatTheSwitchDoes(t *testing.T) {
	unit := func(e *switchEnv) {
		writeTestFile(e.t, filepath.Join(e.home, ".config", "systemd", "user", "cliproxyapi.service"),
			"[Service]\nExecStart="+filepath.Join(e.cpaDir, "cli-proxy-api")+" -config "+e.cpaConfig+"\n")
	}
	running := func(e *switchEnv, pid int) {
		e.runner(pid)
		e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(pid) }
	}
	for _, tc := range []struct {
		name    string
		prepare func(e *switchEnv)
	}{
		{"a running program", func(e *switchEnv) { running(e, 4242) }},
		{"a program started by hand beside its enabled user service", func(e *switchEnv) {
			unit(e)
			running(e, 4242)
		}},
		{"a program started by hand beside a user service that is not enabled", func(e *switchEnv) {
			unit(e)
			e.ctl.unitOff = true
			running(e, 4242)
		}},
		{"an enabled user service that is not running", unit},
		{"a user service that is neither running nor enabled", func(e *switchEnv) {
			unit(e)
			e.ctl.unitOff = true
		}},
		{"an auth file deleted since switching back", func(e *switchEnv) {
			e.switchWith(4242)
			e.mustSwitchBack()
			if err := os.Remove(filepath.Join(e.authDir, "claude-a.json")); err != nil {
				e.t.Fatal(err)
			}
			running(e, 4343)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newSwitchEnv(t, "")
			tc.prepare(e)
			code, dry, body := e.switchCPA(true)
			if code != http.StatusOK || !dry.DryRun {
				t.Fatalf("dry run: %d %s", code, body)
			}
			rep := e.mustSwitch()
			if got, want := plannedSteps(rep), plannedSteps(dry); !slices.Equal(got, want) {
				t.Errorf("the switch did\n  %s\nthe dry run said\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
			}
			if !slices.Equal(rep.Advice, dry.Advice) {
				t.Errorf("advice\n  %q\nthe dry run's\n  %q", rep.Advice, dry.Advice)
			}
			if rep.Address != dry.Address {
				t.Errorf("address %s, the dry run's %s", rep.Address, dry.Address)
			}
		})
	}
}

func TestSwitchBackStartsCLIProxyAPIWithItsOwnEnvironment(t *testing.T) {
	e := newSwitchEnv(t, "")
	env := []string{"PATH=/usr/bin:/bin", "HOME=" + e.home, "CPA_ONLY=kept"}
	e.addProcess(fakeProcess{pid: 4242, exe: filepath.Join(e.cpaDir, "cli-proxy-api"),
		argv: []string{filepath.Join(e.cpaDir, "cli-proxy-api"), "-config", e.cpaConfig}, cwd: e.cpaDir, environ: env})
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	e.mustSwitch()
	if rec := e.record(); rec.CPA == nil || !slices.Equal(rec.CPA.Env, env) {
		t.Fatalf("the record's CLIProxyAPI is %+v, want the environment %q", rec.CPA, env)
	}
	if info, err := os.Stat(e.stateFile(switchFileName)); err != nil {
		t.Error(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Errorf("the record has mode %v, want 0600", info.Mode().Perm())
	}
	e.mustSwitchBack()
	if len(e.ctl.started) != 1 || !slices.Equal(e.ctl.started[0].Env, env) {
		t.Errorf("started %+v, want the environment %q", e.ctl.started, env)
	}
}

func TestSwitchBackLeavesACLIProxyAPIThatAlreadyRuns(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.runner(4343)
	for _, dry := range []bool{true, false} {
		code, rep, body := e.switchBack(dry)
		if code != http.StatusOK {
			t.Fatalf("switch back: %d %s", code, body)
		}
		if s := stepOf(rep, "start CLIProxyAPI"); s == nil || s.Status != management.SwitchStepSkipped || !strings.Contains(s.Detail, "PID 4343") {
			t.Errorf("dry run %v: start step %+v (all: %v)", dry, s, stepStatuses(rep))
		}
	}
	if len(e.ctl.started) != 0 {
		t.Errorf("started %+v while CLIProxyAPI already ran", e.ctl.started)
	}
}

func TestSwitchBackStartsEasyCLIProxyAPIsCoreItself(t *testing.T) {
	e := newSwitchEnv(t, "")
	app := filepath.Join(e.home, "Apps", "EasyCLIProxyAPI", "EasyCLIProxyAPI")
	e.addProcess(fakeProcess{pid: 4000, exe: app, argv: []string{app}, cwd: filepath.Dir(app)})
	e.addProcess(fakeProcess{pid: 4242, ppid: 4000, exe: filepath.Join(e.cpaDir, "cli-proxy-api"),
		argv: []string{filepath.Join(e.cpaDir, "cli-proxy-api"), "-config", e.cpaConfig}, cwd: e.cpaDir, environ: []string{"HOME=" + e.home}})
	e.ctl.afterStop = func(*cpa.Runner) { e.removeProcess(4242) }
	rep := e.mustSwitch()
	if !slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "EasyCLIProxyAPI") }) {
		t.Errorf("advice %q does not name EasyCLIProxyAPI", rep.Advice)
	}
	rec := e.record()
	if rec.CPA == nil || rec.CPA.App != "EasyCLIProxyAPI" {
		t.Fatalf("the record's CLIProxyAPI is %+v", rec.CPA)
	}

	rep = e.mustSwitchBack()
	if len(e.ctl.started) != 1 || !equalStart(e.ctl.started[0], *rec.CPA) || !slices.Equal(e.ctl.started[0].Env, []string{"HOME=" + e.home}) {
		t.Errorf("started %+v, want EasyCLIProxyAPI's core as it ran: %+v", e.ctl.started, *rec.CPA)
	}
	if s := stepOf(rep, "start CLIProxyAPI"); s == nil || s.Status != management.SwitchStepDone || !strings.Contains(s.Detail, "EasyCLIProxyAPI") {
		t.Errorf("start step %+v (all: %v)", s, stepStatuses(rep))
	}
}

func TestSwitchBackStartsTheUserServiceAtLoginAgainWhenCLIProxyAPIAlreadyRuns(t *testing.T) {
	const again = "start the user service cliproxyapi.service at login again"
	for _, failing := range []bool{false, true} {
		t.Run(fmt.Sprintf("enable fails %v", failing), func(t *testing.T) {
			e := newSwitchEnv(t, "")
			writeTestFile(t, filepath.Join(e.home, ".config", "systemd", "user", "cliproxyapi.service"),
				"[Service]\nExecStart="+filepath.Join(e.cpaDir, "cli-proxy-api")+" -config "+e.cpaConfig+"\n")
			e.switchWith(4242)
			e.runner(4343)
			if _, dry, _ := e.switchBack(true); stepOf(dry, again) == nil || stepOf(dry, again).Status != management.SwitchStepWould {
				t.Errorf("dry run steps %v", stepStatuses(dry))
			}
			if failing {
				e.ctl.startErr = errors.New("systemctl --user enable cliproxyapi.service: refused")
			}
			code, rep, body := e.switchBack(false)
			if code != http.StatusOK {
				t.Fatalf("switch back: %d %s", code, body)
			}
			want := cpaStart{Unit: "cliproxyapi.service", WasEnabled: true, Idle: true}
			if len(e.ctl.started) != 1 || !equalStart(e.ctl.started[0], want) || !e.ctl.started[0].Idle {
				t.Errorf("started %+v, want only %+v", e.ctl.started, want)
			}
			if s := stepOf(rep, "start CLIProxyAPI"); s == nil || s.Status != management.SwitchStepSkipped || !strings.Contains(s.Detail, "PID 4343") {
				t.Errorf("start step %+v", s)
			}
			wantStatus := management.SwitchStepDone
			if failing {
				wantStatus = management.SwitchStepFailed
			}
			if s := stepOf(rep, again); s == nil || s.Status != wantStatus || rep.Done == failing {
				t.Errorf("done %v, steps %v", rep.Done, stepStatuses(rep))
			}
			advised := slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "systemctl --user enable cliproxyapi.service") })
			if advised != failing || slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "did not start") }) {
				t.Errorf("advice %q", rep.Advice)
			}
		})
	}
}

func TestSwitchTurnsOnAnAccountWhoseAuthFileCLIProxyAPIWroteAsItStopped(t *testing.T) {
	e := newSwitchEnv(t, "")
	e.switchWith(4242)
	e.mustSwitchBack()
	path := filepath.Join(e.authDir, "claude-a.json")
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	e.runner(4343)
	e.ctl.afterStop = func(*cpa.Runner) {
		e.removeProcess(4343)
		writeTestFile(t, path, string(saved))
	}
	rep := e.mustSwitch()
	if accountByID(t, e, "claude-a") {
		t.Errorf("claude-a stayed off although its auth file holds its sign-in again")
	}
	if s := stepOf(rep, "turn the shared accounts on again"); s == nil || s.Status != management.SwitchStepDone || !strings.Contains(s.Detail, "claude-a") {
		t.Errorf("steps %v", stepStatuses(rep))
	}
	if slices.ContainsFunc(rep.Advice, func(a string) bool { return strings.Contains(a, "stays off") }) {
		t.Errorf("advice %q still says an account stays off", rep.Advice)
	}
}
