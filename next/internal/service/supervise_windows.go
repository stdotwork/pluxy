//go:build windows

package service

import (
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"

	"github.com/stdotwork/pluxy/next/internal/host"
)

const (
	ctrlBreakEvent   = 1
	eventModifyState = 0x0002
	waitObject0      = 0
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGenerateConsoleCtrlEvent = kernel32.NewProc("GenerateConsoleCtrlEvent")
	procCreateEventW             = kernel32.NewProc("CreateEventW")
	procOpenEventW               = kernel32.NewProc("OpenEventW")
	procSetEvent                 = kernel32.NewProc("SetEvent")
)

type coreGroup struct{ tree host.ProcessTree }

func prepareGroup(cmd *exec.Cmd) *coreGroup {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
	return &coreGroup{}
}

func (g *coreGroup) attach(cmd *exec.Cmd) (func(), error) {
	if err := g.tree.Attach(cmd); err != nil {
		return nil, err
	}
	return g.tree.Release, nil
}

func (g *coreGroup) interrupt(cmd *exec.Cmd) bool {
	r, _, _ := procGenerateConsoleCtrlEvent.Call(ctrlBreakEvent, uintptr(cmd.Process.Pid))
	return r != 0
}

func (g *coreGroup) kill(cmd *exec.Cmd) {
	g.tree.Kill()
	_ = cmd.Process.Kill()
}

func stopEventName(pid int) string { return fmt.Sprintf(`Local\pluxy-service-%d`, pid) }

func stopRequests(pid int) (<-chan struct{}, func(), error) {
	name, err := syscall.UTF16PtrFromString(stopEventName(pid))
	if err != nil {
		return nil, nil, err
	}
	r, _, err := procCreateEventW.Call(0, 1, 0, uintptr(unsafe.Pointer(name)))
	if r == 0 {
		return nil, nil, fmt.Errorf("CreateEventW: %w", err)
	}
	event := syscall.Handle(r)
	asked, done, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		for {
			if w, _ := syscall.WaitForSingleObject(event, 250); w == waitObject0 {
				close(asked)
				return
			}
			select {
			case <-done:
				return
			default:
			}
		}
	}()
	return asked, func() {
		close(done)
		<-finished
		_ = syscall.CloseHandle(event)
	}, nil
}

func askToStop(pid int) bool {
	name, err := syscall.UTF16PtrFromString(stopEventName(pid))
	if err != nil {
		return false
	}
	r, _, _ := procOpenEventW.Call(eventModifyState, 0, uintptr(unsafe.Pointer(name)))
	if r == 0 {
		return false
	}
	event := syscall.Handle(r)
	defer syscall.CloseHandle(event)
	ok, _, _ := procSetEvent.Call(uintptr(event))
	return ok != 0
}

func endProcess(pid int) {
	p, err := syscall.OpenProcess(syscall.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer syscall.CloseHandle(p)
	_ = syscall.TerminateProcess(p, 1)
}
