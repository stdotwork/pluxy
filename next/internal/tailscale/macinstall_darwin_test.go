//go:build darwin

package tailscale

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stdotwork/pluxy/next/internal/network"
	"github.com/stdotwork/pluxy/next/internal/tailscale/tailscaletest"
	"github.com/stdotwork/pluxy/next/management"
)

func writeInfoPlist(t *testing.T, bundle, id string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(bundle, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleExecutable</key>
	<string>Tailscale</string>
	<key>CFBundleIdentifier</key>
	<string>` + id + `</string>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPlistBundleIDReadsTheBundlesInfoPlist(t *testing.T) {
	bundle := filepath.Join(t.TempDir(), "Tailscale.app")
	writeInfoPlist(t, bundle, standaloneBundleID)
	if got := plistBundleID(context.Background(), bundle); got != standaloneBundleID {
		t.Errorf("bundle id %q, want %q", got, standaloneBundleID)
	}
	if got := plistBundleID(context.Background(), filepath.Join(t.TempDir(), "Missing.app")); got != "" {
		t.Errorf("a missing bundle: id %q, want none", got)
	}
	const calculator = "/System/Applications/Calculator.app"
	if _, err := os.Stat(calculator); err != nil {
		t.Skipf("no %s: %v", calculator, err)
	}
	if got := plistBundleID(context.Background(), calculator); got != "com.apple.calculator" {
		t.Errorf("Calculator's bundle id %q, want com.apple.calculator", got)
	}
}

func TestSocketOwnedByRoot(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "sock")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	mine := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", mine)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if socketOwnedByRoot(mine) {
		t.Error("this user's socket counts as root's")
	}
	if socketOwnedByRoot("/") {
		t.Error("a folder counts as a socket")
	}
	const mDNSResponder = "/var/run/mDNSResponder"
	if _, err := os.Lstat(mDNSResponder); err != nil {
		t.Skipf("no %s: %v", mDNSResponder, err)
	}
	if !socketOwnedByRoot(mDNSResponder) {
		t.Errorf("%s, root's socket, does not count as root's", mDNSResponder)
	}
}

func TestAShareOnMacSaysWhereDevicesShowBehindTheMacAppStoreApp(t *testing.T) {
	for _, c := range []struct {
		name, id string
		note     bool
	}{
		{"Mac App Store app", "io.tailscale.ipn.macos", true},
		{"Standalone app", standaloneBundleID, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := newShareLab(t, tailscaletest.State{Status: tailscaletest.Running("home", "tail.example", true)})
			bundle := filepath.Join(t.TempDir(), "Tailscale.app")
			writeInfoPlist(t, bundle, c.id)
			program := filepath.Join(bundle, "Contents", "MacOS", "Tailscale")
			if err := os.Symlink(l.fake.Program, program); err != nil {
				t.Fatal(err)
			}
			l.fake.Program = program
			l.m = l.method()
			if _, err := l.share(); err != nil {
				t.Fatal(err)
			}
			notes := network.StatusOf(context.Background(), l.m).Notes
			if got := slices.ContainsFunc(notes, func(p management.NetworkProblem) bool {
				return p.Code == management.TailscaleProblemDevicesAtLoopback
			}); got != c.note {
				t.Errorf("devices_at_loopback note %v, want %v: %+v", got, c.note, notes)
			}
		})
	}
}
