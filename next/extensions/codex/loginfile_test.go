package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/extensions/codex/codextest"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

func cliAuth(t *testing.T, tokens map[string]any, extra map[string]any) string {
	t.Helper()
	f := map[string]any{"auth_mode": "chatgpt", "OPENAI_API_KEY": nil, "last_refresh": "2026-12-01T00:00:00Z"}
	if tokens != nil {
		f["tokens"] = tokens
	}
	for k, v := range extra {
		f[k] = v
	}
	b, _ := json.Marshal(f)
	return string(b)
}

func signedIn() map[string]any {
	return map[string]any{"id_token": codextest.IDToken(), "access_token": "cli-access", "refresh_token": "cli-refresh", "account_id": codextest.AccountID}
}

func TestCodexSignInFileAddsTheAccount(t *testing.T) {
	file := cliAuth(t, signedIn(), nil)
	fa, err := loginFile(context.Background(), sdk.LoginFileCall{Method: cliFileMethod, Input: map[string]string{cliFileInput: file}})
	if err != nil {
		t.Fatal(err)
	}
	if fa.ID != "codex-codex_example.invalid-acct-cod" {
		t.Errorf("id %q", fa.ID)
	}
	if fa.Label != codextest.Email || fa.Reply["email"] != codextest.Email || fa.AuthCode != cliFileAuthCode {
		t.Errorf("file account %+v", fa)
	}
	g, err := login(context.Background(), sdk.LoginCall{Method: cliFileMethod, Input: map[string]string{cliFileInput: file}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := g.Credential
	var d credentialData
	_ = json.Unmarshal(c.Data, &d)
	if c.Kind != protocol.CredentialOAuth || c.AccessToken != "cli-access" || c.RefreshToken != "cli-refresh" || d.AccountID != codextest.AccountID || d.IDToken == "" {
		t.Errorf("credential %+v data %s", c, c.Data)
	}
	if g.Identity["account_id"] != codextest.AccountID || g.Identity["email"] != codextest.Email {
		t.Errorf("identity %v", g.Identity)
	}
}

func TestCodexSignInFileWithoutIDTokenUsesItsAccountID(t *testing.T) {
	tokens := signedIn()
	tokens["id_token"] = ""
	g, err := login(context.Background(), sdk.LoginCall{Method: cliFileMethod, Input: map[string]string{cliFileInput: cliAuth(t, tokens, nil)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if g.Identity["account_id"] != codextest.AccountID {
		t.Errorf("identity %v", g.Identity)
	}
}

func TestCodexSignInFileRefusals(t *testing.T) {
	noAccount := signedIn()
	noAccount["id_token"], noAccount["account_id"] = "", ""
	noRefresh := signedIn()
	noRefresh["refresh_token"] = ""
	otherApp := signedIn()
	otherApp["oauth_provenance"] = map[string]string{"issuer": "https://auth.openai.com", "client_id": "app_other"}
	for name, file := range map[string]string{
		"not json":         "{",
		"an API key":       cliAuth(t, nil, map[string]any{"auth_mode": "apikey", "OPENAI_API_KEY": "sk-test"}),
		"no tokens":        cliAuth(t, nil, nil),
		"no refresh token": cliAuth(t, noRefresh, nil),
		"no account":       cliAuth(t, noAccount, nil),
		"another app":      cliAuth(t, otherApp, nil),
	} {
		_, err := loginFile(context.Background(), sdk.LoginFileCall{Method: cliFileMethod, Input: map[string]string{cliFileInput: file}})
		var e *llm.Error
		if !errors.As(err, &e) || e.Code != llm.CodeInvalidRequest || (name != "not json" && e.ProviderCode != cliFileAuthCode) {
			t.Errorf("%s: loginFile err = %v, want invalid_request %s", name, err, cliFileAuthCode)
		}
		_, err = login(context.Background(), sdk.LoginCall{Method: cliFileMethod, Input: map[string]string{cliFileInput: file}}, nil)
		if !errors.As(err, &e) || e.Code != llm.CodeAuth {
			t.Errorf("%s: login err = %v, want auth", name, err)
		}
	}
}

func TestCodexSignInFileAccountIDs(t *testing.T) {
	for _, tc := range []struct{ email, account, want string }{
		{"a+b@x.com", "11111111-2222", "codex-a_b_x.com-11111111"},
		{"a_b@x.com", "33333333-4444", "codex-a_b_x.com-33333333"},
		{"", "acct-9", "codex-acct-9"},
		{strings.Repeat("e", 200) + ".", "ab", "codex-" + strings.Repeat("e", 112) + "-ab"},
	} {
		if got := cliAccountID(tc.email, tc.account); got != tc.want || !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`).MatchString(got) || strings.HasSuffix(got, ".") {
			t.Errorf("cliAccountID(%q, %q) = %q, want %q", tc.email, tc.account, got, tc.want)
		}
	}
}

func TestCodexSignInFileIntoAnAPIKeyAccountConflicts(t *testing.T) {
	_, err := loginFile(context.Background(), sdk.LoginFileCall{Method: cliFileMethod, Input: map[string]string{cliFileInput: cliAuth(t, signedIn(), nil)},
		Account: &protocol.Account{ID: "codex-x", Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey}}})
	var e *llm.Error
	if !errors.As(err, &e) || e.Status != http.StatusConflict {
		t.Errorf("err = %v, want a 409 refusal", err)
	}
}

func TestCodexSignInFileMethodTakesTheFile(t *testing.T) {
	for _, m := range loginMethods {
		if m.Method == cliFileMethod {
			if m.File == nil || m.File.Import != "codex" || m.File.Input != cliFileInput || len(m.Inputs) != 1 || !m.Inputs[0].Secret {
				t.Errorf("method %+v", m)
			}
			return
		}
	}
	t.Error("no codex_cli login method")
}
