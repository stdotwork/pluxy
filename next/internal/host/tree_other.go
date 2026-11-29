//go:build !unix && !windows

package host

import "os/exec"

type processTree struct{}

func (t *processTree) prepare(*exec.Cmd) {}

func (t *processTree) attach(*exec.Cmd) error { return nil }

func (t *processTree) kill() {}

func (t *processTree) release() {}
