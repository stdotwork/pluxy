package tailscale

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

const (
	SystemExtensionPage = "https://tailscale.com/kb/1340/macos-sysext"
	extensionListLimit  = 2 * time.Second
)

var systemExtensions = func() string {
	ctx, cancel := context.WithTimeout(context.Background(), extensionListLimit)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "/usr/bin/systemextensionsctl", "list").Output()
	return string(out)
}

func extensionDisabled(list string) bool {
	disabled := false
	for line := range strings.Lines(list) {
		if !strings.Contains(line, "io.tailscale.ipn.") || !strings.Contains(line, "network-extension") {
			continue
		}
		switch {
		case strings.Contains(line, "[activated enabled]"):
			return false
		case strings.Contains(line, "[activated disabled]"):
			disabled = true
		}
	}
	return disabled
}
