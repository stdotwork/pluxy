//go:build unix

package main

import (
	"errors"
	"net"
	"os"
	"runtime"
	"syscall"
)

func keepListener(ln net.Listener) (*os.File, int, error) {
	tl, ok := ln.(*net.TCPListener)
	if !ok {
		return nil, -1, errors.New("not a TCP listener")
	}
	f, err := tl.File()
	if err != nil {
		return nil, -1, err
	}
	rc, err := f.SyscallConn()
	if err != nil {
		f.Close()
		return nil, -1, err
	}
	fd := -1
	var errno syscall.Errno
	if err := rc.Control(func(s uintptr) {
		fd = int(s)
		_, _, errno = syscall.Syscall(syscall.SYS_FCNTL, s, syscall.F_SETFD, 0)
	}); err != nil {
		f.Close()
		return nil, -1, err
	}
	if errno != 0 {
		f.Close()
		return nil, -1, errno
	}
	return f, fd, nil
}

func (p *restartPlan) exec() error {
	err := syscall.Exec(p.program, p.args, os.Environ())
	runtime.KeepAlive(p.keep)
	return err
}

func relaunch(program, _ string) error {
	return syscall.Exec(program, os.Args, os.Environ())
}
