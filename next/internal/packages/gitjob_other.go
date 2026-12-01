//go:build !windows

package packages

import (
	"context"
	"os/exec"
)

func joinKillTree(context.Context, *exec.Cmd) (func(), error) { return func() {}, nil }
