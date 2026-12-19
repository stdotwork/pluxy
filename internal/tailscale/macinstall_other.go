//go:build !darwin

package tailscale

import (
	"context"

	"github.com/stdotwork/pluxy/internal/server"
)

func servedByRoot(context.Context, string) bool { return server.SeesBehindRootProxy() }
