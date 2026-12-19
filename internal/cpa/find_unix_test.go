//go:build unix

package cpa

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type proc struct {
	pid    int
	ppid   int
	exe    string
	argv   []string
	cwd    string
	cgroup string
	start  uint64
}

func (f *fixture) process(p proc) {
	f.t.Helper()
	dir := filepath.Join(f.proc, fmt.Sprint(p.pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	if p.exe != "" {
		if err := os.Symlink(p.exe, filepath.Join(dir, "exe")); err != nil {
			f.t.Fatal(err)
		}
	}
	if p.cwd != "" {
		if err := os.Symlink(p.cwd, filepath.Join(dir, "cwd")); err != nil {
			f.t.Fatal(err)
		}
	}
	f.write(filepath.Join(dir, "cmdline"), strings.Join(p.argv, "\x00")+"\x00")
	f.write(filepath.Join(dir, "cgroup"), p.cgroup)
	stat := fmt.Sprintf("%d (name with ) paren) S %d 1 1 0 -1\n", p.pid, p.ppid)
	if p.start != 0 {
		stat = fmt.Sprintf("%d (cli-proxy-api) S %d 1 1 0 -1 4194560 100 0 0 0 1 1 0 0 20 0 1 0 %d 1000 100\n", p.pid, p.ppid, p.start)
	}
	f.write(filepath.Join(dir, "stat"), stat)
	f.write(filepath.Join(dir, "status"), fmt.Sprintf("Name:\tx\nUid:\t%d\t%d\t%d\t%d\n", os.Getuid(), os.Getuid(), os.Getuid(), os.Getuid()))
}

func TestEasyCLILayout(t *testing.T) {
	for _, app := range []string{"EasyCLIProxyAPI", "cpa-gui"} {
		t.Run(app, func(t *testing.T) {
			f := newFixture(t)
			config := f.write("apps/EasyCLIProxyAPI/cpa-core/config.yaml", "port: 8317\nauth-dir: ~/auths\n")
			f.process(proc{pid: 100, ppid: 1, exe: "/opt/EasyCLIProxyAPI/" + app, argv: []string{"/opt/EasyCLIProxyAPI/" + app}, cwd: "/", cgroup: "0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-easycli-1.scope\n"})
			f.process(proc{pid: 101, ppid: 100, exe: "/x/cpa-core/cli-proxy-api", argv: []string{"./cli-proxy-api", "-config", config}, cwd: filepath.Dir(config), cgroup: "0::/user.slice/user-1000.slice/user@1000.service/app.slice/app-easycli-1.scope\n"})
			setup := only(t, Find(f.env()))
			want := Setup{
				Config: config, AuthDir: filepath.Join(f.home, "auths"), Address: ":8317", Found: "app",
				Runner: &Runner{PID: 101, Exe: "/x/cpa-core/cli-proxy-api", Args: []string{"-config", config}, Cwd: filepath.Dir(config), App: app},
			}
			if !reflect.DeepEqual(setup, want) {
				t.Fatalf("got %+v runner %+v\nwant %+v runner %+v", setup, setup.Runner, want, want.Runner)
			}
		})
	}
}

func TestInstallerLayoutUserUnit(t *testing.T) {
	f := newFixture(t)
	config := f.write("cliproxyapi/config.yaml", "")
	f.write(".config/systemd/user/cliproxyapi.service", "[Unit]\nDescription=x\n[Service]\nWorkingDirectory=%h/cliproxyapi\nExecStart=%h/cliproxyapi/cli-proxy-api\n")
	cgroup := "0::/user.slice/user-1000.slice/user@1000.service/app.slice/cliproxyapi.service\n"
	f.process(proc{pid: 200, ppid: 1, exe: filepath.Join(f.home, "cliproxyapi/cli-proxy-api"), argv: []string{"/x/cli-proxy-api"}, cwd: filepath.Dir(config), cgroup: cgroup})
	setup := only(t, Find(f.env()))
	if setup.Config != config || setup.Found != "service" || setup.Runner == nil {
		t.Fatalf("got %+v", setup)
	}
	if r := setup.Runner; r.Unit != "cliproxyapi.service" || r.System || r.App != "" || r.PID != 200 {
		t.Fatalf("runner %+v", r)
	}
}

func TestSystemUnit(t *testing.T) {
	f := newFixture(t)
	config := f.write("srv/config.yaml", "")
	f.process(proc{pid: 300, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"/usr/bin/cliproxyapi", "--config=" + config}, cwd: "/", cgroup: "0::/system.slice/cliproxyapi.service\n"})
	r := only(t, Find(f.env())).Runner
	if r == nil || r.Unit != "cliproxyapi.service" || !r.System {
		t.Fatalf("runner %+v", r)
	}
}

func TestProcessInAServiceItWasNotStartedBy(t *testing.T) {
	for _, tc := range []struct {
		name   string
		chain  []proc
		cgroup string
		unit   string
	}{
		{"started by a program the service runs", []proc{
			{pid: 50, ppid: 1, exe: "/usr/bin/hosted-agent", argv: []string{"hosted-agent"}},
			{pid: 51, ppid: 50, exe: "/usr/bin/go-test", argv: []string{"go-test"}},
		}, "0::/system.slice/hosted-agent.service\n", ""},
		{"started from a terminal's service", []proc{
			{pid: 60, ppid: 1, exe: "/usr/lib/systemd/systemd", argv: []string{"/usr/lib/systemd/systemd", "--user"}},
			{pid: 61, ppid: 60, exe: "/usr/libexec/gnome-terminal-server", argv: []string{"gnome-terminal-server"}},
			{pid: 62, ppid: 61, exe: "/usr/bin/bash", argv: []string{"bash"}},
		}, "0::/user.slice/user-1000.slice/user@1000.service/app.slice/gnome-terminal-server.service\n", ""},
		{"started by the user manager through a shell", []proc{
			{pid: 70, ppid: 1, exe: "/usr/lib/systemd/systemd", argv: []string{"/usr/lib/systemd/systemd", "--user"}},
			{pid: 71, ppid: 70, exe: "/usr/bin/bash", argv: []string{"/bin/sh", "-c", "cli-proxy-api"}},
		}, "0::/user.slice/user-1000.slice/user@1000.service/app.slice/cliproxyapi.service\n", "cliproxyapi.service"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			config := f.write("cliproxyapi/config.yaml", "")
			for _, p := range tc.chain {
				p.cwd, p.cgroup = "/", tc.cgroup
				f.process(p)
			}
			parent := tc.chain[len(tc.chain)-1].pid
			f.process(proc{pid: parent + 100, ppid: parent, exe: "/usr/bin/cli-proxy-api", argv: []string{"cli-proxy-api", "-config", config}, cwd: "/", cgroup: tc.cgroup})
			r := only(t, Find(f.env())).Runner
			if r == nil || r.Unit != tc.unit || r.System {
				t.Fatalf("runner %+v, want unit %q", r, tc.unit)
			}
		})
	}
}

func TestProcessWithoutConfigFlagUsesCwd(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	f.process(proc{pid: 400, ppid: 1, exe: "/usr/bin/CLIProxyAPI", argv: []string{"CLIProxyAPI"}, cwd: filepath.Dir(config)})
	setup := only(t, Find(f.env()))
	if setup.Config != config || setup.Found != "process" || setup.Runner.Unit != "" {
		t.Fatalf("got %+v", setup)
	}
}

func TestRelativeConfigFlagAgainstCwd(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/conf/my.yaml", "")
	for name, args := range map[string][]string{
		"separate": {"cliproxyapi", "-config", "conf/my.yaml"},
		"inline":   {"cliproxyapi", "-config=conf/my.yaml"},
		"double":   {"cliproxyapi", "--config", "conf/my.yaml"},
	} {
		t.Run(name, func(t *testing.T) {
			f := f
			os.RemoveAll(f.proc)
			f.process(proc{pid: 500, ppid: 1, argv: args, cwd: filepath.Join(f.home, "work")})
			setup := only(t, Find(f.env()))
			if setup.Config != config {
				t.Fatalf("got %+v", setup)
			}
		})
	}
}

func TestProgramNameFromArgvWhenExeUnreadable(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	f.process(proc{pid: 510, ppid: 1, argv: []string{"/somewhere/Cli-Proxy-API-Plus"}, cwd: filepath.Dir(config)})
	if only(t, Find(f.env())).Runner == nil {
		t.Fatal("no runner")
	}
}

func TestOtherProgramsIgnored(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	f.process(proc{pid: 520, ppid: 1, exe: "/usr/bin/cpa", argv: []string{"cpa"}, cwd: filepath.Dir(config)})
	f.process(proc{pid: 521, ppid: 1, exe: "/usr/bin/nginx", argv: []string{"nginx", "-config", config}, cwd: filepath.Dir(config)})
	if got := Find(f.env()); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestProcessOfAnotherUIDIgnored(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	f.process(proc{pid: 600, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi"}, cwd: filepath.Dir(config)})
	env := f.env()
	env.UID++
	if got := Find(env); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if got := Runners(env, config); len(got) != 0 {
		t.Fatalf("runners %+v", got)
	}
}

func TestConfigOutsideHomeNeverOpened(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("mode 000 does not stop root")
	}
	f := newFixture(t)
	outside := filepath.Join(filepath.Dir(f.home), "outside")
	path := f.write(filepath.Join(outside, "config.yaml"), "port: 9999\n")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.home, "cliproxyapi")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	f.process(proc{pid: 700, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi", "-config", path}, cwd: outside})
	f.write(".config/systemd/user/x.service", "[Service]\nExecStart="+filepath.Join(outside, "cliproxyapi")+" -config "+path+"\n")
	if got := Find(f.env()); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if got := Runners(f.env(), path); len(got) != 0 {
		t.Fatalf("runners %+v", got)
	}
}

func TestDuplicatesReportedOnce(t *testing.T) {
	f := newFixture(t)
	config := f.write("cliproxyapi/config.yaml", "")
	f.write(".config/systemd/user/cliproxyapi.service", "[Service]\nExecStart=-"+filepath.Join(f.home, "cliproxyapi/cliproxyapi")+" -config "+config+"\n")
	f.write(".config/autostart/easy.desktop", "[Desktop Entry]\nExec="+filepath.Join(f.home, "cliproxyapi/EasyCLIProxyAPI")+" --hidden\n")
	f.process(proc{pid: 800, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi", "-config", config}, cwd: "/"})
	f.process(proc{pid: 801, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi", "-config", config}, cwd: "/"})
	setup := only(t, Find(f.env()))
	if setup.Found != "process" || setup.Runner.PID != 800 {
		t.Fatalf("got %+v runner %+v", setup, setup.Runner)
	}
	if got := Runners(f.env(), config); len(got) != 2 || got[0].PID != 800 || got[1].PID != 801 {
		t.Fatalf("runners %+v", got)
	}
}

func TestRunningSetupsSortFirst(t *testing.T) {
	f := newFixture(t)
	f.write(".cli-proxy-api/config.yaml", "")
	running := f.write("zzz/config.yaml", "")
	f.process(proc{pid: 900, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi", "-config", running}, cwd: "/"})
	got := Find(f.env())
	if len(got) != 2 || got[0].Config != running || got[1].Runner != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestRunnerCarriesItsStartTime(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	f.process(proc{pid: 1000, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi", "-config", config}, cwd: "/", start: 987654})
	f.process(proc{pid: 1001, ppid: 1, exe: "/usr/bin/cliproxyapi", argv: []string{"cliproxyapi", "-config", config}, cwd: "/"})
	got := Runners(f.env(), config)
	if len(got) != 2 || got[0].Started != 987654 || got[1].Started != 0 {
		t.Fatalf("runners %+v", got)
	}
	if s := only(t, Find(f.env())); s.Runner == nil || s.Runner.PID != 1000 || s.Runner.Started != 987654 {
		t.Fatalf("setup %+v runner %+v", s, s.Runner)
	}
	s, err := Load(f.env(), config)
	if err != nil || s.Runner == nil || s.Runner.Started != 987654 {
		t.Fatalf("load %+v: %v", s, err)
	}
}

func TestSame(t *testing.T) {
	f := newFixture(t)
	config := f.write("work/config.yaml", "")
	exe := filepath.Join(f.home, "bin", "cli-proxy-api")
	f.process(proc{pid: 1100, ppid: 1, exe: exe, argv: []string{exe, "-config", config}, cwd: "/", start: 5000})
	r := Runners(f.env(), config)[0]

	if !Same(f.env(), r) {
		t.Fatalf("the same process is not the same: %+v", r)
	}
	t.Run("another start time", func(t *testing.T) {
		other := *r
		other.Started++
		if Same(f.env(), &other) {
			t.Error("a different start time counted as the same")
		}
	})
	t.Run("no start time recorded", func(t *testing.T) {
		other := *r
		other.Started = 0
		if Same(f.env(), &other) {
			t.Error("a runner without a start time counted as the same")
		}
	})
	t.Run("another program", func(t *testing.T) {
		other := *r
		other.Exe = "/usr/bin/other"
		if Same(f.env(), &other) {
			t.Error("a different exe counted as the same")
		}
	})
	t.Run("another owner", func(t *testing.T) {
		env := f.env()
		env.UID++
		if Same(env, r) {
			t.Error("a process of another user counted as the same")
		}
	})
	t.Run("the process is gone", func(t *testing.T) {
		other := *r
		other.PID = 1199
		if Same(f.env(), &other) {
			t.Error("a missing process counted as the same")
		}
	})
	t.Run("the pid now runs another process", func(t *testing.T) {
		g := newFixture(t)
		g.process(proc{pid: 1100, ppid: 1, exe: exe, argv: []string{exe, "-config", config}, cwd: "/", start: 6000})
		if Same(g.env(), r) {
			t.Error("a pid reused later counted as the same")
		}
	})
}
