//go:build !unix && !windows

package packages

import "os/exec"

func cancelWholeTree(*exec.Cmd) {}
