//go:build !unix

package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
)

func keepListener(net.Listener) (*os.File, int, error) {
	return nil, -1, errors.New("this system cannot hand a socket to the program it starts")
}

func (p *restartPlan) exec() error {
	return errors.New("this system cannot start the new version in place of the running one")
}

func relaunch(program, config string) error {
	if startedByService(config, os.Getppid()) {
		return errors.New("pluxy's background service starts the earlier version")
	}
	signal.Ignore(os.Interrupt)
	cmd := exec.Command(program, os.Args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the earlier version stopped: %w", err)
	}
	return nil
}
