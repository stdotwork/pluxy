package cpa

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/testenv"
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

func only(t *testing.T, got []Setup) Setup {
	t.Helper()
	if len(got) != 1 {
		t.Fatalf("got %d setups, want 1: %+v", len(got), got)
	}
	return got[0]
}

func absRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(string(filepath.Separator))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestEnvironReadsTheProgramsOwnEnvironment(t *testing.T) {
	f := newFixture(t)
	f.write(filepath.Join(f.proc, "101", "environ"), "HOME=/home/a\x00HTTPS_PROXY=http://proxy:3128\x00")
	got := Environ(f.env(), &Runner{PID: 101})
	if want := []string{"HOME=/home/a", "HTTPS_PROXY=http://proxy:3128"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Environ = %q, want %q", got, want)
	}
	if got := Environ(f.env(), &Runner{PID: 102}); got != nil {
		t.Errorf("Environ of a gone program = %q, want nothing", got)
	}
}

func TestSymlinkedConfigResolved(t *testing.T) {
	f := newFixture(t)
	real := f.write("real/config.yaml", "")
	link := filepath.Join(f.home, ".cli-proxy-api")
	testenv.Symlink(t, filepath.Dir(real), link)
	f.write("cliproxyapi/placeholder", "")
	setup := only(t, Find(f.env()))
	if setup.Config != real || setup.Found != "folder" {
		t.Fatalf("got %+v", setup)
	}
}

func TestUserUnitShapes(t *testing.T) {
	h := filepath.Join(absRoot(t), "h")
	w := filepath.Join(h, "w")
	cases := map[string]struct {
		unit string
		want string
	}{
		"config flag absolute":     {"[Service]\nExecStart=/bin/cliproxyapi -config " + filepath.Join(h, "c.yaml") + "\n", filepath.Join(h, "c.yaml")},
		"relative to workdir":      {"[Service]\nWorkingDirectory=" + w + "\nExecStart=/bin/cliproxyapi -config c.yaml\n", filepath.Join(w, "c.yaml")},
		"workdir default":          {"[Service]\nWorkingDirectory=" + w + "\nExecStart=@/bin/cliproxyapi cliproxyapi\n", filepath.Join(w, "config.yaml")},
		"relative without workdir": {"[Service]\nExecStart=/bin/cliproxyapi -config c.yaml\n", ""},
		"no workdir no flag":       {"[Service]\nExecStart=/bin/cliproxyapi\n", ""},
		"other program":            {"[Service]\nWorkingDirectory=" + w + "\nExecStart=/bin/cpa\n", ""},
		"quoted":                   {"[Service]\nExecStart=\"/bin/cli-proxy-api\" -config \"" + filepath.Join(h, "a b", "c.yaml") + "\"\n", filepath.Join(h, "a b", "c.yaml")},
		"other section":            {"[Unit]\nExecStart=/bin/cliproxyapi -config " + filepath.Join(h, "c.yaml") + "\n", ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, _ := unitConfig(h, tc.unit)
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
	fiB, err := os.Stat(b)
	if err != nil {
		t.Fatal(err)
	}
	fiC, err := os.Stat(c)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{a, c, b}
	if os.SameFile(fiB, fiC) {
		want = []string{a, b}
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("got %v, want %v", paths, want)
	}

	upper := newFixture(t)
	onlyUpper := upper.write("CLIProxyAPI/config.yaml", "")
	if s := only(t, Find(upper.env())); s.Config != onlyUpper || s.Found != "folder" || s.Runner != nil {
		t.Fatalf("upper only: got %+v, want %q", s, onlyUpper)
	}
}

func TestAddressAndAuthDir(t *testing.T) {
	absAuth := filepath.Join(absRoot(t), "var", "auths")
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
		"auth absolute":     {fmt.Sprintf("auth-dir: %q\n", absAuth), ":8317", absAuth},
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
			authDir := filepath.Clean(filepath.FromSlash(strings.NewReplacer("~", f.home, "<cfg>", filepath.Dir(config)).Replace(tc.authDir)))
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

func TestOneConfigUnderTwoNamesIsOneSetup(t *testing.T) {
	f := newFixture(t)
	first := f.write("cliproxyapi/config.yaml", "port: 8318\n")
	second := filepath.Join(f.home, "CLIProxyAPI", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(second), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(first, second); err != nil && !errors.Is(err, fs.ErrExist) {
		t.Fatal(err)
	}
	setup := only(t, Find(f.env()))
	if setup.Config != first || setup.Address != ":8318" {
		t.Fatalf("got %+v, want %s on :8318", setup, first)
	}
}
