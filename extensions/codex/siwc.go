package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/internal/jsonscan"
	"github.com/stdotwork/pluxy/sdk"
	"github.com/stdotwork/pluxy/sdk/llm"
	"github.com/stdotwork/pluxy/sdk/protocol"
)

const (
	siwcClientID          = "dynamic_agent_client"
	siwcAuthorizePath     = "/api/accounts/authorize"
	siwcTokenPath         = "/api/accounts/oauth/token"
	siwcResource          = "https://api.openai.com/v1"
	siwcDirectScope       = "chatgpt.tokens.use.direct"
	siwcScope             = "openid profile email offline_access resource.invoke " + siwcDirectScope
	siwcRefreshLead       = 5 * time.Minute
	defaultSIWCIdentifier = "pluxy"
)

func (s settings) siwcIdentifier() string {
	if v := strings.TrimSpace(s.SIWCIdentifier); v != "" {
		return v
	}
	return defaultSIWCIdentifier
}

func siwcUserAgent(s settings) string {
	return fmt.Sprintf("%s (%s; %s)", s.siwcIdentifier(), runtime.GOOS, runtime.GOARCH)
}

func siwcLogin(ctx context.Context, set settings, s sdk.LoginPrompter, input map[string]string) (*protocol.Grant, error) {
	verifier := sdk.RandomString(64)
	state := sdk.RandomString(32)
	nonce := sdk.RandomString(32)
	deviceID := randomUUID()
	params, redirect, err := awaitRedirect(ctx, set, s, input, "127.0.0.1", state,
		"Open the link and sign in with ChatGPT to let "+set.siwcIdentifier()+" use your plan.",
		func(redirect string) string { return siwcAuthURL(set, redirect, verifier, state, nonce, deviceID) })
	if err != nil {
		return nil, err
	}
	return siwcExchange(ctx, set, params, redirect, verifier, deviceID)
}

func siwcAuthURL(set settings, redirect, verifier, state, nonce, deviceID string) string {
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"client_id":             {siwcClientID},
		"response_type":         {"code"},
		"agent_name_hint":       {set.siwcIdentifier()},
		"ext_agent_host_id":     {"urn:uuid:" + deviceID},
		"redirect_uri":          {redirect},
		"resource":              {siwcResource},
		"scope":                 {siwcScope},
		"state":                 {state},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"nonce":                 {nonce},
	}
	return strings.TrimRight(set.authBase(), "/") + siwcAuthorizePath + "?" + q.Encode()
}

func siwcExchange(ctx context.Context, set settings, params url.Values, redirect, verifier, deviceID string) (*protocol.Grant, error) {
	issued := strings.TrimSpace(params.Get("client_id"))
	if issued == "" {
		return nil, sdk.LoginRefused("the sign-in result has no issued client ID; sign in again")
	}
	tr, err := siwcToken(ctx, set, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {issued},
		"code":          {params.Get("code")},
		"code_verifier": {verifier},
		"redirect_uri":  {redirect},
		"resource":      {siwcResource},
	}, true)
	if err != nil {
		return nil, err
	}
	return siwcGrant(tr, nil, issued, deviceID), nil
}

func siwcRefresh(ctx context.Context, set settings, c *protocol.Credential, d credentialData) (*protocol.Credential, error) {
	if d.ClientID == "" {
		return nil, sdk.LoginRefused("the SIWC credential has no issued client ID; sign in again")
	}
	tr, err := siwcToken(ctx, set, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {d.ClientID},
		"refresh_token": {c.RefreshToken},
		"resource":      {siwcResource},
	}, false)
	if err != nil {
		return nil, err
	}
	return siwcGrant(tr, c, d.ClientID, d.DeviceID).Credential, nil
}

func siwcToken(ctx context.Context, set settings, form url.Values, signIn bool) (*tokenResponse, error) {
	tr, err := tokenRequest(ctx, set, siwcTokenPath, form)
	if err != nil {
		return nil, err
	}
	switch {
	case tr.RefreshToken == "" || strings.TrimSpace(tr.Scope) == "" || tr.ExpiresIn <= 0 || signIn && tr.IDToken == "":
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the token endpoint sent an incomplete SIWC grant", Scope: llm.ScopeEndpoint}
	case !slices.Contains(strings.Fields(tr.Scope), siwcDirectScope):
		return nil, sdk.LoginRefused("the grant does not include " + siwcDirectScope + ", which a SIWC sign-in needs")
	}
	return tr, nil
}

func siwcGrant(tr *tokenResponse, old *protocol.Credential, clientID, deviceID string) *protocol.Grant {
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
	var d credentialData
	if old != nil && len(old.Data) > 0 {
		_ = jsonscan.Unmarshal(old.Data, &d)
	}
	d.SIWC, d.ClientID, d.DeviceID, d.Scope = true, clientID, deviceID, strings.TrimSpace(tr.Scope)
	if tr.IDToken != "" {
		d.IDToken = tr.IDToken
	}
	c.Data = raw(d)
	now := time.Now()
	c.ExpiresAt = sdk.ExpiryUnix(now, tr.ExpiresIn)
	if c.ExpiresAt > 0 {
		if at := time.Unix(c.ExpiresAt, 0).Add(-siwcRefreshLead); at.After(now) {
			c.RefreshAt = at.Unix()
		}
	}
	claims, _ := parseIDToken(d.IDToken)
	identity := map[string]string{}
	if claims.email != "" {
		identity["email"] = claims.email
	}
	if claims.accountID != "" {
		identity["account_id"] = claims.accountID
	}
	return &protocol.Grant{Credential: c, Label: claims.email, Identity: identity}
}

func randomUUID() string {
	u := make([]byte, 16)
	_, _ = rand.Read(u)
	u[6] = u[6]&0x0f | 0x40
	u[8] = u[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", u[0:4], u[4:6], u[6:8], u[8:10], u[10:16])
}

func isSIWC(c *protocol.Credential) bool {
	if c == nil || len(c.Data) == 0 {
		return false
	}
	var d credentialData
	_ = jsonscan.Unmarshal(c.Data, &d)
	return d.SIWC
}

var codexClientAgents = []string{"codex-desktop", "codex desktop", "codex-rs", "codex_cli_rs", "codex-tui", "codex_exec"}

func codexClient(req llm.Request) bool {
	if req.Native == nil {
		return false
	}
	ua := strings.ToLower(req.Native.Headers["user-agent"])
	return slices.ContainsFunc(codexClientAgents, func(s string) bool { return strings.Contains(ua, s) })
}

func siwcUnsupported(what string) error {
	return &llm.Error{Code: llm.CodeUnsupported, Scope: llm.ScopeCredential, Retryable: true,
		Message: "a Sign in with ChatGPT (SIWC) account does not serve " + what}
}

func siwcCodexClient() error {
	return siwcUnsupported("Codex clients, which need a ChatGPT subscription's sign-in")
}

func siwcBody(m map[string]json.RawMessage, suffix bool) {
	collapseConfigurationUpdates(m, suffix)
	for _, k := range []string{"prompt_cache_retention", "prompt_cache_options", "max_completion_tokens", "temperature"} {
		delete(m, k)
	}
	var inst string
	if v, ok := m["instructions"]; ok && (string(v) == "null" || jsonscan.Unmarshal(v, &inst) == nil && strings.TrimSpace(inst) == "") {
		delete(m, "instructions")
	}
}

func collapseConfigurationUpdates(m map[string]json.RawMessage, keepEffort bool) {
	var items []json.RawMessage
	if jsonscan.Unmarshal(m["input"], &items) != nil {
		return
	}
	kept := items[:0:0]
	effort := ""
	for _, it := range items {
		var o struct {
			Type      string `json:"type"`
			Reasoning struct {
				Effort json.RawMessage `json:"effort"`
			} `json:"reasoning"`
		}
		if jsonscan.Unmarshal(it, &o) != nil || o.Type != "configuration_update" {
			kept = append(kept, it)
			continue
		}
		var e string
		if jsonscan.Unmarshal(o.Reasoning.Effort, &e) == nil {
			if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
				effort = e
			}
		}
	}
	if len(kept) == len(items) {
		return
	}
	m["input"] = raw(kept)
	if effort == "" || keepEffort {
		return
	}
	var r map[string]json.RawMessage
	_ = jsonscan.Unmarshal(m["reasoning"], &r)
	if r == nil {
		r = map[string]json.RawMessage{}
	}
	r["effort"] = raw(effort)
	m["reasoning"] = raw(r)
}
