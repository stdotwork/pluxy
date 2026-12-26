//go:build linux || darwin || freebsd || netbsd || openbsd

package main

import (
	"fmt"
	"os"
	"os/signal"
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

func terminalSize(f *os.File) (width, height int) {
	var size struct{ rows, cols, x, y uint16 }
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGWINSZ, uintptr(unsafe.Pointer(&size))); errno != 0 {
		return 0, 0
	}
	return int(size.cols), int(size.rows)
}

func terminalTakesColour(*os.File) bool { return true }

func terminalKeys(in, _ *os.File) (func(), error) {
	fd := in.Fd()
	var old syscall.Termios
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, termiosGet, uintptr(unsafe.Pointer(&old)), 0, 0, 0); errno != 0 {
		return nil, fmt.Errorf("reading the terminal's settings: %w", errno)
	}
	keys := old
	keys.Lflag &^= syscall.ECHO | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	keys.Iflag &^= syscall.IXON | syscall.ICRNL
	keys.Cc[syscall.VMIN], keys.Cc[syscall.VTIME] = 1, 0
	if _, _, errno := syscall.Syscall6(syscall.SYS_IOCTL, fd, termiosSet, uintptr(unsafe.Pointer(&keys)), 0, 0, 0); errno != 0 {
		return nil, fmt.Errorf("reading single keys from the terminal: %w", errno)
	}
	return func() {
		_, _, _ = syscall.Syscall6(syscall.SYS_IOCTL, fd, termiosSet, uintptr(unsafe.Pointer(&old)), 0, 0, 0)
	}, nil
}

func onResize(c chan os.Signal) { signal.Notify(c, syscall.SIGWINCH) }
