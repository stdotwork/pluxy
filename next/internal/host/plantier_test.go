//go:build unix

package host

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func planTierFake(minor int) {
	socket := os.Getenv(protocol.EnvSocket)
	ln, err := net.Listen("unix", socket)
	if err != nil {
		os.Exit(1)
	}
	fmt.Print(protocol.HandshakeLine(protocol.Version, socket))
	exitWhenStdinCloses()
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			var call protocol.Call
			if protocol.ReadFrame(conn, &call) != nil {
				return
			}
			switch call.Op {
			case protocol.OpDescribe:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeDescribeResult},
					Info: &protocol.Info{ID: os.Getenv(protocol.EnvExtensionID), Version: "0.0.0", Protocol: protocol.Version, ProtocolMinor: minor,
						Operations: []string{protocol.OpGenerate, protocol.OpQuota}}})
			case protocol.OpQuota:
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeQuotaResult},
					Quota: &protocol.Quota{Plan: "max", PlanTier: call.Account.ID, Limits: []protocol.QuotaLimit{}}})
			}
		}()
	}
}

func TestQuotaPlanTier(t *testing.T) {
	for _, tc := range []struct {
		mode, sent, want string
	}{
		{"plan-tier-37", "200", "200"},
		{"plan-tier-37", "api", "api"},
		{"plan-tier-37", "free", "free"},
		{"plan-tier-37", "20", "20"},
		{"plan-tier-37", "15", "15"},
		{"plan-tier-37", "8", "8"},
		{"plan-tier-37", "5", "5"},
		{"plan-tier-37", "25", ""},
		{"plan-tier-37", "300", ""},
		{"plan-tier-37", "Max", ""},
		{"plan-tier-37", "", ""},
		{"plan-tier-36", "200", ""},
	} {
		t.Run(tc.mode+"/"+tc.sent, func(t *testing.T) {
			ext, err := Start(filepath.Join(fakePackage(t, tc.mode), ManifestFile), Options{Log: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			defer ext.Stop()
			q, le := ext.Quota(context.Background(), protocol.Account{ID: tc.sent})
			if le != nil {
				t.Fatal(le)
			}
			if q.PlanTier != tc.want || q.Plan != "max" {
				t.Errorf("quota = %+v, want plan_tier %q", q, tc.want)
			}
		})
	}
}
