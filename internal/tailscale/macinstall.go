package tailscale

import (
	"context"
	"path/filepath"
	"strings"
)

const standaloneBundleID = "io.tailscale.ipn.macsys"

type macInstall struct {
	app          string
	daemonSocket string
	bundleID     func(ctx context.Context, bundle string) string
	rootOwned    func(path string) bool
}

func (i macInstall) servedByRoot(ctx context.Context, program string) bool {
	if bundle, ok := appBundleOf(program); ok {
		return i.bundleID(ctx, bundle) == standaloneBundleID
	}
	if resolved, err := filepath.EvalSymlinks(program); err == nil {
		if bundle, ok := appBundleOf(resolved); ok {
			return i.bundleID(ctx, bundle) == standaloneBundleID
		}
	}
	if id := i.bundleID(ctx, i.app); id != "" {
		return id == standaloneBundleID
	}
	return i.rootOwned(i.daemonSocket)
}

func appBundleOf(program string) (string, bool) {
	bundle, ok := strings.CutSuffix(filepath.ToSlash(filepath.Clean(program)), ".app/Contents/MacOS/Tailscale")
	return filepath.FromSlash(bundle + ".app"), ok
}
