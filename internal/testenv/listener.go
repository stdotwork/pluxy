package testenv

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/internal/private"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

func ServeListener(minor int, ops []string) {
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		syscall.Exit(0)
	}()
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &protocol.Info{
					ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor, Operations: ops}})
				conn.Close()
			case protocol.OpAttach:
				_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady})
				listenConn(conn)
			}
		}()
	}
}

func listenConn(conn net.Conn) {
	if b, err := private.ReadFile("calls.json"); err == nil {
		var calls []protocol.AttachFrame
		_ = json.Unmarshal(b, &calls)
		for _, f := range calls {
			_ = protocol.WriteFrame(conn, f)
		}
	}
	if _, err := os.Stat("stall"); err == nil {
		for {
			if _, err := os.Stat("go"); err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	lf, err := os.OpenFile("frames.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	defer lf.Close()
	frames := protocol.NewFrameReader(conn)
	for {
		var f protocol.AttachFrame
		if frames.Read(&f) != nil {
			fmt.Fprintln(lf, "closed")
			return
		}
		b, _ := json.Marshal(f)
		fmt.Fprintf(lf, "%s\n", b)
	}
}

func ListenerFrames(t *testing.T, dir string) []protocol.AttachFrame {
	t.Helper()
	b, _ := private.ReadFile(filepath.Join(dir, "frames.log"))
	var out []protocol.AttachFrame
	for line := range strings.SplitSeq(string(b[:bytes.LastIndexByte(b, '\n')+1]), "\n") {
		if line == "" || line == "closed" {
			continue
		}
		var f protocol.AttachFrame
		if err := json.Unmarshal([]byte(line), &f); err != nil {
			t.Fatalf("frames.log line %q: %v", line, err)
		}
		out = append(out, f)
	}
	return out
}
