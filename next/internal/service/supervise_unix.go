//go:build unix

package service

import (
	"os/exec"
	"syscall"
)

type coreGroup struct{}

func prepareGroup(cmd *exec.Cmd) *coreGroup {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return &coreGroup{}
}

func (*coreGroup) attach(*exec.Cmd) (func(), error) { return func() {}, nil }

func (*coreGroup) interrupt(cmd *exec.Cmd) bool {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) == nil
}

func (*coreGroup) kill(cmd *exec.Cmd) { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

func stopRequests(int) (<-chan struct{}, func(), error) { return nil, func() {}, nil }
