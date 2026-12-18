package main

import (
	"net/http"
	"time"

	"github.com/stdotwork/pluxy/next/internal/server"
)

var (
	serverIdleTimeout = 2 * time.Minute
	bodyStall         = 30 * time.Second
)

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           server.WithBodyStall(handler, bodyStall),
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       serverIdleTimeout,
		ConnContext:       server.ConnContext,
	}
}
