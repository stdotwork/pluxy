package core

import "github.com/stdotwork/pluxy/next/internal/toolenv"

func (c *Core) toolEnv() toolenv.Env {
	if cfg := c.Config(); cfg != nil {
		return toolenv.New(cfg.Tools.Env)
	}
	return toolenv.New(nil)
}
