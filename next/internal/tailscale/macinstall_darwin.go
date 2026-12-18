//go:build darwin

package tailscale

import (
	"context"
	"encoding/xml"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/stdotwork/pluxy/next/internal/server"
)

var installedOnMac = macInstall{
	app:          "/Applications/Tailscale.app",
	daemonSocket: "/var/run/tailscaled.socket",
	bundleID:     plistBundleID,
	rootOwned:    socketOwnedByRoot,
}

func servedByRoot(ctx context.Context, program string) bool {
	return server.SeesBehindRootProxy() && installedOnMac.servedByRoot(ctx, program)
}

func plistBundleID(ctx context.Context, bundle string) string {
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-extract", "CFBundleIdentifier", "xml1", "-o", "-", filepath.Join(bundle, "Contents", "Info.plist")).Output()
	if err != nil {
		return ""
	}
	var plist struct {
		String string `xml:"string"`
	}
	if xml.Unmarshal(out, &plist) != nil {
		return ""
	}
	return plist.String
}

func socketOwnedByRoot(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode().Type() != fs.ModeSocket {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == 0
}
