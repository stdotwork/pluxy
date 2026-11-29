package sdk

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	testAccessToken = "access-token-4c1f9a7e2b"
	testDerived     = "derived-secret-8d3e6b0a15"
)

func redactionExtension() Extension {
	leak := func(ctx context.Context, derive bool) error {
		if derive {
			Redact(ctx, testDerived)
		}
		return errors.New("the provider refused " + testAccessToken + " and " + testDerived)
	}
	return Extension{ID: "test/redact", Version: "0.0.0",
		Generate: func(ctx context.Context, call Call, out *Stream) error {
			switch call.Request.Model {
			case "returned":
				return leak(ctx, true)
			case "returned-without-register":
				return leak(ctx, false)
			case "sent":
				Redact(ctx, testDerived)
				return out.Send(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "refused " + testAccessToken + " and " + testDerived}})
			case "started":
				Redact(ctx, testDerived)
				return out.Start(llm.ResponseInfo{ID: "resp-" + testDerived})
			case "later":
				if err := out.Start(llm.ResponseInfo{ID: "resp-" + testDerived}); err != nil {
					return err
				}
				Redact(ctx, testDerived)
				return out.Send(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "refused " + testDerived}})
			}
			return nil
		},
		Check:        func(ctx context.Context, _ CheckCall) (*protocol.CheckResult, error) { return nil, leak(ctx, true) },
		Quota:        func(ctx context.Context, _ QuotaCall) (*protocol.Quota, error) { return nil, leak(ctx, true) },
		Models:       func(ctx context.Context, _ ModelsCall) (*protocol.ModelList, error) { return nil, leak(ctx, true) },
		Refresh:      func(ctx context.Context, _ RefreshCall) (*protocol.Credential, error) { return nil, leak(ctx, true) },
		LoginMethods: []protocol.LoginMethod{{Method: "api_key", Kind: protocol.LoginAPIKey}},
		Login: func(ctx context.Context, _ LoginCall, _ *LoginSession) (*protocol.Grant, error) {
			return nil, leak(ctx, true)
		},
		Session: func(context.Context, SessionCall) (Session, error) {
			return testSession{turn: func(ctx context.Context, _ Call, _ *Stream) error { return leak(ctx, true) }}, nil
		},
	}
}

func lastReply(t *testing.T, socket string, frames ...protocol.Call) protocol.Reply {
	t.Helper()
	conn := dial(t, socket)
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	var r protocol.Reply
	for i, f := range frames {
		if err := protocol.WriteFrame(conn, f); err != nil {
			t.Fatal(err)
		}
		if i == len(frames)-1 {
			break
		}
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
	}
	for {
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		if r.Event.Terminal() || r.Type == protocol.TypeCheckResult {
			return r
		}
	}
}

func wantRedacted(t *testing.T, what string, e *llm.Error, secrets ...string) {
	t.Helper()
	if e == nil {
		t.Fatalf("%s: no error", what)
	}
	for _, s := range secrets {
		if strings.Contains(e.Message, s) {
			t.Errorf("%s: the message carries %q: %q", what, s, e.Message)
		}
	}
	if !strings.Contains(e.Message, protocol.Redacted) {
		t.Errorf("%s: the message has no %s: %q", what, protocol.Redacted, e.Message)
	}
}

func TestHandlerErrorsAreRedacted(t *testing.T) {
	socket, _, _ := startServe(t, redactionExtension())
	account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: testAccessToken}}
	for _, c := range []struct {
		op    string
		login bool
	}{{op: protocol.OpGenerate}, {op: protocol.OpCheck}, {op: protocol.OpQuota}, {op: protocol.OpModels}, {op: protocol.OpRefresh}, {op: protocol.OpLogin, login: true}} {
		t.Run(c.op, func(t *testing.T) {
			call := protocol.Call{Type: protocol.TypeCall, ID: "c", Op: c.op, Account: account, Request: &llm.Request{Model: "returned"}}
			secrets := []string{testAccessToken, testDerived}
			if c.login {
				call.Account = &protocol.Account{ID: "a"}
				call.Login = &protocol.Login{Method: "api_key"}
				secrets = secrets[1:]
			}
			r := lastReply(t, socket, call)
			if r.Type != llm.EventError {
				t.Fatalf("got %+v, want an error", r.Event)
			}
			wantRedacted(t, c.op, r.Error, secrets...)
		})
	}
	t.Run("session turn", func(t *testing.T) {
		open := protocol.Call{Type: protocol.TypeCall, ID: "s", Op: protocol.OpSession, Account: account, Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses}}
		turn := protocol.Call{Type: protocol.TypeSessionTurn, Account: account, Request: &llm.Request{Model: "m"}}
		r := lastReply(t, socket, open, turn)
		wantRedacted(t, "session turn", r.Error, testAccessToken, testDerived)
	})
}

func TestStreamEventsAreRedacted(t *testing.T) {
	socket, _, _ := startServe(t, redactionExtension())
	account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: testAccessToken}}
	generate := func(model string) protocol.Reply {
		return lastReply(t, socket, protocol.Call{Type: protocol.TypeCall, ID: "g", Op: protocol.OpGenerate, Account: account, Request: &llm.Request{Model: model}})
	}
	t.Run("an error event the handler sends", func(t *testing.T) {
		wantRedacted(t, "Send", generate("sent").Error, testAccessToken, testDerived)
	})
	t.Run("a registered secret is not in a later frame", func(t *testing.T) {
		wantRedacted(t, "Send after Redact", generate("later").Error, testDerived)
	})
	t.Run("a registered secret is not in the response start", func(t *testing.T) {
		conn := dial(t, socket)
		defer conn.Close()
		if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "g", Op: protocol.OpGenerate, Account: account, Request: &llm.Request{Model: "started"}}); err != nil {
			t.Fatal(err)
		}
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		if r.Type != llm.EventResponseStart || r.Response == nil || strings.Contains(r.Response.ID, testDerived) || !strings.Contains(r.Response.ID, protocol.Redacted) {
			t.Errorf("response.start = %+v, want the registered secret redacted", r.Response)
		}
	})
	t.Run("a secret nobody registered is the handler's to keep out", func(t *testing.T) {
		r := generate("returned-without-register")
		if r.Error == nil || !strings.Contains(r.Error.Message, testDerived) || strings.Contains(r.Error.Message, testAccessToken) {
			t.Errorf("got %+v, want the credential redacted and the unregistered secret left", r.Error)
		}
	})
}

func TestRedactOutsideACallDoesNothing(t *testing.T) {
	Redact(context.Background(), testDerived)
}
