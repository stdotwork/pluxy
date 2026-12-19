//go:build linux

package main

import (
	"os"
	"testing"
)

func TestIsInteractivePTY(t *testing.T) {
	master, slave, err := openPTY()
	if err != nil {
		t.Fatalf("openPTY: %v", err)
	}
	defer master.Close()
	defer slave.Close()

	if !isInteractive(slave) {
		t.Errorf("isInteractive(pty slave) = false, want true")
	}
	if !stdoutIsTerminal(slave) {
		t.Errorf("stdoutIsTerminal(pty slave) = false, want true")
	}
}

func TestTerminalNoEchoReportsFailure(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()
	if restore, err := terminalNoEcho(devNull); err == nil || restore != nil {
		t.Errorf("terminalNoEcho(%s) = %v, %v, want an error and no restore", os.DevNull, restore != nil, err)
	}

	master, slave, err := openPTY()
	if err != nil {
		t.Fatalf("openPTY: %v", err)
	}
	defer slave.Close()
	restore, err := terminalNoEcho(slave)
	if err != nil {
		t.Fatalf("terminalNoEcho(pty slave): %v", err)
	}
	if ptyEcho(t, slave) {
		t.Errorf("echo is still on after terminalNoEcho")
	}
	if err := restore(); err != nil {
		t.Errorf("restore: %v", err)
	}
	if !ptyEcho(t, slave) {
		t.Errorf("echo is off after restore")
	}
	restore, err = terminalNoEcho(slave)
	if err != nil {
		t.Fatal(err)
	}
	master.Close()
	if err := restore(); err == nil {
		t.Errorf("restore after the terminal's other end closed = nil, want an error")
	}
}
