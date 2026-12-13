package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/stdotwork/pluxy/next/bounded"
	"github.com/stdotwork/pluxy/next/llm"
	"github.com/stdotwork/pluxy/next/protocol"
	"github.com/stdotwork/pluxy/next/sdk"
)

const (
	clientID        = "b1a00492-073a-47ea-816f-4c329264a828"
	defaultIssuer   = "https://auth.x.ai"
	loginScope      = "openid profile email offline_access grok-cli:access api:access"
	deviceGrant     = "urn:ietf:params:oauth:grant-type:device_code"
	minPollInterval = 5 * time.Second
	maxPollDuration = 30 * time.Minute
	refreshLead     = 5 * time.Minute
)

var waitPoll func(ctx context.Context, d time.Duration) bool

var loginMethods = []protocol.LoginMethod{
	{Method: "api_key", Kind: protocol.LoginAPIKey, Access: protocol.AccessKey, Label: "xAI API key", Inputs: []protocol.LoginInput{
		{Name: "api_key", Label: "API key", Secret: true},
	}},
	{Method: "device", Kind: protocol.LoginDevice, Access: protocol.AccessSubscription, Label: "Grok account (device code)"},
}

var authClient = sdk.NewClient(sdk.NoRedirects(), sdk.WithTimeout(30*time.Second))

type prompter interface {
	Prompt(protocol.Prompt) error
}

type credentialData struct {
	TokenEndpoint string `json:"token_endpoint,omitempty"`
	Subject       string `json:"sub,omitempty"`
}

func login(ctx context.Context, call sdk.LoginCall, s *sdk.LoginSession) (*protocol.Grant, error) {
	set, err := readSettings(call.Account.Settings)
	if err != nil {
		return nil, err
	}
	if call.Method == "api_key" {
		return apiKeyLogin(ctx, set, call)
	}
	if call.Method != "device" {
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("no login method %q", call.Method), Scope: llm.ScopeRequest}
	}
	return deviceLogin(ctx, set, s)
}

type endpoints struct {
	device, token string
}

func discover(ctx context.Context, set settings) (endpoints, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.AuthIssuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return endpoints{}, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad auth_issuer: " + err.Error(), Scope: llm.ScopeCredential}
	}
	req.Header.Set("Accept", "application/json")
	status, body, h, err := do(ctx, req)
	if err != nil {
		return endpoints{}, err
	}
	if status != http.StatusOK {
		return endpoints{}, loginFailure(status, body, h)
	}
	var doc struct {
		Device string `json:"device_authorization_endpoint"`
		Token  string `json:"token_endpoint"`
	}
	if json.Unmarshal(body, &doc) != nil || !allowedEndpoint(doc.Device, set.AuthIssuer) || !allowedEndpoint(doc.Token, set.AuthIssuer) {
		return endpoints{}, &llm.Error{Code: llm.CodeUpstream, Message: "xAI's discovery document names no usable device and token endpoints", Scope: llm.ScopeEndpoint}
	}
	return endpoints{device: doc.Device, token: doc.Token}, nil
}

func allowedEndpoint(raw, issuer string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if u.Scheme == "https" && (host == "x.ai" || strings.HasSuffix(host, ".x.ai")) {
		return true
	}
	iu, err := url.Parse(issuer)
	return err == nil && iu.Host != "" && u.Scheme == iu.Scheme && strings.EqualFold(u.Host, iu.Host)
}

func deviceLogin(ctx context.Context, set settings, s prompter) (*protocol.Grant, error) {
	ep, err := discover(ctx, set)
	if err != nil {
		return nil, err
	}
	status, body, h, err := postForm(ctx, ep.device, url.Values{"client_id": {clientID}, "scope": {loginScope}})
	if err != nil {
		return nil, err
	}
	if status < 200 || status > 299 {
		return nil, loginFailure(status, body, h)
	}
	var dc struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int64  `json:"expires_in"`
		Interval                int64  `json:"interval"`
	}
	if json.Unmarshal(body, &dc) != nil || dc.DeviceCode == "" || dc.UserCode == "" || dc.VerificationURI == "" && dc.VerificationURIComplete == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "xAI's login sent no device code", Scope: llm.ScopeEndpoint}
	}
	lifetime := sdk.BoundSeconds(dc.ExpiresIn, sdk.MaxLoginWait)
	verify := dc.VerificationURI
	if verify == "" {
		verify = dc.VerificationURIComplete
	}
	if err := s.Prompt(protocol.Prompt{
		Kind:                    protocol.PromptDevice,
		Message:                 "Open xAI's page and enter the code to sign in with your Grok account.",
		UserCode:                dc.UserCode,
		VerificationURI:         verify,
		VerificationURIComplete: dc.VerificationURIComplete,
		ExpiresIn:               int64(lifetime / time.Second),
	}); err != nil {
		return nil, err
	}
	return sdk.PollDevice(ctx, sdk.DevicePoll{
		Request: func(ctx context.Context) (*http.Request, error) {
			return formRequest(ctx, ep.token, url.Values{"grant_type": {deviceGrant}, "device_code": {dc.DeviceCode}, "client_id": {clientID}})
		},
		Grant: func(_ context.Context, body []byte) (*protocol.Grant, error) {
			return grantFrom(body, credentialData{TokenEndpoint: ep.token}, "")
		},
		Client:      authClient,
		Interval:    sdk.BoundSeconds(dc.Interval, sdk.MaxPollInterval),
		MinInterval: minPollInterval,
		ExpiresIn:   lifetime,
		MaxWait:     maxPollDuration,
		PollNow:     true,
		Secrets:     []string{dc.DeviceCode},
		Service:     "xAI's login",
		Failure: func(status int, h http.Header, body []byte) *llm.Error {
			return loginFailure(status, body, h)
		},
		Wait: waitPoll,
	})
}

func grantFrom(body []byte, data credentialData, oldRefresh string) (*protocol.Grant, error) {
	var t struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
		ExpiresIn    int64  `json:"expires_in"`
	}
	if json.Unmarshal(body, &t) != nil || t.AccessToken == "" {
		return nil, &llm.Error{Code: llm.CodeUpstream, Message: "xAI's token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	if t.RefreshToken == "" {
		t.RefreshToken = oldRefresh
	}
	claims := idTokenClaims(t.IDToken)
	if claims.Subject != "" {
		data.Subject = claims.Subject
	}
	raw, _ := json.Marshal(data)
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: t.AccessToken, RefreshToken: t.RefreshToken, Data: raw}
	if exp := sdk.ExpiryUnix(time.Now(), t.ExpiresIn); exp > 0 {
		c.ExpiresAt = exp
		c.RefreshAt = c.ExpiresAt - int64(refreshLead.Seconds())
	}
	return &protocol.Grant{Credential: c, Label: claims.Email, Identity: claims.identity()}, nil
}

type idClaims struct {
	Subject string `json:"sub"`
	Email   string `json:"email"`
}

func (c idClaims) identity() map[string]string {
	id := map[string]string{}
	if c.Subject != "" {
		id["sub"] = c.Subject
	}
	if c.Email != "" {
		id["email"] = c.Email
	}
	return id
}

func idTokenClaims(tok string) idClaims {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return idClaims{}
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return idClaims{}
	}
	var claims idClaims
	_ = json.Unmarshal(b, &claims)
	return claims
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
	var data credentialData
	if len(c.Data) > 0 {
		_ = json.Unmarshal(c.Data, &data)
	}
	endpoint := data.TokenEndpoint
	if !allowedEndpoint(endpoint, set.AuthIssuer) {
		ep, err := discover(ctx, set)
		if err != nil {
			return nil, err
		}
		endpoint = ep.token
	}
	status, body, h, err := postForm(ctx, endpoint, url.Values{"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {c.RefreshToken}})
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, loginFailure(status, body, h)
	}
	g, err := grantFrom(body, credentialData{TokenEndpoint: endpoint, Subject: data.Subject}, c.RefreshToken)
	if err != nil {
		return nil, err
	}
	return g.Credential, nil
}

func postForm(ctx context.Context, endpoint string, form url.Values) (int, []byte, http.Header, error) {
	req, err := formRequest(ctx, endpoint, form)
	if err != nil {
		return 0, nil, nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad login endpoint: " + err.Error(), Scope: llm.ScopeCredential}
	}
	return do(ctx, req)
}

func formRequest(ctx context.Context, endpoint string, form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func do(ctx context.Context, req *http.Request) (int, []byte, http.Header, error) {
	req, sent := sdk.TrackSend(req)
	resp, err := authClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, nil, ctx.Err()
		}
		return 0, nil, nil, &llm.Error{Code: llm.CodeUnavailable, Message: "could not reach xAI's login: " + err.Error(), Retryable: !sent(), Scope: llm.ScopeEndpoint}
	}
	defer resp.Body.Close()
	body, err := bounded.ReadAll(resp.Body, 1<<20)
	if errors.Is(err, bounded.ErrTooLarge) && resp.StatusCode/100 != 2 {
		err = nil
	}
	if errors.Is(err, bounded.ErrTooLarge) {
		return 0, nil, nil, &llm.Error{Code: llm.CodeUpstream, Message: "xAI's login reply is larger than 1 MiB", Scope: llm.ScopeEndpoint}
	}
	if err != nil {
		return 0, nil, nil, &llm.Error{Code: llm.CodeUnavailable, Message: "reading xAI's login reply: " + err.Error(), Scope: llm.ScopeEndpoint}
	}
	return resp.StatusCode, body, resp.Header, nil
}

var terminalGrantErrors = []string{"invalid_grant", "invalid_client", "unauthorized_client", "refresh_token_reused",
	"refresh_token_expired", "refresh_token_invalidated", "token_revoked"}

func loginFailure(status int, body []byte, h http.Header) *llm.Error {
	var b struct {
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.Unmarshal(body, &b)
	code := sdk.LoginCode(b.Error)
	msg := fmt.Sprintf("xAI's login answered %d", status)
	if code != "" {
		msg += " (" + code + ")"
	}
	if d := sdk.LoginText(b.Description); d != "" {
		msg += ": " + d
	}
	terminal := false
	for _, t := range terminalGrantErrors {
		if b.Error == t || strings.Contains(b.Description, t) {
			terminal = true
		}
	}
	switch {
	case terminal || status == http.StatusUnauthorized || status == http.StatusForbidden:
		return &llm.Error{Code: llm.CodeAuth, Message: msg + "; log in again", Status: status, ProviderCode: code, Scope: llm.ScopeCredential}
	case status == http.StatusTooManyRequests:
		return &llm.Error{Code: llm.CodeRateLimit, Message: msg, Status: status, ProviderCode: code, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: sdk.RateLimitRetryAfter(llm.CodeRateLimit, h, time.Now())}
	case status >= 500:
		return &llm.Error{Code: llm.CodeUnavailable, Message: msg, Status: status, Scope: llm.ScopeEndpoint, RetryAfterMS: sdk.RetryAfter(h.Get("Retry-After"), time.Now())}
	}
	return &llm.Error{Code: llm.CodeUpstream, Message: msg, Status: status, ProviderCode: code, Scope: llm.ScopeEndpoint}
}

func apiKeyLogin(ctx context.Context, set settings, call sdk.LoginCall) (*protocol.Grant, error) {
	probe := func(ctx context.Context, key string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.BaseURL+"/models", nil)
		if err != nil {
			return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url", Scope: llm.ScopeCredential}
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "application/json")
		return req, nil
	}
	classify := func(r sdk.KeyReply) error {
		if r.Status >= 200 && r.Status <= 299 {
			return nil
		}
		return statusError(r.Status, r.Header, r.Body, "")
	}
	return sdk.APIKeyLogin(ctx, call, probe, classify, sdk.KeyClient(client), sdk.KeyService("xAI's model list"))
}

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	return sdk.CallOnly(call.Account.Credential, nil)
}
