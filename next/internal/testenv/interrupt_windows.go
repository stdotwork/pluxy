//go:build windows

package testenv

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

var generateConsoleCtrlEvent = syscall.NewLazyDLL("kernel32.dll").NewProc("GenerateConsoleCtrlEvent")

func Interruptible(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// Interrupt asks p to stop as Ctrl+C in its terminal would: os.Interrupt on Unix, and on Windows
// Ctrl+Break to the process group Interruptible gave it, which shares the test's console
// (https://learn.microsoft.com/en-us/windows/console/generateconsolectrlevent).
func Interrupt(p *os.Process) error {
	if r, _, err := generateConsoleCtrlEvent.Call(syscall.CTRL_BREAK_EVENT, uintptr(p.Pid)); r == 0 {
		return fmt.Errorf("GenerateConsoleCtrlEvent: %w", err)
	}
	return nil
}
