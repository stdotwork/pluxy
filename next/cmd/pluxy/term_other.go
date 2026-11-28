//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd && !windows

package main

import "os"

func isTerminalFile(f *os.File) bool {
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func terminalNoEcho(*os.File) func() { return nil }
