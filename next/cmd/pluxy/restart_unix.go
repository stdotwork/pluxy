//go:build unix

package main

import (
	"errors"
	"net"
	"os"
	"runtime"
	"syscall"
)

func keepListener(ln net.Listener) (*os.File, error) {
	tl, ok := ln.(*net.TCPListener)
	if !ok {
		return nil, errors.New("not a TCP listener")
	}
	f, err := tl.File()
	if err != nil {
		return nil, err
	}
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, f.Fd(), syscall.F_SETFD, 0); errno != 0 {
		f.Close()
		return nil, errno
	}
	return f, nil
}

func (p *restartPlan) exec() error {
	err := syscall.Exec(p.program, p.args, os.Environ())
	runtime.KeepAlive(p.keep)
	return err
}
