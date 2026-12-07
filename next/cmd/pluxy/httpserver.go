package main

import (
	"net/http"
	"time"
)

var serverIdleTimeout = 2 * time.Minute

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 30 * time.Second,
		IdleTimeout:       serverIdleTimeout,
	}
}
