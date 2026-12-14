package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	defaultAuthorizeURL = "https://claude.ai/oauth/authorize"
	defaultTokenURL     = "https://platform.claude.com/v1/oauth/token"
	defaultClientID     = "9d1c250a-e61b-44d9-88ed-5944d1962f5e"
)

const callbackPath = "/callback"

var defaultCallbackPort = 54545

const scopes = "user:profile user:inference user:sessions:claude_code user:mcp_servers user:file_upload"

const renewAhead = time.Hour

var loginMethods = []protocol.LoginMethod{
	{Method: "subscription", Kind: protocol.LoginBrowser, Access: protocol.AccessSubscription, Label: "Claude subscription", About: "Sign in to Claude Pro or Max in your browser.", Inputs: []protocol.LoginInput{
		{Name: sdk.CallbackPortInput, Label: "Callback port", Optional: true},
	}},
	{Method: "api_key", Kind: protocol.LoginAPIKey, Access: protocol.AccessKey, Label: "API key", Inputs: []protocol.LoginInput{
		{Name: "api_key", Label: "Anthropic API key", Secret: true},
		{Name: "base_url", Label: "Address, for an Anthropic-compatible service; leave empty for Anthropic", Optional: true},
	}},
	{Method: "setup_token", Kind: protocol.LoginAPIKey, Access: protocol.AccessSubscription, Label: "Claude subscription, with a token",
		About: "For a computer with no browser: run claude setup-token on a computer where you can sign in, and paste the token it prints. It uses your subscription, like signing in.",
		Inputs: []protocol.LoginInput{
			{Name: "setup_token", Label: "Token from claude setup-token", Secret: true},
		}},
}

func login(ctx context.Context, call sdk.LoginCall, s *sdk.LoginSession) (*protocol.Grant, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	switch call.Method {
	case "subscription":
		return subscriptionLogin(ctx, set, s, call.Input)
	case "api_key":
		return apiKeyLoginAt(ctx, set, call.Account.Settings, call.Input["api_key"], call.Input["base_url"])
	case "setup_token":
		return setupTokenLogin(ctx, set.BaseURL, call.Input["setup_token"])
	}
	return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown login method %q", call.Method), Scope: llm.ScopeRequest}
}

func subscriptionLogin(ctx context.Context, set settings, s sdk.LoginPrompter, input map[string]string) (*protocol.Grant, error) {
	ports, err := sdk.CallbackPorts(input, defaultCallbackPort, 0)
	if err != nil {
		return nil, err
	}
	verifier := sdk.RandomString(32)
	sum := sha256.Sum256([]byte(verifier))
	state := sdk.RandomString(32)
	cb, _ := sdk.ListenCallback(sdk.Callback{Host: "localhost", Path: callbackPath, State: state, Ports: ports,
		NoListen: set.CallbackListen != nil && !*set.CallbackListen})
	defer cb.Close()
	authURL := set.AuthorizeURL + "?" + url.Values{
		"code":                  {"true"},
		"client_id":             {set.ClientID},
		"response_type":         {"code"},
		"redirect_uri":          {cb.RedirectURI()},
		"scope":                 {scopes},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"state":                 {state},
	}.Encode()
	res, err := cb.Await(ctx, s, authURL, "Open the URL and sign in to Claude.")
	if err != nil {
		return nil, err
	}
	if res.Error != "" {
		return nil, callbackRefusal(res.Error)
	}
	var tr tokenResponse
	if f := tokenPost(ctx, set.TokenURL, map[string]string{
		"grant_type":    "authorization_code",
		"code":          res.Code,
		"redirect_uri":  cb.RedirectURI(),
		"client_id":     set.ClientID,
		"code_verifier": verifier,
		"state":         state,
	}, &tr); f != nil {
		return nil, requestError(ctx, f)
	}
	if tr.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	return &protocol.Grant{Credential: tr.credential(time.Now()), Label: tr.Account.EmailAddress, Identity: tr.identity()}, nil
}

func setupTokenLogin(ctx context.Context, base, token string) (*protocol.Grant, error) {
	token = strings.TrimSpace(token)
	switch {
	case token == "":
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "enter the token claude setup-token printed", Scope: llm.ScopeRequest}
	case !isOAuthToken(token):
		return nil, sdk.LoginRefused("this is not a setup token (a setup token starts with sk-ant-oat); add an API key with the api_key method")
	}
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: token}
	if _, err := setupTokenWorks(ctx, base, c); err != nil {
		return nil, err
	}
	return &protocol.Grant{Credential: c}, nil
}

func setupTokenWorks(ctx context.Context, base string, c *protocol.Credential) (string, error) {
	_, err := getJSON(ctx, c, base+usagePath)
	var e *llm.Error
	switch {
	case err == nil:
		return "Anthropic reads the setup token's usage", nil
	case !errors.As(err, &e):
		return "", err
	case e.Status == http.StatusForbidden && strings.Contains(strings.ToLower(e.Message), "scope"):
		return "Anthropic accepts the setup token (it may only send requests, so its usage is not shown)", nil
	case e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden || e.Code == llm.CodeAuth || e.Code == llm.CodeAccountClosed:
		return "", sdk.LoginRefused("Anthropic refused the setup token")
	}
	return "", e
}

func apiKeyLoginAt(ctx context.Context, set settings, existing json.RawMessage, key, address string) (*protocol.Grant, error) {
	address = strings.TrimSpace(address)
	if address == "" {
		grant, err := apiKeyLogin(ctx, set, key)
		if err == nil && !isAnthropicBase(set.BaseURL) {
			sdk.BindKeyAddress(grant.Credential, set.BaseURL)
		}
		return grant, err
	}
	base, err := givenBaseURL(address)
	if err != nil {
		return nil, err
	}
	var own map[string]json.RawMessage
	_ = json.Unmarshal(existing, &own)
	if _, ok := own["base_url"]; ok && base != set.BaseURL {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "the account's settings already have another base_url; change it there, or leave the address empty", Scope: llm.ScopeRequest}
	}
	set.BaseURL = base
	grant, err := apiKeyLogin(ctx, set, key)
	if err != nil {
		return nil, err
	}
	grant.Settings, _ = json.Marshal(map[string]string{"base_url": base})
	sdk.BindKeyAddress(grant.Credential, base)
	return grant, nil
}

func givenBaseURL(address string) (string, error) {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || strings.ContainsAny(address, "?#") {
		return "", &llm.Error{Code: llm.CodeInvalidRequest, Message: "the address must be an HTTP or HTTPS URL without user information, a query or a fragment", Scope: llm.ScopeRequest}
	}
	raw, _ := json.Marshal(map[string]string{"base_url": address})
	set, err := readSettings(raw)
	return set.BaseURL, err
}

func apiKeyLogin(ctx context.Context, set settings, key string) (*protocol.Grant, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "enter an API key", Scope: llm.ScopeRequest}
	}
	if isOAuthToken(key) {
		return setupTokenLogin(ctx, set.BaseURL, key)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.BaseURL+"/v1/models?limit=1", nil)
	if err != nil {
		return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url: " + err.Error(), Scope: llm.ScopeCredential}
	}
	setKey(req.Header, key, !isAnthropicBase(set.BaseURL))
	req.Header.Set("Anthropic-Version", anthropicVersion)
	service := "Anthropic"
	if !isAnthropicBase(set.BaseURL) {
		service = "the service at the account's address"
	}
	req, sent := sdk.TrackSend(req)
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &llm.Error{Code: llm.CodeUnavailable, Message: "could not reach " + service + ": " + err.Error(), Retryable: !sent(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK:
		return &protocol.Grant{Credential: &protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key}}, nil
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return nil, sdk.LoginRefused(service + " refused the key")
	default:
		e := replyError(resp, "", false)
		if e.Code == llm.CodeAccountClosed {
			return nil, sdk.LoginRefused(service + " refused the key")
		}
		if e.Status >= 500 {
			e.Retryable = false
		}
		r := protocol.NewRedactor(&protocol.Credential{Kind: protocol.CredentialAPIKey, APIKey: key})
		return nil, r.Event(llm.Event{Type: llm.EventError, Error: e}).Error
	}
}

func refresh(ctx context.Context, call sdk.RefreshCall) (*protocol.Credential, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	c := call.Account.Credential
	if c == nil || c.Kind != protocol.CredentialOAuth || c.RefreshToken == "" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: "this credential cannot be renewed", Scope: llm.ScopeRequest}
	}
	var tr tokenResponse
	if f := tokenPost(ctx, set.TokenURL, map[string]string{
		"grant_type":    "refresh_token",
		"refresh_token": c.RefreshToken,
		"client_id":     set.ClientID,
	}, &tr); f != nil {
		return nil, requestError(ctx, f)
	}
	if tr.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	out := tr.credential(time.Now())
	if out.RefreshToken == "" {
		out.RefreshToken = c.RefreshToken
	}
	return out, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	Account      struct {
		UUID         string `json:"uuid"`
		EmailAddress string `json:"email_address"`
	} `json:"account"`
	Organization struct {
		UUID string `json:"uuid"`
	} `json:"organization"`
}

func (tr *tokenResponse) identity() map[string]string {
	id := map[string]string{}
	for k, v := range map[string]string{"email": tr.Account.EmailAddress, "account_id": tr.Account.UUID, "organization_id": tr.Organization.UUID} {
		if v != "" {
			id[k] = v
		}
	}
	return id
}

func (tr *tokenResponse) credential(now time.Time) *protocol.Credential {
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
	if exp := sdk.ExpiryUnix(now, tr.ExpiresIn); exp > 0 {
		c.ExpiresAt = exp
		ahead := min(int64(renewAhead/time.Second), (exp-now.Unix())/2)
		c.RefreshAt = c.ExpiresAt - ahead
	}
	return c
}

type tokenFailure struct {
	status       int
	code         string
	description  string
	uri          string
	retryAfterMS int64
	err          error
	sent         bool
}

const holdDescription = "account_on_hold"

const holdAppealURL = "https://claude.ai/restricted"

func (f *tokenFailure) onHold() bool {
	switch f.status {
	case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden:
		return (f.code == "invalid_grant" || f.code == "access_denied") && f.description == holdDescription
	}
	return false
}

func holdAppeal(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || len(uri) > 2048 || u.Scheme != "https" || u.User != nil || u.Port() != "" || u.Fragment != "" {
		return holdAppealURL
	}
	host := strings.ToLower(u.Hostname())
	for _, domain := range []string{"claude.ai", "anthropic.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return u.String()
		}
	}
	return holdAppealURL
}

func tokenPost(ctx context.Context, endpoint string, fields map[string]string, out any) *tokenFailure {
	body, _ := json.Marshal(fields)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return &tokenFailure{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req, sent := sdk.TrackSend(req)
	resp, err := client.Do(req)
	if err != nil {
		return &tokenFailure{err: err, sent: sent()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error       any    `json:"error"`
			Description string `json:"error_description"`
			URI         string `json:"error_uri"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		f := &tokenFailure{status: resp.StatusCode, retryAfterMS: sdk.RetryAfter(resp.Header.Get("Retry-After"), time.Now()), sent: true}
		switch v := e.Error.(type) {
		case string:
			f.code = v
		case map[string]any:
			f.code, _ = v["type"].(string)
		}
		f.code = sdk.LoginCode(f.code)
		f.description, f.uri = sdk.LoginCode(e.Description), e.URI
		return f
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return &tokenFailure{status: resp.StatusCode, err: fmt.Errorf("the reply is not valid JSON: %w", err), sent: true}
	}
	return nil
}

func requestError(ctx context.Context, f *tokenFailure) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return tokenError(f)
}

var terminalCodes = map[string]bool{
	"invalid_grant":             true,
	"invalid_client":            true,
	"unauthorized_client":       true,
	"refresh_token_reused":      true,
	"refresh_token_expired":     true,
	"refresh_token_invalidated": true,
	"token_revoked":             true,
}

func tokenError(f *tokenFailure) error {
	switch {
	case f.status == 0:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("could not reach the token endpoint: %v", f.err), Retryable: !f.sent, Scope: llm.ScopeEndpoint}
	case f.err != nil:
		return &llm.Error{Code: llm.CodeUpstream, Message: f.err.Error(), Status: f.status, Scope: llm.ScopeEndpoint}
	case f.onHold():
		return &llm.Error{Code: llm.CodeAccountClosed, Message: "Your account is on hold and can't use Claude Code. View details or appeal: " + holdAppeal(f.uri),
			Status: f.status, ProviderCode: holdDescription, Scope: llm.ScopeCredential}
	case terminalCodes[f.code] || f.status == http.StatusUnauthorized:
		return &llm.Error{Code: llm.CodeAuth, Message: "Claude refused the grant; log in again", Status: f.status, ProviderCode: f.code, Scope: llm.ScopeCredential}
	case f.status == http.StatusTooManyRequests:
		return &llm.Error{Code: llm.CodeRateLimit, Message: "the token endpoint is rate limiting", Status: f.status, ProviderCode: f.code, Retryable: true, Scope: llm.ScopeEndpoint, RetryAfterMS: f.retryAfterMS}
	case f.status >= 500:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("the token endpoint answered %d", f.status), Status: f.status, Scope: llm.ScopeEndpoint, RetryAfterMS: f.retryAfterMS}
	default:
		return &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("the token endpoint answered %d (%s)", f.status, f.code), Status: f.status, ProviderCode: f.code, Scope: llm.ScopeEndpoint}
	}
}

func callbackRefusal(failure string) error {
	return sdk.LoginRefused("Claude refused the sign-in: " + sdk.LoginText(failure))
}

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	return sdk.LeaseKey(call.Account.Credential)
}
