package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/cred"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/management"
	"github.com/stdotwork/pluxy/next/protocol"
)

type signInProvider struct{}

func (signInProvider) Provider(string) cred.Provider { return signInProvider{} }

func (signInProvider) Running() []string { return []string{"test/sign-in"} }

func (signInProvider) Info() protocol.Info {
	return protocol.Info{ID: "test/sign-in", Operations: []string{protocol.OpLogin},
		LoginMethods: []protocol.LoginMethod{{Method: "browser", Kind: protocol.LoginBrowser}}}
}

func (signInProvider) Login(ctx context.Context, _ protocol.Account, _ protocol.Login) cred.LoginCall {
	prompts := make(chan protocol.Reply, 1)
	prompts <- protocol.Reply{Event: llm.Event{Type: protocol.TypeLoginPrompt}, Prompt: &protocol.Prompt{Kind: protocol.PromptBrowser}}
	return signInCall{ctx, prompts}
}

func (signInProvider) Refresh(context.Context, protocol.Account, string) (*protocol.Credential, *llm.Error) {
	return nil, &llm.Error{Code: llm.CodeUnsupported}
}

type signInCall struct {
	ctx     context.Context
	prompts chan protocol.Reply
}

func (c signInCall) Next() protocol.Reply {
	select {
	case r := <-c.prompts:
		return r
	case <-c.ctx.Done():
		return protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled}}}
	}
}

func (signInCall) Send(map[string]string) error { return nil }

func (signInCall) Close() {}

func TestSignInRepliesSayWhetherTheViewerIsOnThisMachine(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "had", Extension: "test/sign-in", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access"}}); err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	cfg := &Config{ManagementKey: testHash(t, "fake-right-key"), ManagementAllowRemote: true}
	m := NewManagement(func() *Config { return cfg }, creds, nil)

	call := func(method, path, body, from, forwardedFor string) (login struct {
		ID               string
		FromThisComputer *bool `json:"from_this_computer"`
	}) {
		t.Helper()
		r := httptest.NewRequest(method, ManagementPrefix+path, strings.NewReader(body))
		r.RemoteAddr = from + ":1234"
		r.Header.Set("Authorization", "Bearer fake-right-key")
		if forwardedFor != "" {
			r.Header.Set("X-Forwarded-For", forwardedFor)
		}
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		var reply map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code/100 != 2 {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
		if err := json.Unmarshal(reply["login"], &login); err != nil || login.FromThisComputer == nil {
			t.Fatalf("%s %s: no from_this_computer: %s", method, path, w.Body)
		}
		return login
	}

	viewers := []struct {
		name, from, forwardedFor string
		here                     bool
	}{
		{name: "loopback", from: "127.0.0.1", here: true},
		{name: "another address", from: "198.51.100.1"},
		{name: "forwarded by an untrusted peer", from: "127.0.0.1", forwardedFor: "198.51.100.1"},
	}
	started := []string{
		call(http.MethodPost, "/accounts", `{"id":"new-1","method":"browser"}`, "127.0.0.1", "").ID,
	}
	for _, v := range viewers {
		check := func(what string, got *bool) {
			if *got != v.here {
				t.Errorf("%s, %s: from_this_computer = %t, want %t", what, v.name, *got, v.here)
			}
		}
		added := call(http.MethodPost, "/accounts", `{"method":"browser"}`, v.from, v.forwardedFor)
		check("POST /accounts", added.FromThisComputer)
		again := call(http.MethodPost, "/accounts/had/login", `{"method":"browser"}`, v.from, v.forwardedFor)
		check("POST /accounts/{id}/login", again.FromThisComputer)
		check("GET /logins/{id}", call(http.MethodGet, "/logins/"+started[0], "", v.from, v.forwardedFor).FromThisComputer)
		if err := creds.CancelLogin(again.ID); err != nil {
			t.Fatal(err)
		}
		waitLoginEnd(t, creds, again.ID)
	}
}

func waitLoginEnd(t *testing.T, creds *cred.Manager, id string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if l, ok := creds.Login(id); !ok || l.State != cred.LoginPending {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("login %s did not end", id)
		}
	}
}

func TestLoginRunningReturnsCodeAndLoginID(t *testing.T) {
	store, err := cred.Open(cred.FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(cred.Record{ID: "had", Extension: "test/sign-in", State: cred.StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "fake-access"}}); err != nil {
		t.Fatal(err)
	}
	creds := cred.NewManager(store, signInProvider{}, cred.Options{})
	t.Cleanup(creds.Close)
	cfg := &Config{ManagementKey: testHash(t, "fake-right-key")}
	m := NewManagement(func() *Config { return cfg }, creds, nil)

	send := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, ManagementPrefix+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Authorization", "Bearer fake-right-key")
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		return w
	}
	start := func(path, body string) string {
		t.Helper()
		w := send(http.MethodPost, path, body)
		if w.Code != http.StatusAccepted {
			t.Fatalf("POST %s: %d %s", path, w.Code, w.Body)
		}
		var reply management.LoginReply
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
			t.Fatalf("decode login reply: %v", err)
		}
		return reply.Login.ID
	}

	firstNew := start("/accounts", `{"id":"new-1","method":"browser"}`)
	dupNew := send(http.MethodPost, "/accounts", `{"id":"new-1","method":"browser"}`)
	var errBody management.ErrorBody
	if err := json.Unmarshal(dupNew.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("decode error reply: %v", err)
	}
	if dupNew.Code != http.StatusConflict || errBody.Error.Code != "login_running" || errBody.Error.Login != firstNew {
		t.Fatalf("duplicate POST /accounts = %d %+v, want 409 login_running with login %q", dupNew.Code, errBody.Error, firstNew)
	}

	firstAgain := start("/accounts/had/login", `{"method":"browser"}`)
	dupAgain := send(http.MethodPost, "/accounts/had/login", `{"method":"browser"}`)
	errBody = management.ErrorBody{}
	if err := json.Unmarshal(dupAgain.Body.Bytes(), &errBody); err != nil {
		t.Fatalf("decode error reply: %v", err)
	}
	if dupAgain.Code != http.StatusConflict || errBody.Error.Code != "login_running" || errBody.Error.Login != firstAgain {
		t.Fatalf("duplicate POST /accounts/had/login = %d %+v, want 409 login_running with login %q", dupAgain.Code, errBody.Error, firstAgain)
	}
}

func TestFileLoginFailureKeepsDifferentAccountAsBadRequest(t *testing.T) {
	e := fileLoginFailure(cred.LoginView{
		State: cred.LoginFailed,
		Error: &llm.Error{Code: cred.CodeDifferentAccount, Message: "the login signed in to a different account"},
	}, &protocol.FileAccount{})
	if e.Status != http.StatusBadRequest || e.Body.Error.Code != "invalid_request" {
		t.Fatalf("fileLoginFailure = %d %+v, want 400 invalid_request", e.Status, e.Body.Error)
	}
}

func TestFileLoginFailureOfAnAccountCoreHasIsAConflict(t *testing.T) {
	e := fileLoginFailure(cred.LoginView{
		State: cred.LoginFailed, SameAs: "work",
		Error: &llm.Error{Code: cred.CodeSameAccount, Message: "this sign-in is for account \"Work\", which pluxy already has"},
	}, &protocol.FileAccount{})
	if e.Status != http.StatusConflict || e.Body.Error.Code != cred.CodeSameAccount {
		t.Fatalf("fileLoginFailure = %d %+v, want 409 same_account", e.Status, e.Body.Error)
	}
}
