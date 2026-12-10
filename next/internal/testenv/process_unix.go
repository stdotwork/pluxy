//go:build unix

package testenv

import (
	"errors"
	"syscall"
)

func ProcessExists(pid int) bool {
	return pid > 0 && !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

func KillProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGKILL)
}
