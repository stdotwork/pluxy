//go:build unix

package host

import (
	"os/exec"
	"sync"
	"syscall"
)

type processTree struct {
	mu   sync.Mutex
	pgid int
}

func (t *processTree) prepare(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func (t *processTree) attach(cmd *exec.Cmd) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pgid = cmd.Process.Pid
	return nil
}

func (t *processTree) kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pgid > 1 && t.pgid != syscall.Getpgrp() {
		_ = syscall.Kill(-t.pgid, syscall.SIGKILL)
	}
}

func (t *processTree) release() {
	t.kill()
	t.mu.Lock()
	defer t.mu.Unlock()
	t.pgid = 0
}
