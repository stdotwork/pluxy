//go:build windows

package packages

import (
	"context"
	"fmt"
	"os/exec"

	"github.com/stdotwork/pluxy/next/internal/host"
)

func cancelWholeTree(*exec.Cmd) {}

func joinKillTree(ctx context.Context, cmd *exec.Cmd) (func(), error) {
	tree := &host.ProcessTree{}
	if err := tree.Attach(cmd); err != nil {
		return nil, fmt.Errorf("putting git in a job object: %w", err)
	}
	stop := context.AfterFunc(ctx, tree.Kill)
	return func() {
		stop()
		tree.Release()
	}, nil
}
