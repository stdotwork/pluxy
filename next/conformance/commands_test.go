package conformance

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/host"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const fakeCommands = `[{"name":"hello","summary":"Says hello."},{"name":"bye","summary":"Says bye."}]`

func serveFakeCommands() {
	flaw := os.Getenv("PLUXY_CONFORMANCE_COMMAND_FLAW")
	if flaw == "" || flaw == "no-names" {
		say := func(text string) sdk.CommandHandler {
			return func(_ context.Context, c *sdk.Command) error {
				_, err := fmt.Fprintln(c.Stdout, text)
				return err
			}
		}
		ext := sdk.Extension{ID: "test/commands", Version: "0.1.0", Commands: map[string]sdk.CommandHandler{"hello": say("hello"), "bye": say("bye")}}
		if err := sdk.Serve(ext); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	info := &protocol.Info{ID: "test/commands", Version: "0.1.0", Protocol: protocol.Version, ProtocolMinor: protocol.Minor,
		Operations: []string{protocol.OpGenerate, protocol.OpCommand}, Commands: []string{"hello", "bye"}}
	for {
		conn, err := ln.Accept()
		if err != nil {
			os.Exit(0)
		}
		var call protocol.Call
		if protocol.ReadFrame(conn, &call) != nil {
			conn.Close()
			continue
		}
		switch call.Op {
		case protocol.OpDescribe:
			_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: info})
			conn.Close()
		case protocol.OpCommand:
			switch flaw {
			case "exit-zero":
				_ = protocol.WriteFrame(conn, protocol.CommandFrame{Type: protocol.TypeCommandExit})
				conn.Close()
			case "hang":
				select {}
			case "silent":
				_, _ = io.Copy(io.Discard, conn)
				conn.Close()
			case "drops-describe":
				conn.Close()
				_ = ln.Close()
				os.Exit(0)
			}
		}
	}
}

func fakeCommandsManifest(t *testing.T, flaw string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script := fmt.Sprintf("#!/bin/sh\nexport PLUXY_CONFORMANCE_TEST_MODE=commands PLUXY_CONFORMANCE_COMMAND_FLAW=%q\nexec %q\n", flaw, self)
	if err := os.WriteFile(filepath.Join(dir, "ext.sh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := fmt.Sprintf(`{"manifest_version":2,"id":"test/commands","version":"0.1.0","title":"Fake commands","summary":"Commands for the conformance kit's tests.",
		"protocol":[0],"programs":{%q:"ext.sh"},"contributes":{"commands":%s}}`, runtime.GOOS+"/"+runtime.GOARCH, fakeCommands)
	mpath := filepath.Join(dir, host.ManifestFile)
	if err := os.WriteFile(mpath, []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	return mpath
}

func startFakeCommands(t *testing.T, flaw string) (*kit, *host.Extension) {
	t.Helper()
	manifest := fakeCommandsManifest(t, flaw)
	m, err := host.LoadManifest(manifest)
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{manifest: m, target: Target{Manifest: manifest}}
	return k, k.start(t)
}

func TestCommandsCheckPassesAProgramThatFollowsTheProtocol(t *testing.T) {
	k, ext := startFakeCommands(t, "")
	if err := checkUnknownCommand(ext, 5*time.Second); err != nil {
		t.Errorf("unknown: %v", err)
	}
	if err := checkCommandCancel(ext, 5*time.Second); err != nil {
		t.Errorf("cancel: %v", err)
	}
	t.Run("commands", k.commands)
}

func TestCommandsCheckSkipsAPackageWithoutCommands(t *testing.T) {
	m, err := host.LoadManifest(filepath.Join("testdata", "quiet", host.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	k := &kit{manifest: m}
	t.Run("commands", k.commands)
}

func TestCommandsCheckFailsAnUnknownNameThatRunsAndExitsZero(t *testing.T) {
	_, ext := startFakeCommands(t, "exit-zero")
	err := checkUnknownCommand(ext, 2*time.Second)
	if err == nil || !strings.Contains(err.Error(), "exited 0") {
		t.Fatalf("the check = %v, want an error saying the unknown command exited 0", err)
	}
}

func TestCommandsCheckFailsAProgramThatDoesNotAnswerAnUnknownName(t *testing.T) {
	_, ext := startFakeCommands(t, "silent")
	began := time.Now()
	err := checkUnknownCommand(ext, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Fatalf("the check = %v, want an error saying the program did not answer", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the check took %s, want about its limit", took)
	}
}

func TestCommandsCheckFailsAProgramThatHangsAfterACancelledRun(t *testing.T) {
	_, ext := startFakeCommands(t, "hang")
	err := checkCommandCancel(ext, 300*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "does not answer describe") {
		t.Fatalf("the check = %v, want an error saying describe is not answered", err)
	}
}

func TestCommandsCheckFailsAProgramThatDiesOnACancelledRun(t *testing.T) {
	_, ext := startFakeCommands(t, "drops-describe")
	err := checkCommandCancel(ext, 2*time.Second)
	if err == nil {
		t.Fatal("the check passed a program that exits when a run is cancelled")
	}
}
