//go:build windows

package core

import (
	"os"
	"os/exec"
	"strconv"

	"github.com/stdotwork/pluxy/next/internal/private"
)

// Windows opens no FIFO in a folder to wait on.
func openClientFile(path string) (*os.File, error) {
	return private.Open(path)
}

func configureProbeCmd(cmd *exec.Cmd) {
	// Process.Kill would end the probe alone and leave a child it started running.
	cmd.Cancel = func() error {
		if err := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run(); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
}
