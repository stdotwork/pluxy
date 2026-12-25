//go:build linux

package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
)

const (
	walkPTYEnv    = "PLUXY_TEST_WALK_PTY_SCENARIO"
	walkPTYSecret = "PLUXY_TEST_WALK_PTY_SECRET"
)

func TestSetupWalkTerminal(t *testing.T) {
	if scenario := os.Getenv(walkPTYEnv); scenario != "" {
		walkPTYChild(t, scenario)
		return
	}
	t.Run("the answer after a sign-in is not taken by the sign-in", func(t *testing.T) {
		p := startWalkPTY(t, "walk")
		p.waitOutput("Install Claude? [Y/n/s, or numbers to change the ticks]: ")
		p.write(t, "\n")
		p.waitOutput("Sign in to Claude now? [Y/n/s]: ")
		p.write(t, "\n")
		p.waitOutput("API key: ")
		p.waitEcho(false)
		p.write(t, p.secret+"\n")
		p.waitEcho(true)
		p.waitOutput("Add another Claude account? [y/N]: ")
		p.write(t, "n\n")
		p.waitOutput("Connect Claude Code?")
		p.write(t, "\n")
		p.waitOutput("Send one short message through pluxy now, as Claude Code would, to see that it works? [Y/n]: ")
		p.write(t, "\n")
		p.waitExit(t, 0)
		p.wantSecretKept(t)
		p.wantChild(t, "code=0", "secret=answer", "accounts=1", "done=1", "connected=1")
	})
	t.Run("Ctrl-C stops the walk and puts nothing half done", func(t *testing.T) {
		p := startWalkPTY(t, "walk")
		p.waitOutput("Install Claude? [Y/n/s, or numbers to change the ticks]: ")
		p.signal(t, syscall.SIGINT)
		p.waitExit(t, exitInterrupted)
		p.wantChild(t, "code=130", "accounts=0", "done=0")
		if out := p.childOutput(); !strings.Contains(out, "setup stopped; run pluxy setup to carry on where it stopped") {
			t.Errorf("Ctrl-C said nothing about stopping: %q", out)
		}
	})
	t.Run("Ctrl-C while a secret is asked puts the echo back", func(t *testing.T) {
		p := startWalkPTY(t, "walk")
		p.waitOutput("Install Claude?")
		p.write(t, "\n")
		p.waitOutput("Sign in to Claude now?")
		p.write(t, "\n")
		p.waitOutput("API key: ")
		p.waitEcho(false)
		p.signal(t, syscall.SIGINT)
		p.waitExit(t, exitInterrupted)
		p.waitEcho(true)
		p.wantChild(t, "code=130", "accounts=0", "done=0")
	})
	t.Run("Ctrl-D at a prompt stops the walk", func(t *testing.T) {
		p := startWalkPTY(t, "walk")
		p.waitOutput("Install Claude? [Y/n/s, or numbers to change the ticks]: ")
		p.write(t, "\x04")
		p.waitExit(t, exitFailed)
		p.wantChild(t, "code=1", "accounts=0", "done=0")
		if out := p.childOutput(); !strings.Contains(out, "standard input ended, so setup stopped") {
			t.Errorf("Ctrl-D said nothing about stopping: %q", out)
		}
	})
}

func walkPTYChild(t *testing.T, scenario string) {
	f := freshWalk(t)
	f.methods = []any{map[string]any{"method": "api_key", "kind": "api_key", "label": "API key",
		"inputs": []any{map[string]any{"name": "api_key", "label": "API key", "secret": true}}}}
	stdoutIsTerminal = func(io.Writer) bool { return true }
	stderrIsTerminal = func(io.Writer) bool { return true }
	env := func(k string) string {
		return map[string]string{"PLUXY_URL": f.srv.URL, "PLUXY_MANAGEMENT_KEY": "k"}[k]
	}
	code := runCLIWithInput([]string{"setup"}, os.Stdin, os.Stdout, os.Stderr, env, true)
	secret := "other"
	for _, b := range f.sent("POST /accounts") {
		if in, ok := b["input"].(map[string]any); ok && in["api_key"] == os.Getenv(walkPTYSecret) {
			secret = "answer"
		}
	}
	fmt.Fprintf(os.Stderr, "%s code=%d secret=%s accounts=%d done=%d connected=%d\n", ptyMarker, code, secret,
		f.called("POST /accounts"), f.called("POST /setup/done"), f.called("POST /setup/clients/claude-code/connect"))
	os.Exit(code)
}

func startWalkPTY(t *testing.T, scenario string) *ptySession {
	t.Helper()
	master, slave, err := openPTY()
	if err != nil {
		t.Fatalf("a terminal: %v", err)
	}
	p := &ptySession{t: t, master: master, secret: ptyValue(t), echoed: &syncBuffer{}, child: &syncBuffer{}, done: make(chan error, 1)}
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p.cmd = exec.Command(os.Args[0], "-test.run=^TestSetupWalkTerminal$")
	p.cmd.Env = append(os.Environ(), walkPTYEnv+"="+scenario, walkPTYSecret+"="+p.secret)
	p.cmd.Stdin = slave
	p.cmd.Stdout, p.cmd.Stderr = write, write
	if err := p.cmd.Start(); err != nil {
		t.Fatalf("the command: %v", err)
	}
	write.Close()
	t.Cleanup(func() {
		if p.cmd.ProcessState == nil {
			_ = p.cmd.Process.Kill()
		}
		slave.Close()
		master.Close()
		read.Close()
	})
	pump := func(src *os.File, into *syncBuffer) {
		var buf [4096]byte
		for {
			n, err := src.Read(buf[:])
			if n > 0 {
				into.add(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}
	go pump(master, p.echoed)
	go pump(read, p.child)
	go func() { p.done <- p.cmd.Wait() }()
	return p
}
