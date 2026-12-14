//go:build unix

package main

import (
	"net"
	"syscall"
	"testing"
)

func TestHandingOverTheSocketKeepsItNonBlocking(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	f, fd, err := keepListener(ln)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rc, err := ln.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var flags uintptr
	if err := rc.Control(func(s uintptr) { flags, _, _ = syscall.Syscall(syscall.SYS_FCNTL, s, syscall.F_GETFL, 0) }); err != nil {
		t.Fatal(err)
	}
	if flags&syscall.O_NONBLOCK == 0 {
		t.Error("handing the socket over made the listener core still serves on blocking: a connection accepted just before the restart could be dropped")
	}
	fdFlags, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_GETFD, 0)
	if errno != 0 || fdFlags&syscall.FD_CLOEXEC != 0 {
		t.Errorf("descriptor %d closes on exec (flags %d, %v): the new program would not get it", fd, fdFlags, errno)
	}
}
