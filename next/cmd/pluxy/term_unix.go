//go:build linux || darwin || freebsd || netbsd || openbsd

package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func isTerminalFile(f *os.File) bool {
	var tio syscall.Termios
	_, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, f.Fd(), termiosGet, uintptr(unsafe.Pointer(&tio)), 0, 0, 0)
	return errno == 0
}

func terminalNoEcho(f *os.File) (func() error, error) {
	fd := f.Fd()
	var old syscall.Termios
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, termiosGet, uintptr(unsafe.Pointer(&old)), 0, 0, 0); errno != 0 {
		return nil, fmt.Errorf("reading the terminal's settings: %w", errno)
	}
	hidden := old
	hidden.Lflag &^= syscall.ECHO
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, termiosSet, uintptr(unsafe.Pointer(&hidden)), 0, 0, 0); errno != 0 {
		return nil, fmt.Errorf("turning off the terminal's echo: %w", errno)
	}
	return func() error {
		if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, termiosSet, uintptr(unsafe.Pointer(&old)), 0, 0, 0); errno != 0 {
			return fmt.Errorf("restoring the terminal's settings: %w", errno)
		}
		return nil
	}, nil
}
