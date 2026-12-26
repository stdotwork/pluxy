//go:build windows

package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	enableProcessedInput        = 0x0001
	enableLineInput             = 0x0002
	enableEchoInput             = 0x0004
	enableVirtualTerminalInput  = 0x0200
	enableVirtualTerminalOutput = 0x0004
)

func setConsoleMode(h syscall.Handle, mode uint32) error {
	r, _, err := procSetConsoleMode.Call(uintptr(h), uintptr(mode))
	if r == 0 {
		return err
	}
	return nil
}

var (
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procSetConsoleMode    = kernel32.NewProc("SetConsoleMode")
	procConsoleBufferInfo = kernel32.NewProc("GetConsoleScreenBufferInfo")
)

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

func terminalSize(f *os.File) (width, height int) {
	var info struct {
		columns, rows            int16
		cursorX, cursorY         int16
		attributes               uint16
		left, top, right, bottom int16
		maxColumns, maxRows      int16
	}
	if r, _, _ := procConsoleBufferInfo.Call(f.Fd(), uintptr(unsafe.Pointer(&info))); r == 0 {
		return 0, 0
	}
	return int(info.right-info.left) + 1, int(info.bottom-info.top) + 1
}

func terminalTakesColour(f *os.File) bool {
	h := syscall.Handle(f.Fd())
	var mode uint32
	if syscall.GetConsoleMode(h, &mode) != nil {
		return false
	}
	return mode&enableVirtualTerminalOutput != 0 || setConsoleMode(h, mode|enableVirtualTerminalOutput) == nil
}

func terminalKeys(in, out *os.File) (func(), error) {
	h := syscall.Handle(in.Fd())
	var old uint32
	if err := syscall.GetConsoleMode(h, &old); err != nil {
		return nil, fmt.Errorf("reading the console's mode: %w", err)
	}
	if !terminalTakesColour(out) {
		return nil, fmt.Errorf("this console cannot draw a live view")
	}
	keys := old&^(enableProcessedInput|enableLineInput|enableEchoInput) | enableVirtualTerminalInput
	if err := setConsoleMode(h, keys); err != nil {
		return nil, fmt.Errorf("reading single keys from the console: %w", err)
	}
	return func() { _ = setConsoleMode(h, old) }, nil
}

func onResize(chan os.Signal) {}
