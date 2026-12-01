//go:build windows

package core

import (
	"context"
	"errors"

	"github.com/stdotwork/pluxy/next/internal/cpa"
)

var errSwitchUnsupported = errors.New("pluxy stops and starts CLIProxyAPI on Linux only; stop it yourself, then switch again")

type systemCPA struct{}

func (systemCPA) stop(context.Context, cpa.Env, *cpa.Runner) (cpaStart, error) {
	return cpaStart{}, errSwitchUnsupported
}

func (systemCPA) enabled(context.Context, string) bool { return false }

func (systemCPA) start(context.Context, cpaStart, string, string) error { return errSwitchUnsupported }

func (c *Core) runsAsService() bool { return false }
