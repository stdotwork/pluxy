//go:build !unix

package tailscale

import "os/exec"

func cancelWholeGroup(*exec.Cmd) {}
