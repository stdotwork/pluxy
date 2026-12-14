//go:build !unix

package main

import (
	"errors"
	"net"
	"os"
)

func keepListener(net.Listener) (*os.File, int, error) {
	return nil, -1, errors.New("this system cannot hand a socket to the program it starts")
}

func (p *restartPlan) exec() error {
	return errors.New("this system cannot start the new version in place of the running one")
}
