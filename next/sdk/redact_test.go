package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/secretshapes"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

const (
	testAccessToken = "access-token-4c1f9a7e2b"
	testDerived     = "derived-secret-8d3e6b0a15"
)

var heldThenRegistered = testAccessToken[:len(testAccessToken)-1]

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
				return out.Send(llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeUpstream, Message: "refused " + testAccessToken + " and " + testDerived,
					Raw: json.RawMessage(`{"detail":"` + testAccessToken + `","also":"` + testDerived + `"}`)}})
			case "split-body":
				Redact(ctx, testDerived)
				if err := out.StartBody(llm.FormatOpenAIChat, "text/plain"); err != nil {
					return err
				}
				half := len(testDerived) / 2
				for _, piece := range []string{"before " + testAccessToken[:5], testAccessToken[5:] + " mid " + testDerived[:half], testDerived[half:] + " after"} {
					if err := out.Body(piece); err != nil {
						return err
					}
				}
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
			case "split-body-held-at-finish":
				if err := out.StartBody(llm.FormatOpenAIChat, "text/plain"); err != nil {
					return err
				}
				if err := out.Body("tail " + testAccessToken[:6]); err != nil {
					return err
				}
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
			case "held-then-registered":
				if err := out.StartBody(llm.FormatOpenAIChat, "text/plain"); err != nil {
					return err
				}
				if err := out.Body("zz " + heldThenRegistered); err != nil {
					return err
				}
				Redact(ctx, heldThenRegistered)
				return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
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
		Lease:        func(ctx context.Context, _ LeaseCall) (*protocol.Credential, error) { return nil, leak(ctx, true) },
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
	for i, f := range frames {
		if err := protocol.WriteFrame(conn, f); err != nil {
			t.Fatal(err)
		}
		if i == len(frames)-1 {
			break
		}
		var ack protocol.Reply
		if err := protocol.ReadFrame(conn, &ack); err != nil {
			t.Fatal(err)
		}
	}
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		if r.Event.Terminal() || r.Type == protocol.TypeCheckResult {
			return r
		}
	}
}

func wantRedacted(t *testing.T, what string, r protocol.Reply, secrets ...string) {
	t.Helper()
	if r.Error == nil {
		t.Fatalf("%s: no error in %+v", what, r.Event)
	}
	frame, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range secrets {
		if strings.Contains(string(frame), s) {
			t.Errorf("%s: the frame carries %q: %s", what, s, frame)
		}
	}
	if !strings.Contains(r.Error.Message, protocol.Redacted) {
		t.Errorf("%s: the message has no %s: %q", what, protocol.Redacted, r.Error.Message)
	}
}

func TestHandlerErrorsAreRedacted(t *testing.T) {
	socket, _, _ := startServe(t, redactionExtension())
	account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: testAccessToken}}
	for _, c := range []struct {
		op    string
		login bool
	}{{op: protocol.OpGenerate}, {op: protocol.OpCheck}, {op: protocol.OpQuota}, {op: protocol.OpModels}, {op: protocol.OpRefresh}, {op: protocol.OpLease}, {op: protocol.OpLogin, login: true}} {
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
			wantRedacted(t, c.op, r, secrets...)
		})
	}
	t.Run("session turn", func(t *testing.T) {
		open := protocol.Call{Type: protocol.TypeCall, ID: "s", Op: protocol.OpSession, Account: account, Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses}}
		turn := protocol.Call{Type: protocol.TypeSessionTurn, Account: account, Request: &llm.Request{Model: "m"}}
		r := lastReply(t, socket, open, turn)
		wantRedacted(t, "session turn", r, testAccessToken, testDerived)
	})
}

func TestStreamEventsAreRedacted(t *testing.T) {
	socket, _, _ := startServe(t, redactionExtension())
	account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: testAccessToken}}
	generate := func(model string) protocol.Reply {
		return lastReply(t, socket, protocol.Call{Type: protocol.TypeCall, ID: "g", Op: protocol.OpGenerate, Account: account, Request: &llm.Request{Model: model}})
	}
	t.Run("an error event the handler sends", func(t *testing.T) {
		wantRedacted(t, "Send", generate("sent"), testAccessToken, testDerived)
	})
	t.Run("a registered secret is not in a later frame", func(t *testing.T) {
		wantRedacted(t, "Send after Redact", generate("later"), testDerived)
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
	t.Run("text held back in case a secret follows is sent when the reply finishes", func(t *testing.T) {
		if body := bodyOf(t, socket, account, "split-body-held-at-finish"); body != "tail "+testAccessToken[:6] {
			t.Errorf("body = %q, want %q", body, "tail "+testAccessToken[:6])
		}
	})
	t.Run("held text registered as a secret before the reply finishes is not sent", func(t *testing.T) {
		if body := bodyOf(t, socket, account, "held-then-registered"); body != "zz "+protocol.Redacted {
			t.Errorf("body = %q, want %q", body, "zz "+protocol.Redacted)
		}
	})
	t.Run("a secret nobody registered is the handler's to keep out", func(t *testing.T) {
		r := generate("returned-without-register")
		if r.Error == nil || !strings.Contains(r.Error.Message, testDerived) || strings.Contains(r.Error.Message, testAccessToken) {
			t.Errorf("got %+v, want the credential redacted and the unregistered secret left", r.Error)
		}
	})
}

func TestStreamBodyNeverLeaksASecretCutAcrossPieces(t *testing.T) {
	var round atomic.Pointer[secretshapes.LeakCase]
	socket, _, _ := startServe(t, Extension{ID: "test/redact-body", Version: "0.0.0",
		Generate: func(ctx context.Context, _ Call, out *Stream) error {
			c := round.Load()
			Redact(ctx, c.Secrets[1:]...)
			if err := out.StartBody(llm.FormatOpenAIChat, "text/plain"); err != nil {
				return err
			}
			for _, piece := range c.Pieces {
				if err := out.Body(piece); err != nil {
					return err
				}
			}
			return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
		},
	})
	secretshapes.NeverLeaks(t, secretshapes.Leaks{Seed: 7, Secrets: 3, Glued: true, WholeRunes: true}, func(c secretshapes.LeakCase) []string {
		round.Store(&c)
		account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: c.Secrets[0]}}
		creds := []*protocol.Credential{account.Credential}
		for _, s := range c.Secrets[1:] {
			creds = append(creds, &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: s})
		}
		body := bodyOf(t, socket, account, "m")
		if want := protocol.NewRedactor(creds...).String(c.Text); body != want {
			t.Fatalf("body = %q, want what the redactor makes of the whole text, %q", body, want)
		}
		return []string{body}
	})
}

func bodyOf(t *testing.T, socket string, account *protocol.Account, model string) string {
	t.Helper()
	conn := dial(t, socket)
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "g", Op: protocol.OpGenerate, Account: account, Request: &llm.Request{Model: model}}); err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for {
		var r protocol.Reply
		if err := protocol.ReadFrame(conn, &r); err != nil {
			t.Fatal(err)
		}
		switch {
		case r.Type == llm.EventNative:
			var piece string
			if err := json.Unmarshal(r.Raw, &piece); err != nil {
				t.Fatalf("body piece %s: %v", r.Raw, err)
			}
			body.WriteString(piece)
		case r.Event.Terminal():
			if r.Type != llm.EventFinish {
				t.Fatalf("the reply ended with %+v", r.Event)
			}
			return body.String()
		}
	}
}

func TestSessionTurnWithoutAccountIsRedactedWithTheSessionCredential(t *testing.T) {
	socket, _, _ := startServe(t, redactionExtension())
	account := &protocol.Account{ID: "a", Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: testAccessToken}}
	open := protocol.Call{Type: protocol.TypeCall, ID: "s", Op: protocol.OpSession, Account: account, Session: &protocol.SessionInfo{Format: protocol.SessionOpenAIResponses}}
	turn := protocol.Call{Type: protocol.TypeSessionTurn, Request: &llm.Request{Model: "m"}}
	r := lastReply(t, socket, open, turn)
	wantRedacted(t, "turn without an account", r, testAccessToken, testDerived)
}
