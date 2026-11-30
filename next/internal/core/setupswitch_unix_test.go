//go:build !windows

package core

import (
	"context"
	"errors"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func needProgram(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Skipf("%s is missing", path)
	}
}

func holdAddress(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	return ln.Addr().String()
}

func TestStartProcessReportsAProgramThatStopsAgain(t *testing.T) {
	needProgram(t, "/bin/false")
	addr := holdAddress(t)
	err := systemCPA{}.start(context.Background(), cpaStart{Exe: "/bin/false", Cwd: t.TempDir()}, t.TempDir(), addr)
	if err == nil || !strings.Contains(err.Error(), "stopped again") {
		t.Errorf("error %v, want one saying it stopped again", err)
	}
}

func TestStartProcessAcceptsAProgramThatStaysUp(t *testing.T) {
	needProgram(t, "/bin/sleep")
	addr := holdAddress(t)
	began := time.Now()
	err := systemCPA{}.start(context.Background(), cpaStart{Exe: "/bin/sleep", Args: []string{"5"}, Cwd: t.TempDir()}, t.TempDir(), addr)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if took := time.Since(began); took < cpaStartSettle/2 || took > 5*time.Second {
		t.Errorf("start took %s, want about %s", took, cpaStartSettle)
	}
}

func TestStartProcessGivesUpWhenTheContextEndsBeforeAnythingAnswers(t *testing.T) {
	needProgram(t, "/bin/sleep")
	addr := freeLoopbackAddr(t)
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	err := systemCPA{}.start(ctx, cpaStart{Exe: "/bin/sleep", Args: []string{"5"}, Cwd: t.TempDir()}, t.TempDir(), addr)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("error %v, want the context's", err)
	}
}
