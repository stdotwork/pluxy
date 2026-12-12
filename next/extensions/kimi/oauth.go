package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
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

const clientID = "17e5f671-d194-4dfb-9706-5516cb48c098"

const deviceGrant = "urn:ietf:params:oauth:grant-type:device_code"

const defaultPollInterval = 5 * time.Second

const refreshLead = 5 * time.Minute

var loginMethods = []protocol.LoginMethod{
	{Method: "api_key", Kind: protocol.LoginAPIKey, Label: "Kimi Code API key", Inputs: []protocol.LoginInput{
		{Name: "api_key", Label: "API key", Secret: true},
	}},
	{Method: "device", Kind: protocol.LoginDevice, Label: "Kimi Code (device code)"},
}

var authClient = sdk.NewClient(sdk.NoRedirects(), sdk.WithTimeout(30*time.Second))

type prompter interface {
	Prompt(protocol.Prompt) error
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
		return nil, &llm.Error{Code: llm.CodeUnsupported, Message: fmt.Sprintf("unknown login method %q", call.Method), Scope: llm.ScopeRequest}
	}
	return deviceLogin(ctx, set, s)
}

var waitPoll func(ctx context.Context, d time.Duration) bool

func deviceLogin(ctx context.Context, set settings, s prompter) (*protocol.Grant, error) {
	deviceID := newDeviceID()
	var dc struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int64  `json:"expires_in"`
		Interval                int64  `json:"interval"`
	}
	if f := oauthPost(ctx, set.AuthBaseURL+"/api/oauth/device_authorization", deviceID, url.Values{"client_id": {clientID}}, &dc); f != nil {
		return nil, requestError(ctx, f)
	}
	lifetime := sdk.BoundSeconds(dc.ExpiresIn, sdk.MaxLoginWait)
	if err := s.Prompt(protocol.Prompt{
		Kind:                    protocol.PromptDevice,
		Message:                 "Open Kimi's page and enter the code to sign in to Kimi Code.",
		UserCode:                dc.UserCode,
		VerificationURI:         dc.VerificationURI,
		VerificationURIComplete: dc.VerificationURIComplete,
		ExpiresIn:               int64(lifetime / time.Second),
	}); err != nil {
		return nil, err
	}
	return sdk.PollDevice(ctx, sdk.DevicePoll{
		Request: func(ctx context.Context) (*http.Request, error) {
			return oauthRequest(ctx, set.AuthBaseURL+"/api/oauth/token", deviceID, url.Values{
				"client_id": {clientID}, "device_code": {dc.DeviceCode}, "grant_type": {deviceGrant},
			})
		},
		Grant: func(_ context.Context, body []byte) (*protocol.Grant, error) {
			var tr tokenResponse
			if err := json.Unmarshal(body, &tr); err != nil {
				return nil, &llm.Error{Code: llm.CodeUpstream, Message: "the reply is not valid JSON: " + err.Error(), Scope: llm.ScopeEndpoint}
			}
			if err := tr.requireToken(); err != nil {
				return nil, err
			}
			return &protocol.Grant{Credential: tr.credential(deviceID, "")}, nil
		},
		Client:    authClient,
		Interval:  sdk.BoundSeconds(dc.Interval, sdk.MaxPollInterval),
		ExpiresIn: lifetime,
		Secrets:   []string{dc.DeviceCode},
		Service:   "Kimi's login",
		Wait:      waitPoll,
	})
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
	_ = json.Unmarshal(c.Data, &data)
	var tr tokenResponse
	if f := oauthPost(ctx, set.AuthBaseURL+"/api/oauth/token", data.DeviceID, url.Values{
		"client_id": {clientID}, "grant_type": {"refresh_token"}, "refresh_token": {c.RefreshToken},
	}, &tr); f != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if f.status == http.StatusUnauthorized || f.status == http.StatusForbidden {
			// Kimi answers a refused refresh token with 401 or 403 rather than invalid_grant.
			return nil, &llm.Error{Code: llm.CodeAuth, Message: "Kimi refused the refresh token; log in again", Status: f.status, Scope: llm.ScopeCredential}
		}
		return nil, tokenError(f)
	}
	if err := tr.requireToken(); err != nil {
		return nil, err
	}
	return tr.credential(data.DeviceID, c.RefreshToken), nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
}

func (tr *tokenResponse) requireToken() error {
	if tr.AccessToken == "" {
		return &llm.Error{Code: llm.CodeUpstream, Message: "Kimi's token endpoint sent no access token", Scope: llm.ScopeEndpoint}
	}
	return nil
}

// credential builds a credential from a token reply. A reply without a refresh token keeps
// oldRefresh: Kimi does not always rotate it.
func (tr *tokenResponse) credential(deviceID, oldRefresh string) *protocol.Credential {
	c := &protocol.Credential{Kind: protocol.CredentialOAuth, AccessToken: tr.AccessToken, RefreshToken: tr.RefreshToken}
	if c.RefreshToken == "" {
		c.RefreshToken = oldRefresh
	}
	if exp := sdk.ExpiryUnix(time.Now(), tr.ExpiresIn); exp > 0 {
		c.ExpiresAt = exp
		c.RefreshAt = c.ExpiresAt - int64(refreshLead/time.Second)
	}
	c.Data, _ = json.Marshal(credentialData{DeviceID: deviceID})
	return c
}

func newDeviceID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

type oauthFailure struct {
	status       int
	code         string
	retryAfterMS int64
	err          error
	sent         bool
}

func oauthRequest(ctx context.Context, endpoint, deviceID string, form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	deviceHeaders(req.Header, deviceID)
	return req, nil
}

func oauthPost(ctx context.Context, endpoint, deviceID string, form url.Values, out any) *oauthFailure {
	req, err := oauthRequest(ctx, endpoint, deviceID, form)
	if err != nil {
		return &oauthFailure{err: err}
	}
	req, sent := sdk.TrackSend(req)
	resp, err := authClient.Do(req)
	if err != nil {
		return &oauthFailure{err: err, sent: sent()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&e)
		return &oauthFailure{status: resp.StatusCode, code: sdk.LoginCode(e.Error), retryAfterMS: sdk.RetryAfter(resp.Header.Get("Retry-After"), time.Now()), sent: true}
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return &oauthFailure{status: resp.StatusCode, err: fmt.Errorf("the reply is not valid JSON: %w", err), sent: true}
	}
	return nil
}

func requestError(ctx context.Context, f *oauthFailure) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return tokenError(f)
}

func tokenError(f *oauthFailure) error {
	switch {
	case f.status == 0:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("could not reach Kimi's login: %v", f.err), Retryable: !f.sent, Scope: llm.ScopeEndpoint}
	case f.err != nil:
		return &llm.Error{Code: llm.CodeUpstream, Message: f.err.Error(), Status: f.status, Scope: llm.ScopeEndpoint}
	case f.status == http.StatusTooManyRequests:
		return &llm.Error{Code: llm.CodeRateLimit, Message: "Kimi's login is rate limiting", Status: f.status, Retryable: true, Scope: llm.ScopeCredential, RetryAfterMS: f.retryAfterMS}
	case f.status >= 500:
		return &llm.Error{Code: llm.CodeUnavailable, Message: fmt.Sprintf("Kimi's login answered %d", f.status), Status: f.status, Scope: llm.ScopeEndpoint, RetryAfterMS: f.retryAfterMS}
	case f.code == "invalid_grant":
		return &llm.Error{Code: llm.CodeAuth, Message: "Kimi refused the grant; log in again", Status: f.status, ProviderCode: f.code, Scope: llm.ScopeCredential}
	}
	return &llm.Error{Code: llm.CodeUpstream, Message: fmt.Sprintf("Kimi's login answered %d (%s)", f.status, f.code), Status: f.status, ProviderCode: f.code, Scope: llm.ScopeEndpoint}
}

func apiKeyLogin(ctx context.Context, set settings, call sdk.LoginCall) (*protocol.Grant, error) {
	probe := func(ctx context.Context, key string) (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, set.BaseURL+"/v1/models", nil)
		if err != nil {
			return nil, &llm.Error{Code: llm.CodeInvalidRequest, Message: "bad base_url", Scope: llm.ScopeCredential}
		}
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Accept", "application/json")
		return req, nil
	}
	return sdk.APIKeyLogin(ctx, call, probe, nil, sdk.KeyClient(client), sdk.KeyService("Kimi's model list"))
}

type leaseData struct {
	DeviceID string `json:"device_id,omitempty"`
}

func lease(_ context.Context, call sdk.LeaseCall) (*protocol.Credential, error) {
	c := call.Account.Credential
	var stored credentialData
	if c != nil {
		_ = json.Unmarshal(c.Data, &stored)
	}
	return sdk.CallOnly(c, leaseData(stored))
}
