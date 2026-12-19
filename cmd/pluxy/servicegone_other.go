//go:build !unix

package main

import (
	"context"
	"io"
)

func stopWhenServiceGone(ctx context.Context, _ string, _ io.Writer) (context.Context, context.CancelFunc) {
	return ctx, func() {}
}
