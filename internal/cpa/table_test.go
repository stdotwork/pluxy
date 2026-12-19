package cpa

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

type fakeProc struct {
	ppid, uid int
	started   uint64
	exe       string
	argv      []string
	cwd       string
	env       []string
}

type fakeTable map[int]fakeProc

func (t fakeTable) list() []procEntry {
	var out []procEntry
	for pid, p := range t {
		out = append(out, procEntry{PID: pid, PPID: p.ppid, UID: p.uid, Started: p.started})
	}
	slices.SortFunc(out, func(a, b procEntry) int { return a.PID - b.PID })
	return out
}

func (t fakeTable) entry(pid int) (procEntry, bool) {
	p, ok := t[pid]
	return procEntry{PID: pid, PPID: p.ppid, UID: p.uid, Started: p.started}, ok
}

func (t fakeTable) command(pid int) (string, []string, bool) {
	p, ok := t[pid]
	return p.exe, p.argv, ok && len(p.argv) > 0
}

func (t fakeTable) cwd(pid int) (string, bool) {
	p := t[pid]
	return p.cwd, p.cwd != ""
}

func (t fakeTable) environ(pid int) []string { return t[pid].env }

func (f *fixture) tableEnv(t fakeTable) Env {
	return Env{Home: f.home, UID: os.Getuid(), table: t}
}

func TestTableProcessesOfThisUser(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "port: 8400\n")
	other := f.write("other/config.yaml", "")
	me := os.Getuid()
	table := fakeTable{
		10: {ppid: 9, uid: me, started: 77, exe: "/opt/cpa/cli-proxy-api", argv: []string{"./cli-proxy-api", "-config", config}, cwd: "/"},
		11: {ppid: 9, uid: me + 1, exe: "/opt/cpa/cli-proxy-api", argv: []string{"cli-proxy-api", "-config", other}, cwd: "/"},
		12: {ppid: 9, uid: me, exe: "/usr/bin/nginx", argv: []string{"nginx", "-config", other}, cwd: "/"},
		13: {ppid: 9, uid: me, exe: "/opt/cpa/cpa", argv: []string{"cliproxyapi", "-config", other}, cwd: "/"},
	}
	setup := only(t, Find(f.tableEnv(table)))
	want := Setup{
		Config: config, AuthDir: filepath.Join(f.home, ".cli-proxy-api"), Address: ":8400", Found: "process",
		Runner: &Runner{PID: 10, Exe: "/opt/cpa/cli-proxy-api", Args: []string{"-config", config}, Cwd: "/", Started: 77},
	}
	if !reflect.DeepEqual(setup, want) {
		t.Fatalf("got %+v runner %+v\nwant %+v runner %+v", setup, setup.Runner, want, want.Runner)
	}
}

func TestTableConfigFromTheWorkingFolder(t *testing.T) {
	f := newFixture(t)
	work := filepath.Join(f.home, "work")
	plain := f.write("work/config.yaml", "")
	named := f.write("work/conf/my.yaml", "")
	cases := map[string]struct {
		proc fakeProc
		want string
	}{
		"no flag":                     {fakeProc{argv: []string{"/somewhere/CLIProxyAPI"}, cwd: work}, plain},
		"relative flag":               {fakeProc{argv: []string{"cliproxyapi", "--config=conf/my.yaml"}, cwd: work}, named},
		"name from argv without exe":  {fakeProc{argv: []string{"/x/Cli-Proxy-API-Plus", "-config", "conf/my.yaml"}, cwd: work}, named},
		"relative flag without a cwd": {fakeProc{argv: []string{"cliproxyapi", "-config", "conf/my.yaml"}}, ""},
		"no flag without a cwd":       {fakeProc{argv: []string{"cliproxyapi"}}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			tc.proc.uid, tc.proc.ppid = os.Getuid(), 2
			got := Find(f.tableEnv(fakeTable{20: tc.proc}))
			var running []string
			for _, s := range got {
				if s.Runner != nil {
					running = append(running, s.Config)
				}
			}
			if tc.want == "" && len(running) != 0 || tc.want != "" && !reflect.DeepEqual(running, []string{tc.want}) {
				t.Fatalf("running setups %q, want %q", running, tc.want)
			}
		})
	}
}

func TestTableProcessStartedByALaunchAgent(t *testing.T) {
	f := newFixture(t)
	config := f.write("cliproxyapi/config.yaml", "")
	exe := filepath.Join(f.home, "cliproxyapi", "cli-proxy-api")
	f.write("Library/LaunchAgents/com.example.cliproxyapi.plist", plist(
		"<key>Label</key><string>com.example.cliproxyapi</string>",
		"<key>ProgramArguments</key><array><string>"+exe+"</string></array>",
		"<key>WorkingDirectory</key><string>"+filepath.Dir(config)+"</string>",
	))
	byLaunchd := fakeProc{ppid: launchdPID, uid: os.Getuid(), started: 5, exe: exe, argv: []string{exe}, cwd: filepath.Dir(config)}

	setup := only(t, Find(f.tableEnv(fakeTable{30: byLaunchd})))
	if setup.Found != "service" || setup.Unit != "com.example.cliproxyapi" || setup.Runner == nil || setup.Runner.Unit != "com.example.cliproxyapi" || setup.Runner.System {
		t.Fatalf("got %+v runner %+v", setup, setup.Runner)
	}

	byHand := byLaunchd
	byHand.ppid = 400
	setup = only(t, Find(f.tableEnv(fakeTable{30: byHand, 400: {ppid: 1, uid: os.Getuid(), exe: "/bin/zsh", argv: []string{"-zsh"}}})))
	if setup.Found != "process" || setup.Unit != "com.example.cliproxyapi" || setup.Runner == nil || setup.Runner.Unit != "" {
		t.Fatalf("started from a shell: got %+v runner %+v", setup, setup.Runner)
	}

	orphan := byLaunchd
	orphan.argv = []string{exe, "-config", f.write("elsewhere/config.yaml", "")}
	got := Find(f.tableEnv(fakeTable{30: orphan}))
	if len(got) != 2 || got[0].Runner == nil || got[0].Runner.Unit != "" || got[0].Found != "process" {
		t.Fatalf("a program launchd adopted: got %+v", got)
	}
}

func TestTableProcessStartedByEasyCLIProxyAPI(t *testing.T) {
	f := newFixture(t)
	config := f.write("Applications/EasyCLIProxyAPI/cpa-core/config.yaml", "")
	me := os.Getuid()
	app := "/Applications/EasyCLIProxyAPI.app/Contents/MacOS/EasyCLIProxyAPI"
	table := fakeTable{
		50: {ppid: launchdPID, uid: me, exe: app, argv: []string{app}},
		51: {ppid: 50, uid: me, exe: "/x/cpa-core/cli-proxy-api", argv: []string{"./cli-proxy-api", "-config", config}, cwd: filepath.Dir(config)},
	}
	setup := only(t, Find(f.tableEnv(table)))
	if setup.Found != "app" || setup.Runner == nil || setup.Runner.App != "EasyCLIProxyAPI" || setup.Runner.PID != 51 {
		t.Fatalf("got %+v runner %+v", setup, setup.Runner)
	}
}

func TestTableRunnersSameAndEnviron(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	exe := "/opt/cpa/cliproxyapi"
	table := fakeTable{
		60: {ppid: 2, uid: os.Getuid(), started: 1000, exe: exe, argv: []string{exe, "-config", config}, env: []string{"HOME=/h", "HTTPS_PROXY=http://proxy:3128"}},
		61: {ppid: 2, uid: os.Getuid(), started: 2000, exe: exe, argv: []string{exe, "-config", config}},
	}
	env := f.tableEnv(table)
	rs := Runners(env, config)
	if len(rs) != 2 || rs[0].PID != 60 || rs[1].PID != 61 || rs[0].Started != 1000 {
		t.Fatalf("runners %+v", rs)
	}
	r := rs[0]
	if !Same(env, r) {
		t.Fatalf("the same process is not the same: %+v", r)
	}
	if got, want := Environ(env, r), []string{"HOME=/h", "HTTPS_PROXY=http://proxy:3128"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
	for name, change := range map[string]func(*Runner, *Env){
		"another start time":  func(r *Runner, _ *Env) { r.Started++ },
		"no start time":       func(r *Runner, _ *Env) { r.Started = 0 },
		"another program":     func(r *Runner, _ *Env) { r.Exe = "/usr/bin/other" },
		"another owner":       func(_ *Runner, e *Env) { e.UID++ },
		"the process is gone": func(r *Runner, _ *Env) { r.PID = 69 },
		"the pid was reused": func(_ *Runner, e *Env) {
			e.table = fakeTable{60: {uid: os.Getuid(), started: 3000, exe: exe, argv: []string{exe}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			other, otherEnv := *r, env
			change(&other, &otherEnv)
			if Same(otherEnv, &other) {
				t.Errorf("counted as the same: %+v", other)
			}
		})
	}
}

func TestParseProcargs(t *testing.T) {
	raw := func(argc uint32, rest string) []byte {
		b := binary.LittleEndian.AppendUint32(nil, argc)
		return append(b, rest...)
	}
	cases := map[string]struct {
		b    []byte
		exe  string
		argv []string
		env  []string
		ok   bool
	}{
		"argv and env": {raw(3, "/opt/cpa/cli-proxy-api\x00\x00\x00\x00./cli-proxy-api\x00-config\x00/h/a b/config.yaml\x00HOME=/h\x00A=1\x00\x00ptr_munge=\x00"),
			"/opt/cpa/cli-proxy-api", []string{"./cli-proxy-api", "-config", "/h/a b/config.yaml"}, []string{"HOME=/h", "A=1"}, true},
		"empty argument kept": {raw(2, "/bin/x\x00\x00x\x00\x00HOME=/h\x00"), "/bin/x", []string{"x", ""}, []string{"HOME=/h"}, true},
		"no env":              {raw(1, "/bin/x\x00x\x00"), "/bin/x", []string{"x"}, nil, true},
		"cut short":           {raw(3, "/bin/x\x00x\x00y"), "", nil, nil, false},
		"no argc":             {[]byte{1, 0}, "", nil, nil, false},
		"argc zero":           {raw(0, "/bin/x\x00"), "", nil, nil, false},
		"argc past the end":   {raw(1<<30, "/bin/x\x00x\x00"), "", nil, nil, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			exe, argv, env, ok := parseProcargs(tc.b)
			if exe != tc.exe || !reflect.DeepEqual(argv, tc.argv) || !reflect.DeepEqual(env, tc.env) || ok != tc.ok {
				t.Fatalf("got %q %q %q %v, want %q %q %q %v", exe, argv, env, ok, tc.exe, tc.argv, tc.env, tc.ok)
			}
		})
	}
}

func TestParseKinfoProcs(t *testing.T) {
	le := binary.LittleEndian
	kinfo := func(pid, ppid int32, uid uint32, sec int64, usec int32) []byte {
		k := make([]byte, kinfoProcSize)
		le.PutUint64(k[kinfoStartSec:], uint64(sec))
		le.PutUint32(k[kinfoStartUsec:], uint32(usec))
		le.PutUint32(k[kinfoPID:], uint32(pid))
		le.PutUint32(k[kinfoPPID:], uint32(ppid))
		le.PutUint32(k[kinfoUID:], uid)
		return k
	}
	b := slices.Concat(kinfo(1, 0, 0, 1700000000, 5), kinfo(4242, 1, 501, 1700000100, 999999), []byte{1, 2, 3})
	got := parseKinfoProcs(b)
	want := []procEntry{
		{PID: 1, PPID: 0, UID: 0, Started: 1700000000_000005},
		{PID: 4242, PPID: 1, UID: 501, Started: 1700000100_999999},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
