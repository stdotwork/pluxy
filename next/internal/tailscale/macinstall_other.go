//go:build !darwin

package tailscale

import (
	"context"

	"github.com/stdotwork/pluxy/next/internal/server"
)

func servedByRoot(context.Context, string) bool { return server.SeesBehindRootProxy() }
