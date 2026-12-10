package cred

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stdotwork/pluxy/next/internal/route"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
)

func TestSameIdentity(t *testing.T) {
	id := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	for _, tc := range []struct {
		name  string
		cur   Record
		grant protocol.Grant
		ok    bool
	}{
		{"same", Record{Identity: id("email", "a@x.test", "account_id", "1")}, protocol.Grant{Identity: id("email", "A@X.test", "account_id", "1")}, true},
		{"extra field in the grant", Record{Identity: id("email", "a@x.test")}, protocol.Grant{Identity: id("email", "a@x.test", "org", "o")}, true},
		{"other account id", Record{Identity: id("email", "a@x.test", "account_id", "1")}, protocol.Grant{Identity: id("email", "a@x.test", "account_id", "2")}, false},
		{"field missing from the grant", Record{Identity: id("email", "a@x.test", "account_id", "1")}, protocol.Grant{Identity: id("email", "a@x.test")}, false},
		{"grant without identity", Record{Identity: id("email", "a@x.test")}, protocol.Grant{Label: "a@x.test"}, false},
		{"labels only, same", Record{Label: "a@x.test"}, protocol.Grant{Label: "A@x.test"}, true},
		{"labels only, other", Record{Label: "a@x.test"}, protocol.Grant{Label: "b@x.test"}, false},
		{"stored label only, grant without one", Record{Label: "a@x.test"}, protocol.Grant{}, true},
		{"nothing stored", Record{}, protocol.Grant{Identity: id("email", "b@x.test"), Label: "b@x.test"}, true},
		{"person's label, provider's same", Record{Label: "Work", ProviderLabel: "a@x.test"}, protocol.Grant{Label: "A@x.test"}, true},
		{"person's label, provider's other", Record{Label: "Work", ProviderLabel: "a@x.test"}, protocol.Grant{Label: "b@x.test"}, false},
		{"person's label, provider's none", Record{Label: "Work", ProviderLabel: "a@x.test"}, protocol.Grant{}, true},
	} {
		err := sameIdentity(tc.cur, &tc.grant)
		if (err == nil) != tc.ok || err != nil && !errors.Is(err, ErrIdentity) {
			t.Errorf("%s: got %v, want ok=%v", tc.name, err, tc.ok)
		}
	}
}

type scriptedLoginProvider struct {
	reply func(ctx context.Context) protocol.Reply
}

func (p scriptedLoginProvider) Provider(id string) Provider {
	if id == provID {
		return p
	}
	return nil
}

func (p scriptedLoginProvider) Running() []string { return []string{provID} }

func (p scriptedLoginProvider) Info() protocol.Info {
	return protocol.Info{
		ID:           provID,
		Operations:   []string{protocol.OpLogin},
		LoginMethods: []protocol.LoginMethod{{Method: "device", Kind: protocol.LoginDevice}},
	}
}

func (p scriptedLoginProvider) Login(ctx context.Context, _ protocol.Account, _ protocol.Login) LoginCall {
	return scriptedLoginCall{ctx: ctx, reply: p.reply}
}

func (p scriptedLoginProvider) Refresh(context.Context, protocol.Account, string) (*protocol.Credential, *llm.Error) {
	return nil, &llm.Error{Code: llm.CodeUnsupported}
}

type scriptedLoginCall struct {
	ctx   context.Context
	reply func(ctx context.Context) protocol.Reply
}

func (c scriptedLoginCall) Next() protocol.Reply         { return c.reply(c.ctx) }
func (c scriptedLoginCall) Send(map[string]string) error { return nil }
func (c scriptedLoginCall) Close()                       {}

func TestLoginRunningError(t *testing.T) {
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{
		ID:         "acct",
		Extension:  provID,
		State:      StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-1"},
	}); err != nil {
		t.Fatal(err)
	}
	prov := scriptedLoginProvider{
		reply: func(ctx context.Context) protocol.Reply {
			<-ctx.Done()
			return protocol.Reply{Event: llm.Event{Type: llm.EventError, Error: &llm.Error{Code: llm.CodeCancelled}}}
		},
	}
	m := NewManager(store, prov, Options{})
	t.Cleanup(m.Close)

	startCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	first, err := m.StartLogin(startCtx, LoginRequest{Account: route.Account{ID: "acct"}, Method: "device", Reauth: true})
	if err != nil {
		t.Fatalf("first StartLogin: %v", err)
	}

	_, err = m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "acct"}, Method: "device", Reauth: true})
	var running *LoginRunningError
	if !errors.As(err, &running) || !errors.Is(err, ErrConflict) || running.Account != "acct" || running.Login != first.ID {
		t.Fatalf("second StartLogin = %v, want LoginRunningError(acct, %s) matching ErrConflict", err, first.ID)
	}

	_, err = m.Create(Record{
		ID:         "ACCT",
		Extension:  provID,
		State:      StateActive,
		Credential: protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: "k"},
	})
	running = nil
	if !errors.As(err, &running) || !errors.Is(err, ErrConflict) || running.Account != "acct" || running.Login != first.ID {
		t.Fatalf("Create while running = %v, want LoginRunningError(acct, %s) matching ErrConflict", err, first.ID)
	}
}

func TestReauthDifferentAccountEndsWithCode(t *testing.T) {
	store, err := Open(FileBackend{Dir: filepath.Join(t.TempDir(), "credentials")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(Record{
		ID:         "acct",
		Extension:  provID,
		State:      StateActive,
		Identity:   map[string]string{"email": "alice@example.test"},
		Credential: protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-1"},
	}); err != nil {
		t.Fatal(err)
	}
	prov := scriptedLoginProvider{
		reply: func(context.Context) protocol.Reply {
			return protocol.Reply{
				Event: llm.Event{Type: protocol.TypeLoginDone},
				Grant: &protocol.Grant{
					Identity:   map[string]string{"email": "bob@example.test"},
					Credential: &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: "access-2"},
				},
			}
		},
	}
	m := NewManager(store, prov, Options{})
	t.Cleanup(m.Close)

	v, err := m.StartLogin(context.Background(), LoginRequest{Account: route.Account{ID: "acct"}, Method: "device", Reauth: true})
	if err != nil {
		t.Fatalf("StartLogin: %v", err)
	}
	if v.State != LoginFailed || v.Error == nil || v.Error.Code != CodeDifferentAccount || !strings.Contains(v.Error.Message, "different account") {
		t.Fatalf("different-account login = %+v, want failed with code %q", v, CodeDifferentAccount)
	}
}
