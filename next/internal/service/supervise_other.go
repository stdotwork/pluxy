//go:build !unix && !windows

package service

import "os/exec"

type coreGroup struct{}

func prepareGroup(*exec.Cmd) *coreGroup { return &coreGroup{} }

func (*coreGroup) attach(*exec.Cmd) (func(), error) { return func() {}, nil }

func (*coreGroup) interrupt(*exec.Cmd) bool { return false }

func (*coreGroup) kill(cmd *exec.Cmd) { _ = cmd.Process.Kill() }

func stopRequests(int) (<-chan struct{}, func(), error) { return nil, func() {}, nil }
