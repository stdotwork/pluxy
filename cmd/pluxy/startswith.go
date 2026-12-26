package main

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/stdotwork/pluxy/internal/core"
	"github.com/stdotwork/pluxy/internal/server"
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
	if !known {
		return
	}
	var tell func(starts bool)
	var one sync.Mutex
	set := func(ctx context.Context, on bool) error {
		one.Lock()
		defer one.Unlock()
		if err := setStartsWithComputer(ctx, sd, config, getenv, on); err != nil {
			return err
		}
		tell(on)
		return nil
	}
	tell = func(starts bool) {
		command := ""
		if !starts {
			command = serviceCommand(runtime.GOOS, getenv, config)
		}
		c.SetStartsWithComputer(starts, command, set)
	}
	tell(starts)
}

func setStartsWithComputer(ctx context.Context, sd service.Manager, config string, getenv func(string) string, on bool) error {
	want := service.Unit{Config: config, Path: filepath.SplitList(getenv("PATH"))}
	if on {
		program, err := serviceProgram()
		if err != nil {
			return err
		}
		want.Program = program
		cfg, err := server.LoadConfig(config)
		if err != nil {
			return core.ScrubConfigError(config, err)
		}
		if err := needsFixedPort(config, cfg.Listen); err != nil {
			return err
		}
	}
	return sd.SetStarts(ctx, want, on)
}

func startsWithComputer(ctx context.Context, sd service.Manager, config string, runByAnother bool) (starts, known bool) {
	unit, found, err := sd.ReadUnit()
	switch {
	case err != nil:
		return false, false
	case found:
		if !service.SameConfig(unit.Config, config) {
			return false, false
		}
		st, err := sd.State(ctx)
		return err == nil && st.Enabled != "disabled", err == nil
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
