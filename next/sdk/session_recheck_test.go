package sdk

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

type outlastingInterruptSession struct {
	started chan struct{}
	closed  chan struct{}
}

func (s *outlastingInterruptSession) Turn(_ context.Context, _ Call, out *Stream) error {
	if err := out.Start(llm.ResponseInfo{ID: "r"}); err != nil {
		return err
	}
	<-s.started
	return out.Finish(llm.Finish{Reason: llm.FinishStop}, nil)
}

func (s *outlastingInterruptSession) Interrupt(json.RawMessage) {
	close(s.started)
	<-s.closed
}

func (s *outlastingInterruptSession) Close() { close(s.closed) }

func TestSessionEndsWhenAnInterruptOutlastsItsTurn(t *testing.T) {
	grace := interruptGrace
	interruptGrace = 200 * time.Millisecond
	t.Cleanup(func() { interruptGrace = grace })
	sess := &outlastingInterruptSession{started: make(chan struct{}), closed: make(chan struct{})}
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Session:  func(context.Context, SessionCall) (Session, error) { return sess, nil }}
	socket, _, _ := startServe(t, ext)
	conn, a := openTestSession(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionTurn, Account: &a, Request: &llm.Request{Model: "m"}}); err != nil {
		t.Fatal(err)
	}
	var r protocol.Reply
	if err := protocol.ReadFrame(conn, &r); err != nil || r.Type != llm.EventResponseStart {
		t.Fatalf("first event %+v, %v", r.Event, err)
	}
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeSessionInterrupt, Raw: json.RawMessage(`{}`)}); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, conn)
	if len(got) == 0 || got[len(got)-1].Type != llm.EventFinish {
		t.Fatalf("the turn's frames after response.start: %+v, want it to finish", got)
	}
	select {
	case <-sess.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("an Interrupt still running after its turn ended held the session open; Session.Close never ran")
	}
}

func TestOversizeLoginPromptEndsTheLoginEvenIfTheHandlerGoesOn(t *testing.T) {
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate:     func(context.Context, Call, *Stream) error { return nil },
		LoginMethods: []protocol.LoginMethod{{Method: "browser", Kind: protocol.LoginBrowser, Label: "Browser"}},
		Login: func(_ context.Context, _ LoginCall, s *LoginSession) (*protocol.Grant, error) {
			_ = s.Prompt(protocol.Prompt{Kind: protocol.LoginBrowser, Message: strings.Repeat("m", protocol.MaxFrame)})
			_ = s.Prompt(protocol.Prompt{Kind: protocol.LoginBrowser, Message: "a smaller prompt"})
			return &protocol.Grant{Credential: &protocol.Credential{Kind: "api_key", APIKey: "k"}}, nil
		}}
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "l", Op: protocol.OpLogin, Account: &protocol.Account{ID: "a"},
		Login: &protocol.Login{Method: "browser"}}); err != nil {
		t.Fatal(err)
	}
	got := readAll(t, conn)
	if len(got) != 1 {
		t.Errorf("login replies %+v, want only the error that ended the login at the oversize prompt", got)
	}
	wantTooLargeError(t, got[:min(len(got), 1)], protocol.TypeLoginPrompt)
}

func TestOversizeModelListIsAnError(t *testing.T) {
	ext := Extension{ID: "test/sdk", Version: "0.0.0",
		Generate: func(context.Context, Call, *Stream) error { return nil },
		Models: func(context.Context, ModelsCall) (*protocol.ModelList, error) {
			return &protocol.ModelList{Models: []protocol.Model{{ID: strings.Repeat("m", protocol.MaxFrame)}}}, nil
		}}
	socket, _, _ := startServe(t, ext)
	conn := dial(t, socket)
	defer conn.Close()
	if err := protocol.WriteFrame(conn, protocol.Call{Type: protocol.TypeCall, ID: "m", Op: protocol.OpModels, Account: &protocol.Account{ID: "a"}}); err != nil {
		t.Fatal(err)
	}
	wantTooLargeError(t, readAll(t, conn), protocol.TypeModelsResult)
}
