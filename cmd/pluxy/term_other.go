//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !windows

package main

import (
	"errors"
	"os"
)

func isTerminalFile(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func terminalNoEcho(*os.File) (func() error, error) {
	return nil, errors.New("this platform has no way to turn echo off")
}

func terminalSize(*os.File) (width, height int) { return 0, 0 }

func terminalTakesColour(*os.File) bool { return true }

func terminalKeys(_, _ *os.File) (func(), error) {
	return nil, errors.New("this platform has no way to read single keys")
}

func onResize(chan os.Signal) {}
