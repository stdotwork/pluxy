package tailscale

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

const appStoreBundleID = "io.tailscale.ipn.macos"

func appAt(t *testing.T, dir string) string {
	t.Helper()
	program := filepath.Join(dir, "Tailscale.app", "Contents", "MacOS", "Tailscale")
	if err := os.MkdirAll(filepath.Dir(program), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(program, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	return program
}

func TestMacInstallServedByRootOnlyForStandaloneOrRootsDaemon(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	standalone := appAt(t, filepath.Join(dir, "standalone"))
	appStore := appAt(t, filepath.Join(dir, "appstore"))
	ids := map[string]string{
		filepath.Join(dir, "standalone", "Tailscale.app"): standaloneBundleID,
		filepath.Join(dir, "appstore", "Tailscale.app"):   appStoreBundleID,
	}
	link := func(name, to string) string {
		p := filepath.Join(dir, name)
		if err := os.Symlink(to, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	cli := filepath.Join(dir, "tailscale")
	if err := os.WriteFile(cli, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	const rootSocket, userSocket = "/run/root.sock", "/run/user.sock"
	for _, c := range []struct {
		name, program, app, socket string
		want                       bool
	}{
		{"the Standalone app", standalone, "", "", true},
		{"the Mac App Store app", appStore, "", rootSocket, false},
		{"an app whose bundle id cannot be read", appAt(t, filepath.Join(dir, "unread")), "", rootSocket, false},
		{"a link to the Standalone app", link("standalone-cli", standalone), "", "", true},
		{"a link to the Mac App Store app", link("appstore-cli", appStore), "", rootSocket, false},
		{"a separate CLI beside the Standalone app", cli, filepath.Dir(filepath.Dir(filepath.Dir(standalone))), "", true},
		{"a separate CLI beside the Mac App Store app", cli, filepath.Dir(filepath.Dir(filepath.Dir(appStore))), rootSocket, false},
		{"a separate CLI and root's tailscaled", cli, filepath.Join(dir, "none.app"), rootSocket, true},
		{"a separate CLI and another user's tailscaled", cli, filepath.Join(dir, "none.app"), userSocket, false},
	} {
		i := macInstall{
			app:          c.app,
			daemonSocket: c.socket,
			bundleID:     func(_ context.Context, bundle string) string { return ids[bundle] },
			rootOwned:    func(path string) bool { return path == rootSocket },
		}
		if got := i.servedByRoot(context.Background(), c.program); got != c.want {
			t.Errorf("%s: served by root %v, want %v", c.name, got, c.want)
		}
	}
}
