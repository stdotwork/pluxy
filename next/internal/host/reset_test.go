//go:build unix

package host

import (
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const resetSecret = "reset-test-access-token-9f2c"

func resetFake(minor int, variant string) {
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
						Operations: []string{protocol.OpGenerate, protocol.OpQuota, protocol.OpUseReset}}})
			case protocol.OpQuota:
				resets := []protocol.QuotaReset{{ID: "r1", Label: "Full reset " + resetSecret, Left: 2, ExpiresAt: 100, Usable: true, Reason: resetSecret, Clears: []string{"five_hour", resetSecret}}}
				switch variant {
				case "many":
					resets = make([]protocol.QuotaReset, protocol.MaxQuotaResets+1)
					for i := range resets {
						resets[i] = protocol.QuotaReset{ID: fmt.Sprint("r", i), Usable: true}
					}
				case "noid":
					resets = []protocol.QuotaReset{{Usable: true}}
				case "longid":
					resets = []protocol.QuotaReset{{ID: strings.Repeat("x", protocol.MaxResetIDBytes+1), Usable: true}}
				}
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeQuotaResult},
					Quota: &protocol.Quota{Plan: "plus", Limits: []protocol.QuotaLimit{}, Resets: resets}})
			case protocol.OpUseReset:
				if call.Reset == nil || call.Reset.ID != "r1" || call.Reset.RequestID != "req-12345678" {
					_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad call"}}})
					return
				}
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: protocol.TypeResetResult},
					ResetResult: &protocol.ResetResult{Outcome: call.Account.ID, Message: strings.Repeat("m", 400) + resetSecret}})
			}
		}()
	}
}

func startResetFake(t *testing.T, mode string) *Extension {
	t.Helper()
	ext, err := Start(filepath.Join(fakePackage(t, mode), ManifestFile), Options{Log: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ext.Stop() })
	return ext
}

func resetAccount(id string) protocol.Account {
	return protocol.Account{ID: id, Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: resetSecret}}
}

func TestQuotaKeepsCleanedResets(t *testing.T) {
	ext := startResetFake(t, "reset-56")
	q, e := ext.Quota(context.Background(), resetAccount("a"))
	if e != nil {
		t.Fatal(e)
	}
	if len(q.Resets) != 1 {
		t.Fatalf("resets = %+v, want one", q.Resets)
	}
	r := q.Resets[0]
	if r.ID != "r1" || r.Left != 2 || r.ExpiresAt != 100 || !r.Usable || len(r.Clears) != 2 || r.Clears[0] != "five_hour" {
		t.Errorf("reset = %+v, want the fields kept", r)
	}
	if got := fmt.Sprint(r.Label, r.Reason, r.Clears); strings.Contains(got, resetSecret) {
		t.Errorf("reset = %+v, want the credential removed from its strings", r)
	}
}

func TestQuotaDropsResetsBelowMinor56(t *testing.T) {
	ext := startResetFake(t, "reset-55")
	q, e := ext.Quota(context.Background(), resetAccount("a"))
	if e != nil || len(q.Resets) != 0 {
		t.Errorf("quota = %+v, %+v, want no resets from an extension below minor 56", q, e)
	}
}

func TestQuotaRefusesBadResets(t *testing.T) {
	for _, variant := range []string{"many", "noid", "longid"} {
		t.Run(variant, func(t *testing.T) {
			ext := startResetFake(t, "reset-56-"+variant)
			if _, e := ext.Quota(context.Background(), resetAccount("a")); e == nil || e.Code != llm.CodeExtensionProtocol {
				t.Errorf("quota with %s resets = %+v, want extension_protocol", variant, e)
			}
		})
	}
}

func TestUseResetOutcomes(t *testing.T) {
	ext := startResetFake(t, "reset-56")
	if !UsesResets(ext.Info()) {
		t.Fatalf("info = %+v, want UsesResets", ext.Info())
	}
	use := protocol.ResetUse{ID: "r1", RequestID: "req-12345678"}
	for _, outcome := range []string{protocol.ResetUsed, protocol.ResetAlreadyUsed, protocol.ResetNotNeeded, protocol.ResetUnavailable} {
		res, e := ext.UseReset(context.Background(), resetAccount(outcome), use)
		if e != nil || res.Outcome != outcome {
			t.Errorf("outcome %s = %+v, %+v", outcome, res, e)
			continue
		}
		if len(res.Message) != protocol.MaxResetMessage || strings.Contains(res.Message, resetSecret) {
			t.Errorf("message of %d bytes %q, want it cut to %d bytes", len(res.Message), res.Message, protocol.MaxResetMessage)
		}
	}
}

func TestUseResetRefusesAnOutcomeOutsideTheFour(t *testing.T) {
	ext := startResetFake(t, "reset-56")
	_, e := ext.UseReset(context.Background(), resetAccount("spent"), protocol.ResetUse{ID: "r1", RequestID: "req-12345678"})
	if e == nil || e.Code != llm.CodeExtensionProtocol {
		t.Errorf("an outcome of spent = %+v, want extension_protocol", e)
	}
}
