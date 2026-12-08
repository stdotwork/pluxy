//go:build windows

package service

import "unsafe"

var procGetConsoleProcessList = kernel32.NewProc("GetConsoleProcessList")

func stoppedLine() string {
	var pids [4]uint32
	if n, _, _ := procGetConsoleProcessList.Call(uintptr(unsafe.Pointer(&pids[0])), uintptr(len(pids))); n == 0 {
		return "pluxy service: core could not be asked to stop; ending it\n"
	}
	return "fake core shutting down\n"
}
