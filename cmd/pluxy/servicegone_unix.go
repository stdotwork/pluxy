//go:build unix

package main

import (
	"context"
	"io"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"
)

var brokenPipes = make(chan os.Signal, 1)

func stopWhenServiceGone(ctx context.Context, config string, logs io.Writer) (context.Context, context.CancelFunc) {
	parent := os.Getppid()
	if !startedByService(config, parent) {
		return ctx, func() {}
	}
	// A Go program that writes to a closed standard output or error is ended by SIGPIPE unless
	// it is notified of SIGPIPE: https://pkg.go.dev/os/signal#hdr-SIGPIPE
	signal.Notify(brokenPipes, syscall.SIGPIPE)
	ctx, cancel := context.WithCancel(ctx)
	go func() {
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for os.Getppid() == parent {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
		}
		log.SetOutput(logs)
		log.Printf("pluxy's background service (process %d), which started core, is gone; core stops", parent)
		cancel()
	}()
	return ctx, cancel
}
