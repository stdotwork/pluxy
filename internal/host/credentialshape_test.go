package host

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	shapeKey     = "sk-proj-Qx7Rv2Lm9Tz4Wp8Ys3Nk"
	shapeIDToken = "idt-Lm9Tz4Wp8Ys3Nk6Df1"
)

var declaredShape = &protocol.CredentialShape{Public: []string{"environment"}, KeyPrefixes: []string{"sk-proj-"}}

func credentialShapeFake(minor int) {
	info := protocol.Info{ProtocolMinor: minor, Operations: []string{protocol.OpGenerate}, Credential: declaredShape}
	serveRawFake(info, func(conn net.Conn, call protocol.Call) {
		if call.Op != protocol.OpGenerate {
			return
		}
		c := call.Account.Credential
		var data struct {
			Environment string `json:"environment"`
			IDToken     string `json:"id_token"`
		}
		_ = json.Unmarshal(c.Data, &data)
		msg := fmt.Sprintf("refused in %s for project; id %s; key %s", data.Environment, data.IDToken, c.APIKey[:20])
		_ = protocol.WriteFrame(conn, protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: msg}}})
	})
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
