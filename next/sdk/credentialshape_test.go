package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func useCredentialShape(t *testing.T, shape *protocol.CredentialShape) {
	t.Helper()
	old := credentialShape.Swap(shape)
	t.Cleanup(func() { credentialShape.Store(old) })
}

func TestHandlerErrorsKeepDeclaredPublicData(t *testing.T) {
	const idToken = "idt-Lm9Tz4Wp8Ys3Nk6Df1"
	ext := Extension{ID: "test/public", Version: "0.0.0",
		Credential: &protocol.CredentialShape{Public: []string{"environment"}},
		Generate: func(ctx context.Context, call Call, out *Stream) error {
			return errors.New("refused in production with " + idToken)
		}}
	socket, _, _ := startServe(t, ext)
	account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth,
		Data: json.RawMessage(`{"environment":"production","id_token":"` + idToken + `"}`)}}
	r := lastReply(t, socket, protocol.Call{Type: protocol.TypeCall, ID: "g", Op: protocol.OpGenerate, Account: account, Request: &llm.Request{Model: "m"}})
	if r.Error == nil || r.Error.Message != "refused in production with "+protocol.Redacted {
		t.Errorf("error = %+v, want the environment kept and the ID token removed", r.Error)
	}
}

func TestUpstreamTextKeepsTheServedPrefix(t *testing.T) {
	const key = "sk-proj-Qx7Rv2Lm9Tz4Wp8Ys3Nk"
	in := "project not found for key " + key[:20]
	if got, want := UpstreamText(in, key), "[redacted] not found for key [redacted]"; got != want {
		t.Errorf("without a declaration: UpstreamText = %q, want %q", got, want)
	}
	useCredentialShape(t, &protocol.CredentialShape{KeyPrefixes: []string{"sk-proj-"}})
	if got, want := UpstreamText(in, key), "project not found for key [redacted]"; got != want {
		t.Errorf("UpstreamText = %q, want %q", got, want)
	}
}

func TestNewRedactorKeepsTheServedPublicData(t *testing.T) {
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, Data: json.RawMessage(`{"base_url":"https://gw.example/v1","id_token":"idt-Lm9Tz4Wp8Ys3Nk6Df1"}`)}
	text := "https://gw.example/v1 said idt-Lm9Tz4Wp8Ys3Nk6Df1"
	if got := NewRedactor(c).String(text); strings.Contains(got, "gw.example") {
		t.Errorf("without a declaration the base URL stayed: %q", got)
	}
	useCredentialShape(t, &protocol.CredentialShape{Public: []string{"base_url"}})
	if got, want := NewRedactor(c).String(text), "https://gw.example/v1 said "+protocol.Redacted; got != want {
		t.Errorf("NewRedactor.String = %q, want %q", got, want)
	}
}
