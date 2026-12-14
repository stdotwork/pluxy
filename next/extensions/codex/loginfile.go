package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	cliFileMethod   = "codex_cli"
	cliFileInput    = "auth_json"
	cliFileAuthCode = "invalid_codex_sign_in"
)

var cliFileLogin = protocol.LoginMethod{
	Method: cliFileMethod, Kind: protocol.LoginAPIKey, Access: protocol.AccessSubscription, Label: "Copy a Codex CLI sign-in", More: true,
	About:  "Paste the auth.json of a Codex CLI that is signed in already, such as one on another computer. pluxy uses a copy; Codex keeps its own.",
	Inputs: []protocol.LoginInput{{Name: cliFileInput, Label: "auth.json from Codex", Secret: true}},
	File:   &protocol.LoginFile{Import: "codex", Input: cliFileInput},
}

type cliAuthFile struct {
	AuthMode     string `json:"auth_mode"`
	OpenAIAPIKey string `json:"OPENAI_API_KEY"`
	Tokens       *struct {
		IDToken         string `json:"id_token"`
		AccessToken     string `json:"access_token"`
		RefreshToken    string `json:"refresh_token"`
		AccountID       string `json:"account_id"`
		OAuthProvenance *struct {
			ClientID string `json:"client_id"`
		} `json:"oauth_provenance"`
	} `json:"tokens"`
}

func readCLIAuth(raw string) (*protocol.Grant, *llm.Error) {
	var f cliAuthFile
	if err := json.Unmarshal([]byte(raw), &f); err != nil {
		return nil, fileRefused("invalid_json", "invalid json: "+err.Error())
	}
	t := f.Tokens
	switch {
	case t == nil && strings.TrimSpace(f.OpenAIAPIKey) != "":
		return nil, fileRefused(cliFileAuthCode, "invalid codex sign in: Codex is signed in with an API key, not ChatGPT; add the key as an OpenAI API key")
	case t == nil || t.AccessToken == "" || t.RefreshToken == "":
		return nil, fileRefused(cliFileAuthCode, "invalid codex sign in: the file holds no ChatGPT sign-in")
	case t.OAuthProvenance != nil && t.OAuthProvenance.ClientID != "" && t.OAuthProvenance.ClientID != clientID:
		return nil, fileRefused(cliFileAuthCode, "invalid codex sign in: the sign-in was made for another app, so pluxy cannot renew it; sign in to Codex in pluxy instead")
	}
	data, _ := json.Marshal(credentialData{AccountID: t.AccountID})
	g, err := grantFrom(&tokenResponse{AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, IDToken: t.IDToken},
		&protocol.Credential{Kind: protocol.CredentialOAuth, Data: data})
	if err != nil || g.Identity["account_id"] == "" {
		return nil, fileRefused(cliFileAuthCode, "invalid codex sign in: the file names no ChatGPT account")
	}
	return g, nil
}

func cliLogin(input map[string]string) (*protocol.Grant, error) {
	g, err := readCLIAuth(input[cliFileInput])
	if err != nil {
		return nil, sdk.LoginRefused(strings.TrimPrefix(err.Message, "invalid codex sign in: "))
	}
	return g, nil
}

func loginFile(_ context.Context, call sdk.LoginFileCall) (*protocol.FileAccount, error) {
	if call.Method != cliFileMethod {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("login method %q takes no file", call.Method), Scope: llm.ScopeRequest}
	}
	g, lerr := readCLIAuth(call.Input[cliFileInput])
	if lerr != nil {
		return nil, lerr
	}
	id := cliAccountID(g.Identity["email"], g.Identity["account_id"])
	if a := call.Account; a != nil && (a.Credential == nil || a.Credential.Kind != protocol.CredentialOAuth) {
		return nil, fileConflict(fmt.Sprintf("account %q exists and is not a ChatGPT sign-in; remove it or sign in to Codex in pluxy instead", id))
	}
	return &protocol.FileAccount{ID: id, Label: g.Label, Reply: map[string]string{"email": g.Identity["email"]}, AuthCode: cliFileAuthCode}, nil
}

func cliAccountID(email, account string) string {
	clean := func(v string) string {
		return strings.Map(func(r rune) rune {
			switch {
			case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
				return r
			}
			return '_'
		}, v)
	}
	short := clean(account)
	if len(short) > 8 {
		short = short[:8]
	}
	id := "codex-" + short
	if email != "" {
		id = "codex-" + clean(email)
		id = id[:min(len(id), 118)] + "-" + short
	}
	return strings.TrimRight(id, ".")
}

func fileRefused(code, msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, ProviderCode: code, Message: msg, Scope: llm.ScopeRequest}
}

func fileConflict(msg string) *llm.Error {
	return &llm.Error{Code: llm.CodeInvalidRequest, Status: http.StatusConflict, ProviderCode: "conflict", Message: msg, Scope: llm.ScopeRequest}
}
