package tailscale

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/next/management"
)

func onGOOS(t *testing.T, name string) {
	t.Helper()
	was := goos
	goos = name
	t.Cleanup(func() { goos = was })
}

func writeProgram(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

const appWrapperScript = "#!/bin/sh\nexec /Applications/Tailscale.app/Contents/MacOS/Tailscale \"$@\"\n"

type macInstalls struct{ homebrew, other, wrapper, inApp, gone string }

func newMacInstalls(t *testing.T) macInstalls {
	t.Helper()
	root := t.TempDir()
	cellar := writeProgram(t, filepath.Join(root, "opt", "homebrew", "Cellar", "tailscale", "1.104.5", "bin", "tailscale"), "\xcf\xfa\xed\xfe")
	linked := filepath.Join(root, "opt", "homebrew", "bin", "tailscale")
	if err := os.MkdirAll(filepath.Dir(linked), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(cellar, linked); err != nil {
		t.Fatal(err)
	}
	return macInstalls{
		homebrew: linked,
		other:    writeProgram(t, filepath.Join(root, "nix", "bin", "tailscale"), "\xcf\xfa\xed\xfe"),
		wrapper:  writeProgram(t, filepath.Join(root, "usr", "local", "bin", "tailscale"), appWrapperScript),
		inApp:    writeProgram(t, filepath.Join(root, "Applications", "Tailscale.app", "Contents", "MacOS", "Tailscale"), "\xcf\xfa\xed\xfe"),
		gone:     filepath.Join(root, "missing", "tailscale"),
	}
}

func TestAMacNamesWhatItFoundTailscaleAs(t *testing.T) {
	onGOOS(t, "darwin")
	m := newMacInstalls(t)
	for _, tc := range []struct {
		name, program string
		want          setup
	}{
		{"Homebrew's formula, linked into its bin folder", m.homebrew, withHomebrew},
		{"a command-line build from somewhere else", m.other, withMacDaemon},
		{"the script the standalone app puts on PATH", m.wrapper, withApp},
		{"the program inside the app", m.inApp, withApp},
		{"a program that cannot be read", m.gone, withApp},
	} {
		if got := setupOf(tc.program); got != tc.want {
			t.Errorf("%s: setup %d; want %d", tc.name, got, tc.want)
		}
	}
}

func TestEachInstallGetsFixesThatWorkForIt(t *testing.T) {
	m := newMacInstalls(t)
	oldUser := currentUser
	currentUser = func() string { return "ana" }
	t.Cleanup(func() { currentUser = oldUser })
	for _, tc := range []struct {
		name, goos, program                        string
		notRunning, loggedOut, stopped, noOperator string
	}{
		{"Linux", "linux", m.homebrew, "sudo systemctl enable --now tailscaled", "sudo tailscale up", "sudo tailscale up", "sudo tailscale set --operator=ana"},
		{"Windows", "windows", m.homebrew, "open the Tailscale app", "sign in from the Tailscale app", "turn Tailscale on in its app", "run pluxy as an administrator of this computer"},
		{"a Mac with Homebrew's formula", "darwin", m.homebrew, "sudo brew services start tailscale", "sudo tailscale up", "sudo tailscale up", "sudo tailscale set --operator=ana"},
		{"a Mac with another command-line build", "darwin", m.other, "sudo tailscaled install-system-daemon", "sudo tailscale up", "sudo tailscale up", "sudo tailscale set --operator=ana"},
		{"a Mac with the app's script", "darwin", m.wrapper, "open the Tailscale app", "sign in from the Tailscale app", "turn Tailscale on in its app", "run pluxy as an administrator of this computer"},
		{"a Mac with the app's own program", "darwin", m.inApp, "open the Tailscale app", "sign in from the Tailscale app", "turn Tailscale on in its app", "run pluxy as an administrator of this computer"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			onGOOS(t, tc.goos)
			for _, c := range []struct{ what, got, want string }{
				{"not running", notRunning(tc.program).Fix, tc.notRunning},
				{"not running, by state", byState(management.TailscaleNotRunning, "", tc.program).Fix, tc.notRunning},
				{"logged out", byState(management.TailscaleLoggedOut, "", tc.program).Fix, tc.loggedOut},
				{"stopped", byState(management.TailscaleStopped, "", tc.program).Fix, tc.stopped},
				{"not an operator", needsOperator(tc.program).Fix, tc.noOperator},
			} {
				if c.got != c.want {
					t.Errorf("%s: fix %q; want %q", c.what, c.got, c.want)
				}
			}
		})
	}
}

func TestAHomebrewMacIsToldHowToStartItsDaemon(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Homebrew links its tailscale into Cellar; the fake copies the program on Windows, so that link cannot be made here")
	}
	onGOOS(t, "darwin")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cellar := filepath.Join(t.TempDir(), "Cellar", "tailscale", "1.104.5", "bin", "tailscale")
	if err := os.MkdirAll(filepath.Dir(cellar), 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, self, cellar)
	down := tailscaletest.State{StatusFail: &tailscaletest.Fail{Stderr: "failed to connect to local tailscaled; it doesn't appear to be running (sudo systemctl start tailscaled ?)"}}
	f := tailscaletest.NewAt(t, cellar, down)
	t.Setenv(tailscaletest.StateEnv, f.State)
	s, _ := status(t, newMethod(t, envWith(f.Program), "127.0.0.1:7589"))
	if s.State != management.TailscaleNotRunning || s.Problem == nil || s.Problem.Fix != "sudo brew services start tailscale" {
		t.Fatalf("state %q problem %+v; want not running with the fix %q", s.State, s.Problem, "sudo brew services start tailscale")
	}
	f.Set(tailscaletest.State{Status: &tailscaletest.Status{BackendState: "Stopped"}})
	s, _ = status(t, newMethod(t, envWith(f.Program), "127.0.0.1:7589"))
	if s.State != management.TailscaleStopped || s.Problem == nil || s.Problem.Fix != "sudo tailscale up" {
		t.Fatalf("state %q problem %+v; want stopped with the fix %q", s.State, s.Problem, "sudo tailscale up")
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}

const appRefusal = "The Tailscale CLI failed to start: Failed to save preferences."

func fakeAppAt(t *testing.T, st tailscaletest.State) *tailscaletest.Fake {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the fake copies the program on Windows, so it cannot sit inside Tailscale.app here")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(t.TempDir(), "Applications", "Tailscale.app", "Contents", "MacOS", "Tailscale")
	if err := os.MkdirAll(filepath.Dir(app), 0o755); err != nil {
		t.Fatal(err)
	}
	copyFile(t, self, app)
	f := tailscaletest.NewAt(t, app, st)
	t.Setenv(tailscaletest.StateEnv, f.State)
	return f
}

func withSystemExtensions(t *testing.T, list string) {
	t.Helper()
	was := systemExtensions
	systemExtensions = func() string { return list }
	t.Cleanup(func() { systemExtensions = was })
}

func TestAMacWhoseTailscaleExtensionIsOffIsToldToTurnItOn(t *testing.T) {
	onGOOS(t, "darwin")
	f := fakeAppAt(t, tailscaletest.State{StatusFail: &tailscaletest.Fail{Stdout: appRefusal}})
	s, _ := status(t, newMethod(t, envWith(f.Program), "127.0.0.1:7589"))
	if s.State != management.TailscaleNotRunning || s.Problem == nil || s.Problem.Code != management.TailscaleProblemNotRunning {
		t.Fatalf("state %q problem %+v; want not running", s.State, s.Problem)
	}
	for _, want := range []string{"network extension", appRefusal} {
		if !strings.Contains(s.Problem.Message, want) {
			t.Errorf("message %q lacks %q", s.Problem.Message, want)
		}
	}
	for _, want := range []string{"Login Items & Extensions", "Network Extensions", "Tailscale Network Extension", "VPN configuration", SystemExtensionPage} {
		if !strings.Contains(s.Problem.Fix, want) {
			t.Errorf("fix %q lacks %q", s.Problem.Fix, want)
		}
	}
}

func TestTheAppsRefusalOnStdoutMeansNothingOffAMac(t *testing.T) {
	onGOOS(t, "linux")
	f := fakeAppAt(t, tailscaletest.State{StatusFail: &tailscaletest.Fail{Stdout: appRefusal}})
	s, _ := status(t, newMethod(t, envWith(f.Program), "127.0.0.1:7589"))
	if s.Problem == nil || s.Problem.Code != management.TailscaleProblemFailed {
		t.Fatalf("problem %+v; want tailscale_failed", s.Problem)
	}
}

func settledAtEnd(t *testing.T, m *Method) *Method {
	t.Helper()
	t.Cleanup(func() {
		for {
			m.mu.Lock()
			idle := m.flight == nil
			m.mu.Unlock()
			if idle {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return m
}

func TestAMacWhoseTailscaleHangsOnAPromptIsToldWhichOne(t *testing.T) {
	onGOOS(t, "darwin")
	withReadLimit(t, 300*time.Millisecond)
	f := fakeAppAt(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true), HangMillis: 5000})
	t.Run("with the extension turned off", func(t *testing.T) {
		withSystemExtensions(t, "\t*\tW5364U7YZB\tio.tailscale.ipn.macsys.network-extension (1.106.6/101.106.6)\tTailscale Network Extension\t[activated disabled]\n")
		s, _ := status(t, settledAtEnd(t, newMethod(t, envWith(f.Program), "127.0.0.1:7589")))
		if s.Problem == nil || s.Problem.Code != management.TailscaleProblemNoAnswer {
			t.Fatalf("problem %+v; want no_answer", s.Problem)
		}
		if !strings.Contains(s.Problem.Message, "Would Like to Add VPN Configurations") || !strings.Contains(s.Problem.Fix, "Tailscale Network Extension") {
			t.Fatalf("problem %+v; want the prompt named and the extension to turn on", s.Problem)
		}
	})
	t.Run("with the extension on", func(t *testing.T) {
		withSystemExtensions(t, "\t*\tW5364U7YZB\tio.tailscale.ipn.macsys.network-extension (1.106.6/101.106.6)\tTailscale Network Extension\t[activated enabled]\n")
		s, _ := status(t, settledAtEnd(t, newMethod(t, envWith(f.Program), "127.0.0.1:7589")))
		if s.Problem == nil || s.Problem.Code != management.TailscaleProblemNoAnswer || strings.Contains(s.Problem.Message, "VPN") {
			t.Fatalf("problem %+v; want the plain no_answer", s.Problem)
		}
	})
}

func TestOnlyATailscaleNetworkExtensionThatIsOffCounts(t *testing.T) {
	const header = "1 extension(s)\n--- com.apple.system_extension.network_extension\nenabled\tactive\tteamID\tbundleID (version)\tname\t[state]\n"
	for _, tc := range []struct {
		name, list string
		want       bool
	}{
		{"the standalone app's, off", header + "\t*\tW5364U7YZB\tio.tailscale.ipn.macsys.network-extension (1.106.6/101.106.6)\tTailscale Network Extension\t[activated disabled]\n", true},
		{"the App Store app's, off", header + "\t*\tW5364U7YZB\tio.tailscale.ipn.macos.network-extension (1.90/1)\tTailscale Network Extension\t[activated disabled]\n", true},
		{"on", header + "*\t*\tW5364U7YZB\tio.tailscale.ipn.macsys.network-extension (1.106.6/101.106.6)\tTailscale Network Extension\t[activated enabled]\n", false},
		{"an old copy off beside a copy on", header + "\t*\tW5364U7YZB\tio.tailscale.ipn.macsys.network-extension (1.98.5/1)\tTailscale Network Extension\t[activated disabled]\n*\t*\tW5364U7YZB\tio.tailscale.ipn.macsys.network-extension (1.106.6/101.106.6)\tTailscale Network Extension\t[activated enabled]\n", false},
		{"another program's, off", header + "\t*\tABCDE12345\tcom.example.vpn.network-extension (1/1)\tExample\t[activated disabled]\n", false},
		{"none", "0 extension(s)\n", false},
		{"nothing", "", false},
	} {
		if got := extensionDisabled(tc.list); got != tc.want {
			t.Errorf("%s: %v; want %v", tc.name, got, tc.want)
		}
	}
}
