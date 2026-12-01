//go:build unix

package main

import (
	"net/http"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/management"
)

func TestASignalCancelsTheRunOnCoreAndExits130WithoutAMessage(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			for _, args := range [][]string{{"count"}, {"ext", "run", "acme/count", "count"}} {
				c := newCommandCore(t)
				started, closed := make(chan struct{}), make(chan struct{})
				c.run = func(w http.ResponseWriter, r *http.Request, _ management.CommandRunRequest) {
					emit(w, startLine("acme/count", "count"), outLine("1\n"))
					close(started)
					<-r.Context().Done()
					close(closed)
				}
				go func() {
					<-started
					time.Sleep(50 * time.Millisecond)
					syscall.Kill(syscall.Getpid(), sig)
				}()
				out, errOut, code := runExt(c, false, args...)
				if code != 130 || out != "1\n" || errOut != "" {
					t.Errorf("%v: exit %d, stdout %q, stderr %q, want 130 and no message", args, code, out, errOut)
				}
				select {
				case <-closed:
				case <-time.After(5 * time.Second):
					t.Errorf("%v: core's side of the request never closed", args)
				}
			}
		})
	}
}
