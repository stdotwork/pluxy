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

	"github.com/stdotwork/pluxy/internal/cpa"
	"github.com/stdotwork/pluxy/internal/testenv"
	"github.com/stdotwork/pluxy/management"
)

const (
	switchMgmtKey  = "fake-mgmt-key"
	cpaClientKey   = "fake-cpa-client-key"
	switchLoginOld = "fake-access-old"
)

type fakeListeners struct {
	mu       sync.Mutex
	addrs    []string
	open     map[string]net.Listener
	reserved map[string]net.Listener
	refuse   error
	health   int
	listen   []string
	closed   []string
	noSwap   error
}

func newFakeListeners(t *testing.T, original string) *fakeListeners {
	t.Helper()
	l := &fakeListeners{addrs: []string{original}, open: map[string]net.Listener{}, reserved: map[string]net.Listener{}, health: http.StatusOK}
	t.Cleanup(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		for _, lns := range []map[string]net.Listener{l.open, l.reserved} {
			for _, ln := range lns {
				ln.Close()
			}
		}
	})
	return l
}

func (l *fakeListeners) reserve(t *testing.T, host string) string {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	addr := net.JoinHostPort(host, portOf(ln.Addr().String()))
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reserved[addr] = ln
	return addr
}

func (l *fakeListeners) Listen(addr string) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.listen = append(l.listen, addr)
	if l.refuse != nil {
		return "", l.refuse
	}
	ln, reserved := l.reserved[addr]
	if reserved {
		delete(l.reserved, addr)
	} else {
		var err error
		if ln, err = net.Listen("tcp", addr); err != nil {
			return "", err
		}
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
	for _, lns := range []map[string]net.Listener{l.open, l.reserved} {
		if ln, ok := lns[bound]; ok {
			delete(lns, bound)
			return ln.Close()
		}
	}
	return nil
}

func (l *fakeListeners) Swap(bound, addr string) (string, error) {
	if l.noSwap != nil {
		return "", l.noSwap
	}
	if err := l.Close(bound); err != nil {
		return "", err
	}
	now, err := ListenOnceFree(500*time.Millisecond, func() (string, error) { return l.Listen(addr) })
	if err != nil {
		l.mu.Lock()
		l.addrs = append(l.addrs, bound)
		l.mu.Unlock()
	}
	return now, err
}

func (l *fakeListeners) Addrs() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.addrs)
}

func (l *fakeListeners) holds(addr string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.open[addr] != nil || l.reserved[addr] != nil
}

func (l *fakeListeners) listened() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.listen)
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
	port, err := testenv.FreePort()
	if err != nil {
		t.Fatal(err)
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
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
	return newSwitchEnvWith(t, cpaAddr, coreListen, nil)
}

func newSwitchEnvWith(t *testing.T, cpaAddr, coreListen string, beforeStart func(coreConfig string)) *switchEnv {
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
	if beforeStart != nil {
		beforeStart(e.coreConfig)
	}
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

func equalStart(a, b cpaStart) bool {
	return a.Unit == b.Unit && a.WasEnabled == b.WasEnabled && a.Exe == b.Exe && slices.Equal(a.Args, b.Args) && a.Cwd == b.Cwd && a.App == b.App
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
	e.c.SetListenAddr(addr)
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
	if got, _ := e.c.networkListen(); got != back.Address {
		t.Errorf("GET /network still reports %q after switching back to %q", got, back.Address)
	}
	if s := e.c.Status(); s.Listen != back.Address || s.ListenAfterRestart != "" {
		t.Errorf("status: listen %q, after restart %q; want %q and nothing waiting", s.Listen, s.ListenAfterRestart, back.Address)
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

func TestSwitchEnvNeverGivesCoreTheCLIProxyAPIPort(t *testing.T) {
	var held []net.Listener
	for range 2 {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, ln)
	}
	taken, other := held[0].Addr().String(), held[1].Addr().String()
	for _, ln := range held {
		ln.Close()
	}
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

func TestSwitchSaysHowManyAccountsNeedAPackageNoRegistryOffers(t *testing.T) {
	e := newSwitchEnv(t, "")
	code, rep, body := e.switchCPA(true)
	if code != http.StatusOK {
		t.Fatalf("dry run: %d %s", code, body)
	}
	s := stepOf(rep, "install pluxy/claude")
	if s == nil || s.Status != management.SwitchStepSkipped {
		t.Fatalf("steps %v, want the install of pluxy/claude skipped", stepStatuses(rep))
	}
	if want := "no registry of this core offers it; 2 accounts need it"; s.Detail != want {
		t.Errorf("detail %q, want %q", s.Detail, want)
	}
}
