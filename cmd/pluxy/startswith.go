package main

import (
	"context"
	"runtime"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/service"
)

const startCheckWait = 10 * time.Second

func reportStartsWithComputer(ctx context.Context, c *core.Core, getenv func(string) string, config string) {
	sd, err := newService(getenv)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, startCheckWait)
	defer cancel()
	starts, known := startsWithComputer(ctx, sd, config, service.RunByAnotherManager(getenv))
	switch {
	case !known:
	case starts:
		c.SetStartsWithComputer(true, "")
	default:
		c.SetStartsWithComputer(false, serviceCommand(runtime.GOOS, getenv, config))
	}
}

func startsWithComputer(ctx context.Context, sd service.Manager, config string, runByAnother bool) (starts, known bool) {
	unit, found, err := sd.ReadUnit()
	switch {
	case err != nil:
		return false, false
	case found:
		same := service.SameConfig(unit.Config, config)
		return same, same
	case runByAnother:
		return false, false
	}
	return false, sd.Check(ctx) == nil
}

func serviceCommand(goos string, getenv func(string) string, config string) string {
	flag := " --config " + quoteArg(config)
	inNewTerminal := func(name string) string {
		if strings.HasPrefix(name, "PLUXY_") {
			return ""
		}
		return getenv(name)
	}
	if usual, _, err := defaultConfig(inNewTerminal); err == nil && service.SameConfig(absPath(usual), config) {
		flag = ""
	}
	then := " && "
	if goos == "windows" {
		then = "; "
	}
	return "pluxy stop" + flag + then + "pluxy service install" + flag
}

func (x *invocation) sayStartsWithComputer(command string) {
	if command == "" {
		return
	}
	computer, run := "this computer", "run"
	if x.urlGiven {
		computer, run = "the computer it runs on", "run there"
	}
	x.printf("pluxy will not start by itself after %s restarts. To change that, %s: %s\n", computer, run, x.cell(command))
}
