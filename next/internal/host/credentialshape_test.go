//go:build unix

package host

import (
	"context"
	"encoding/json"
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

const (
	shapeKey     = "sk-proj-Qx7Rv2Lm9Tz4Wp8Ys3Nk"
	shapeIDToken = "idt-Lm9Tz4Wp8Ys3Nk6Df1"
)

var declaredShape = &protocol.CredentialShape{Public: []string{"environment"}, KeyPrefixes: []string{"sk-proj-"}}

func credentialShapeFake(minor int) {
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
			os.Exit(0)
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
						Operations: []string{protocol.OpGenerate}, Credential: declaredShape}})
			case protocol.OpGenerate:
				c := call.Account.Credential
				var data struct {
					Environment string `json:"environment"`
					IDToken     string `json:"id_token"`
				}
				_ = json.Unmarshal(c.Data, &data)
				msg := fmt.Sprintf("refused in %s for project; id %s; key %s", data.Environment, data.IDToken, c.APIKey[:20])
				_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: msg}}})
			}
		}()
	}
}

func TestCoreKeepsWhatTheExtensionDeclaresPublic(t *testing.T) {
	account := protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: shapeKey,
		Data: json.RawMessage(`{"environment":"production","id_token":"` + shapeIDToken + `"}`)}}
	for _, c := range []struct {
		minor int
		want  string
	}{
		{protocol.CredentialShapeMinor, "refused in production for project; id [redacted]; key [redacted]"},
		{protocol.CredentialShapeMinor - 1, "refused in [redacted] for [redacted]; id [redacted]; key [redacted]"},
	} {
		t.Run(fmt.Sprint(c.minor), func(t *testing.T) {
			t.Parallel()
			ext, err := Start(filepath.Join(fakePackage(t, fmt.Sprintf("credential-shape-%d", c.minor)), ManifestFile), Options{Log: io.Discard})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(ext.Stop)
			if got := ext.Info().Credential; (got != nil) != (c.minor >= protocol.CredentialShapeMinor) {
				t.Errorf("Info().Credential = %+v at minor %d", got, c.minor)
			}
			s := ext.Generate(context.Background(), account, llm.Request{Model: "m"})
			defer s.Close()
			ev := s.Next()
			if ev.Error == nil || ev.Error.Message != c.want {
				t.Errorf("error = %+v, want message %q", ev.Error, c.want)
			}
			if ev.Error != nil && strings.Contains(ev.Error.Message, shapeIDToken) {
				t.Errorf("the ID token stayed: %q", ev.Error.Message)
			}
		})
	}
}
