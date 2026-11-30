package cpa

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

type fixture struct {
	t    *testing.T
	home string
	proc string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, home: filepath.Join(root, "home"), proc: filepath.Join(root, "proc")}
	for _, dir := range []string{f.home, f.proc} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f *fixture) env() Env { return Env{Home: f.home, Proc: f.proc, UID: os.Getuid()} }

func (f *fixture) write(path, content string) string {
	f.t.Helper()
	if !filepath.IsAbs(path) {
		path = filepath.Join(f.home, path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		f.t.Fatal(err)
	}
	return path
}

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

func only(t *testing.T, got []Setup) Setup {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %d setups, want 1: %+v", len(got), got)
	}
	return got[0]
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

func TestEnvironReadsTheProgramsOwnEnvironment(t *testing.T) {
	f := newFixture(t)
	f.process(proc{pid: 101, ppid: 1, exe: "/x/cli-proxy-api", argv: []string{"/x/cli-proxy-api"}, cwd: "/"})
	f.write(filepath.Join(f.proc, "101", "environ"), "HOME=/home/a\x00HTTPS_PROXY=http://proxy:3128\x00")
	got := Environ(f.env(), &Runner{PID: 101})
	if want := []string{"HOME=/home/a", "HTTPS_PROXY=http://proxy:3128"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
	if got := Environ(f.env(), &Runner{PID: 102}); got != nil {
		t.Errorf("Environ of a gone program = %q, want nothing", got)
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
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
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

func TestSymlinkedConfigResolved(t *testing.T) {
	f := newFixture(t)
	real := f.write("real/config.yaml", "")
	link := filepath.Join(f.home, ".cli-proxy-api")
	if err := os.Symlink(filepath.Dir(real), link); err != nil {
		t.Fatal(err)
	}
	f.write("cliproxyapi/placeholder", "")
	setup := only(t, Find(f.env()))
	if setup.Config != real || setup.Found != "folder" {
		t.Fatalf("got %+v", setup)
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

func TestUserUnitShapes(t *testing.T) {
	cases := map[string]struct {
		unit string
		want string
	}{
		"config flag absolute":     {"[Service]\nExecStart=/bin/cliproxyapi -config /h/c.yaml\n", "/h/c.yaml"},
		"relative to workdir":      {"[Service]\nWorkingDirectory=/h/w\nExecStart=/bin/cliproxyapi -config c.yaml\n", "/h/w/c.yaml"},
		"workdir default":          {"[Service]\nWorkingDirectory=/h/w\nExecStart=@/bin/cliproxyapi cliproxyapi\n", "/h/w/config.yaml"},
		"relative without workdir": {"[Service]\nExecStart=/bin/cliproxyapi -config c.yaml\n", ""},
		"no workdir no flag":       {"[Service]\nExecStart=/bin/cliproxyapi\n", ""},
		"other program":            {"[Service]\nWorkingDirectory=/h/w\nExecStart=/bin/cpa\n", ""},
		"quoted":                   {"[Service]\nExecStart=\"/bin/cli-proxy-api\" -config \"/h/a b/c.yaml\"\n", "/h/a b/c.yaml"},
		"other section":            {"[Unit]\nExecStart=/bin/cliproxyapi -config /h/c.yaml\n", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, _ := unitConfig("/h", tc.unit)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAutostartEasyCLI(t *testing.T) {
	f := newFixture(t)
	config := f.write("Apps/easy/cpa-core/config.yaml", "")
	f.write(".config/autostart/a.desktop", "[Desktop Entry]\nType=Application\nExec="+filepath.Join(f.home, "Apps/easy/EasyCLIProxyAPI")+" --minimized\n")
	f.write(".config/autostart/b.desktop", "[Desktop Entry]\nExec=/usr/bin/firefox\n")
	setup := only(t, Find(f.env()))
	if setup.Config != config || setup.Found != "app" || setup.Runner != nil {
		t.Fatalf("got %+v", setup)
	}
}

func TestFixedFolders(t *testing.T) {
	f := newFixture(t)
	a := f.write(".cli-proxy-api/config.yaml", "")
	b := f.write("cliproxyapi/config.yaml", "")
	c := f.write("CLIProxyAPI/config.yaml", "")
	f.write("other/config.yaml", "")
	got := Find(f.env())
	var paths []string
	for _, s := range got {
		if s.Found != "folder" || s.Runner != nil {
			t.Fatalf("setup %+v", s)
		}
		paths = append(paths, s.Config)
	}
	if want := []string{a, c, b}; !reflect.DeepEqual(paths, want) {
		t.Fatalf("got %v, want %v", paths, want)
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

func TestAddressAndAuthDir(t *testing.T) {
	cases := map[string]struct {
		yaml    string
		address string
		authDir string
	}{
		"empty":             {"", ":8317", "~/.cli-proxy-api"},
		"legacy flat":       {"host: 127.0.0.1\nport: 9000\n", "127.0.0.1:9000", "~/.cli-proxy-api"},
		"v8 server":         {"server:\n  host: 0.0.0.0\n  port: 9100\n", "0.0.0.0:9100", "~/.cli-proxy-api"},
		"server wins":       {"host: 1.1.1.1\nport: 1\nserver:\n  host: 2.2.2.2\n  port: 2\n", "2.2.2.2:2", "~/.cli-proxy-api"},
		"host empty":        {"host: \"\"\nport: 8400\n", ":8400", "~/.cli-proxy-api"},
		"port missing":      {"host: localhost\n", "localhost:8317", "~/.cli-proxy-api"},
		"port zero":         {"port: 0\n", ":8317", "~/.cli-proxy-api"},
		"ipv6":              {"host: \"::1\"\nport: 8500\n", "[::1]:8500", "~/.cli-proxy-api"},
		"auth tilde":        {"auth-dir: ~/auths\n", ":8317", "~/auths"},
		"auth absolute":     {"auth-dir: /var/auths\n", ":8317", "/var/auths"},
		"auth relative":     {"auth-dir: rel/auths\n", ":8317", "<cfg>/rel/auths"},
		"v8 auth":           {"oauth:\n  auth-dir: ~/v8\n", ":8317", "~/v8"},
		"unparsable":        {"port: [\n", ":8317", "~/.cli-proxy-api"},
		"untranslatable ok": {"port: 8600\nauth-dir: ~/x\nrouting: 5\n", ":8600", "~/x"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			config := f.write(".cli-proxy-api/config.yaml", tc.yaml)
			setup := only(t, Find(f.env()))
			authDir := strings.NewReplacer("~", f.home, "<cfg>", filepath.Dir(config)).Replace(tc.authDir)
			if setup.Address != tc.address || setup.AuthDir != authDir {
				t.Fatalf("got address %q auth %q, want %q %q", setup.Address, setup.AuthDir, tc.address, authDir)
			}
		})
	}
}

func TestOversizedConfigStillCounts(t *testing.T) {
	f := newFixture(t)
	f.write(".cli-proxy-api/config.yaml", "port: 9000\n#"+strings.Repeat("x", maxConfigBytes))
	setup := only(t, Find(f.env()))
	if setup.Address != ":8317" {
		t.Fatalf("got %+v", setup)
	}
}

func TestMissingPieces(t *testing.T) {
	f := newFixture(t)
	if got := Find(f.env()); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if got := Find(Env{Home: "relative", Proc: f.proc, UID: os.Getuid()}); got != nil {
		t.Fatalf("got %+v", got)
	}
	if got := Find(Env{Home: f.home, Proc: filepath.Join(f.proc, "none"), UID: os.Getuid()}); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
	if got := Runners(f.env(), filepath.Join(f.home, "missing.yaml")); len(got) != 0 {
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

func TestSetupFillsUnitAutostartAndTLS(t *testing.T) {
	cases := map[string]struct {
		yaml string
		tls  bool
	}{
		"off":            {"port: 8317\n", false},
		"top level on":   {"port: 8317\ntls:\n  enable: true\n  cert: x\n  key: y\n", true},
		"server on":      {"server:\n  port: 8317\n  tls:\n    enable: true\n", true},
		"explicitly off": {"tls:\n  enable: false\n", false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			config := f.write("easy/cpa-core/config.yaml", tc.yaml)
			f.write(".config/systemd/user/cliproxyapi.service", "[Service]\nExecStart="+filepath.Join(f.home, "easy/cpa-core/cli-proxy-api")+" -config "+config+"\n")
			desktop := f.write(".config/autostart/easy.desktop", "[Desktop Entry]\nExec="+filepath.Join(f.home, "easy/EasyCLIProxyAPI")+" --hidden\n")
			found := only(t, Find(f.env()))
			loaded, err := Load(f.env(), config)
			if err != nil {
				t.Fatal(err)
			}
			for what, s := range map[string]Setup{"Find": found, "Load": loaded} {
				if s.Config != config || s.Unit != "cliproxyapi.service" || s.TLS != tc.tls || s.Autostart != desktop {
					t.Errorf("%s: %+v, want autostart %q", what, s, desktop)
				}
			}
		})
	}
}
