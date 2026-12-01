package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type quotaUpdated struct {
	Account string          `json:"account"`
	Quota   *protocol.Quota `json:"quota"`
}

func main() {
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, "testlistener:", err)
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go serve(conn)
	}
}

func serve(conn net.Conn) {
	var call protocol.Call
	if protocol.ReadFrame(conn, &call) != nil {
		conn.Close()
		return
	}
	switch call.Op {
	case protocol.OpDescribe:
		_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult}, Info: &protocol.Info{
			ID: os.Getenv(protocol.EnvExtensionID), Version: "0.1.0", Protocol: protocol.Version, ProtocolMinor: protocol.HostMinor,
			Operations: []string{protocol.OpAttach}}})
		conn.Close()
	case protocol.OpAttach:
		_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeAttachReady})
		attached(conn)
	default:
		conn.Close()
	}
}

func attached(conn net.Conn) {
	frames := protocol.NewFrameReader(conn)
	calls := 0
	for {
		var f protocol.AttachFrame
		if err := frames.Read(&f); err != nil {
			os.Exit(1)
		}
		switch f.Type {
		case protocol.TypeEvent:
			if f.Event == nil || f.Event.Type != protocol.EventQuotaUpdated {
				continue
			}
			var q quotaUpdated
			if json.Unmarshal(f.Event.Data, &q) != nil || q.Quota == nil {
				continue
			}
			var used []string
			for _, l := range q.Quota.Limits {
				if l.UsedPercent != nil {
					used = append(used, fmt.Sprintf("%s %g%% used", l.ID, *l.UsedPercent))
				}
			}
			calls++
			params, _ := json.Marshal(protocol.Notify{Title: "Quota read for " + q.Account, Body: strings.Join(used, "\n"), Tone: protocol.ToneWarn, Account: q.Account})
			_ = protocol.WriteFrame(conn, protocol.AttachFrame{Type: protocol.TypeHost, ID: fmt.Sprintf("notify-%d", calls), Method: protocol.HostNotify, Params: params})
		case protocol.TypeHostResult:
			b, _ := json.Marshal(f)
			fmt.Fprintf(os.Stderr, "host.result %s\n", b)
		}
	}
}
