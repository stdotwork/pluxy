//go:build !windows

package testenv

import (
	"os"
	"os/exec"
)

func Interruptible(*exec.Cmd) {}

func Interrupt(p *os.Process) error { return p.Signal(os.Interrupt) }
