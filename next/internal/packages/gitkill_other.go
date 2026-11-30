//go:build !unix

package packages

import "os/exec"

func cancelWholeTree(*exec.Cmd) {}
