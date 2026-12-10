//go:build unix

package host

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"

	"github.com/stdotwork/pluxy/next/protocol"
)

func init() {
	platformFakes["kill-own-group"] = killOwnGroup
}

func killOwnGroup() {
	t := processTree{pgid: syscall.Getpgrp()}
	t.kill()
	fmt.Print("survived")
}

func TestTreeKillSparesCoresOwnGroup(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(self)
	cmd.Env = []string{protocol.EnvExtensionID + "=hosttest/kill-own-group"}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	out, err := cmd.Output()
	if err != nil || string(out) != "survived" {
		t.Fatalf("a process whose tree records its own group killed itself: %v, output %q", err, out)
	}
}
