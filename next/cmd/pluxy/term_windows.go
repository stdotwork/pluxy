//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
)

const enableEchoInput = 0x0004

// SetConsoleMode of kernel32.dll, which syscall does not wrap (it wraps GetConsoleMode only). A
// zero return is an error; the call's error is the one to report.
func setConsoleMode(h syscall.Handle, mode uint32) error {
	r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	if r == 0 {
		return err
	}
	return nil
}

var procSetConsoleMode = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")

func isTerminalFile(f *os.File) bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Handle(f.Fd()), &mode) == nil
}

func terminalNoEcho(f *os.File) (func() error, error) {
	h := syscall.Handle(f.Fd())
	var old uint32
	if err := syscall.GetConsoleMode(h, &old); err != nil {
		return nil, fmt.Errorf("reading the console's mode: %w", err)
	}
	if old&enableEchoInput == 0 {
		return func() error { return nil }, nil
	}
	if err := setConsoleMode(h, old&^enableEchoInput); err != nil {
		return nil, fmt.Errorf("turning off the console's echo: %w", err)
	}
	return func() error {
		if err := setConsoleMode(h, old); err != nil {
			return fmt.Errorf("restoring the console's mode: %w", err)
		}
		return nil
	}, nil
}
