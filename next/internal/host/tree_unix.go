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

type childProcess struct {
	cmd  *exec.Cmd
	tree processTree
}

func startProcess(cmd *exec.Cmd) (*childProcess, error) {
	p := &childProcess{cmd: cmd}
	p.tree.prepare(cmd)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	_ = p.tree.attach(cmd)
	return p, nil
}

func (p *childProcess) pid() int {
	if p == nil || p.cmd == nil || p.cmd.Process == nil {
		return 0
	}
	return p.cmd.Process.Pid
}

func (p *childProcess) kill() {
	if p == nil {
		return
	}
	p.tree.kill()
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
}

func (p *childProcess) wait() error {
	err := p.cmd.Wait()
	p.tree.release()
	return err
}
